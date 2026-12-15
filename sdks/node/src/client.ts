import { validate, type ManifestInput, type Manifest } from "./manifest/index.js";
import { AgentClient } from "./agent-client.js";
import { StaticTokenProvider } from "./auth.js";
import { CorgiApiError, parseApiError } from "./errors.js";
import { executeHttpRequest, normalizeRetryPolicy, validateUrl } from "./http.js";
import { Poll, timing, type Timing } from "./poll.js";
import {
  Cache,
  ProjectUnavailableError,
  AgentUnavailableError,
  type Status,
  type EventName,
  type Listener,
  type Snapshot,
} from "./availability.js";
import type {
  AgentCatalogPage,
  FetchLike,
  RetryPolicy,
  SendMessageRequest,
  SendAndWaitOptions,
  ResumeInputOptions,
  ListTasksQuery,
} from "./types.js";

export {
  ProjectUnavailableError,
  AgentUnavailableError,
  type State,
  type Status,
  type StatusChange,
  type EventName,
} from "./availability.js";

export interface ConnectOptions extends Partial<Timing> {
  endpoint: string;
  apiKey: string;
  projects: readonly string[];
  fetch?: FetchLike;
  allowInsecureHttp?: boolean;
  retryPolicy?: RetryPolicy;
}
export interface ProjectSummary {
  id: string;
  slug: string | null;
  name: string;
  parentProjectId: string | null;
}
interface Handshake {
  accessClient?: string;
  workspace: { id: string };
  apiKey: { expiresAt: string | null };
  projects: Array<
    ProjectSummary & { index: number; permissions: { access: boolean; actions: string[] } }
  >;
  errors: Array<{ index: number; code: string }>;
}
type Options = { signal?: AbortSignal };
type Wait = { timeout: number };
type Scoped<T> = Omit<T, "token" | "tokenProvider">;

function reference(ref: string) {
  if (
    typeof ref !== "string" ||
    !/^(?:prj_[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}|(?!.*--)[a-z0-9][a-z0-9-]{1,61}[a-z0-9])$/.test(
      ref,
    )
  )
    throw TypeError("Invalid project reference");
  return ref;
}

export class Corgi {
  static validate(input: ManifestInput): Manifest {
    return validate(input);
  }

  static connect(options: ConnectOptions) {
    return new Corgi(options);
  }

  readonly #refs = new Map<string, Binding>();
  readonly #listeners: Record<EventName, Set<Listener>> = {
    "project.statusChanged": new Set(),
    "agent.statusChanged": new Set(),
  };
  readonly #endpoint: string;
  readonly #options: ConnectOptions;
  readonly #timing: Timing;
  #workspace?: string;
  #expires = Infinity;
  #expiry?: ReturnType<typeof setTimeout>;
  #invalid = false;
  #closed = false;

  private constructor(options: ConnectOptions) {
    const url = validateUrl(options.endpoint, !!options.allowInsecureHttp);
    if (
      url.search ||
      url.hash ||
      typeof options.apiKey !== "string" ||
      !/^\S+$/.test(options.apiKey) ||
      !Array.isArray(options.projects) ||
      !options.projects.length
    )
      throw TypeError("Invalid connection options");
    this.#endpoint = url.href.replace(/\/+$/, "");
    this.#options = { ...options };
    this.#timing = timing(options);
    for (const ref of options.projects.map(reference)) this.#open(ref);
  }

  project(ref?: string): ProjectClient {
    const all = new Set(this.#refs.values());
    const binding =
      ref === undefined && all.size === 1
        ? all.values().next().value
        : ref === undefined
          ? undefined
          : this.#refs.get(ref);
    if (!binding) throw Error("Select a configured project or use projects.open(ref)");
    return binding.handle;
  }

  readonly projects = {
    open: (ref: string) => this.#open(reference(ref)),
    list: async (cursor?: string, opts?: Options) => {
      const data = await this.#get<{ items: ProjectSummary[]; next_cursor?: string }>(
        "/v1/projects" + query(cursor),
        opts,
      );
      return { items: data.items, nextCursor: data.next_cursor };
    },
  };

  on(event: EventName, listener: Listener) {
    if (this.#closed) throw Error("closed");
    const listeners = this.#listeners[event];
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  }

  async close() {
    this.#closed = true;
    clearTimeout(this.#expiry);
    for (const set of Object.values(this.#listeners)) set.clear();
    for (const b of new Set(this.#refs.values())) b.finish("CLOSED", "closed");
  }

  #checkKey() {
    if (!this.#closed && !this.#invalid && Date.now() >= this.#expires)
      this.#invalidate("key_expired");
    return !this.#invalid && !this.#closed;
  }

  #invalidate(reason: string) {
    if (this.#closed || this.#invalid) return;
    this.#invalid = true;
    clearTimeout(this.#expiry);
    for (const b of new Set(this.#refs.values())) b.finish("UNAUTHORIZED", reason);
  }

  #armExpiry() {
    clearTimeout(this.#expiry);
    if (this.#checkKey() && Number.isFinite(this.#expires)) {
      this.#expiry = setTimeout(
        () => this.#armExpiry(),
        Math.min(2147483647, this.#expires - Date.now()),
      );
      this.#expiry.unref?.();
    }
  }

  #open(ref: string): ProjectClient {
    if (!this.#checkKey()) throw Error("Client closed or key invalid");
    let b = this.#refs.get(ref);
    if (!b) {
      b = new Binding(ref, {
        endpoint: this.#endpoint,
        timing: this.#timing,
        hello: (ref, signal) =>
          this.#request<Handshake>("/v1/handshake", signal, { projects: [ref] }),
        bind: (binding, hello) => this.#bind(binding, hello),
        snapshot: (path, signal) => this.#request<Snapshot>(path, signal),
        get: <T>(path: string, opts: Options | undefined, b: Binding) =>
          this.#get<T>(path, opts, b),
        agent: (b, alias) => this.#agent(b, alias),
        check: () => this.#checkKey(),
        invalid: () => this.#invalidate("invalid_key"),
        emit: (event) => {
          const name = event.alias ? "agent.statusChanged" : "project.statusChanged";
          for (const fn of this.#listeners[name]) {
            try {
              Promise.resolve(fn({ ...event })).catch(() => {});
            } catch {
              /* isolate observers */
            }
          }
        },
      });
      this.#refs.set(ref, b);
      const binding = b;
      queueMicrotask(() => binding.start());
    } else if (b.cache.state === "UNAUTHORIZED") b.start();
    return b.handle;
  }

  #bind(b: Binding, hello: Handshake) {
    const ws = hello.workspace.id;
    if (!ws || (this.#workspace && this.#workspace !== ws)) throw Error("Workspace mismatch");
    const expires = hello.apiKey.expiresAt === null ? Infinity : Date.parse(hello.apiKey.expiresAt);
    if (Number.isNaN(expires)) throw Error("Invalid key expiry");
    this.#workspace = ws;
    this.#expires = Math.min(expires, this.#expires);
    this.#armExpiry();
    if (!this.#checkKey()) return;
    const p = hello.projects.find((p) => p.index === 0);
    if (hello.errors.some((e) => e.index === 0) || !p?.permissions.access) {
      b.finish("UNAUTHORIZED", "project_inaccessible");
      return;
    }
    if (
      !p.id.startsWith("prj_") ||
      ![p.id, p.slug].includes(b.id ?? b.ref) ||
      !Array.isArray(p.permissions.actions)
    )
      throw Error("Project mismatch");
    reference(p.id);
    if (p.slug) reference(p.slug);
    const other = this.#refs.get(p.id);
    if (other && other !== b && other.id === p.id) {
      b.merge(other);
      for (const [key, value] of this.#refs) if (value === b) this.#refs.set(key, other);
      return;
    }
    // A Slug handshake can finish while the same ID is still pending.
    // Retire that lane before replacing the ID lookup, including its waiters.
    if (other && other !== b) other.merge(b);
    this.#refs.set(p.id, b);
    if (p.slug) {
      const slugBinding = this.#refs.get(p.slug);
      if (slugBinding && slugBinding !== b && !slugBinding.id) slugBinding.merge(b);
      if (!slugBinding?.id) this.#refs.set(p.slug, b);
    }
    b.authorize(p.id, p.permissions.actions);
  }

  async #request<T>(
    path: string,
    signal?: AbortSignal,
    body?: unknown,
    fetch?: FetchLike,
  ): Promise<T> {
    const res = await executeHttpRequest({
      url: this.#endpoint + path,
      method: body ? "POST" : "GET",
      signal,
      headers: {
        Authorization: "Bearer " + this.#options.apiKey,
        Accept: "application/json",
        ...(body ? { "Content-Type": "application/json" } : {}),
      },
      body: body ? JSON.stringify(body) : undefined,
      fetch: fetch ?? this.#options.fetch ?? globalThis.fetch,
      allowRetry: !!fetch,
      retryPolicy: normalizeRetryPolicy(this.#options.retryPolicy),
      allowInsecureHttp: !!this.#options.allowInsecureHttp,
    });
    return (await res.json()) as T;
  }

  #get<T>(path: string, opts?: Options, b?: Binding) {
    return this.#request<T>(path, opts?.signal, undefined, this.#transport(b));
  }

  #transport(b?: Binding, alias?: string): FetchLike {
    return async (url, init) => {
      if (!this.#checkKey())
        throw new ProjectUnavailableError({
          state: this.#closed ? "CLOSED" : "UNAUTHORIZED",
          reason: "client_unavailable",
          revision: -1,
        });
      const send = init?.method === "POST" && /\/message:(send|stream)$/.test(String(url));
      b?.guard(send ? alias : undefined);
      const headers = new Headers(init?.headers);
      if (headers.get("authorization") !== "Bearer " + this.#options.apiKey)
        throw new CorgiApiError({
          statusCode: 0,
          code: "credential_override",
          message: "Credential override forbidden",
          retryable: false,
        });
      const res = await (this.#options.fetch ?? globalThis.fetch)(url, init);
      if ([401, 403, 404].includes(res.status)) {
        const err = parseApiError(res.status, await res.text(), res.headers.get("retry-after"));
        if (res.status === 401) this.#invalidate("invalid_key");
        else b?.reject(err, alias);
        throw err;
      }
      return res;
    };
  }

  #agent(b: Binding, alias: string) {
    b.guard();
    const base = this.#endpoint + b.path + "/agents/" + encodeURIComponent(alias);
    return new AgentClient({
      cardUrl: base + "/.well-known/agent-card.json",
      httpBaseUrl: base + "/http",
      tokenProvider: new StaticTokenProvider(this.#options.apiKey),
      fetch: this.#transport(b, alias),
      retryPolicy: this.#options.retryPolicy,
      allowInsecureHttp: this.#options.allowInsecureHttp,
    });
  }
}

function query(cursor?: string) {
  return cursor ? "?cursor=" + encodeURIComponent(cursor) : "";
}

interface Host {
  endpoint: string;
  timing: Timing;
  hello: (ref: string, signal: AbortSignal) => Promise<Handshake>;
  bind: (b: Binding, h: Handshake) => void;
  snapshot: (path: string, signal: AbortSignal) => Promise<Snapshot>;
  get: <T>(path: string, opts: Options | undefined, b: Binding) => Promise<T>;
  agent: (b: Binding, alias: string) => AgentClient;
  check: () => boolean;
  invalid: () => void;
  emit: Listener;
}

class Binding {
  id?: string;
  cache: Cache;
  private redirect?: Binding;
  private jobs = new Map<string, { stop(): void }>();
  private waiters = new Set<() => void>();
  private expiry?: ReturnType<typeof setTimeout>;
  private discover = false;
  private targetEpoch = new Map<string, number>();
  private epoch = 0;

  constructor(
    readonly ref: string,
    private host: Host,
  ) {
    this.cache = new Cache(host.timing.ttlMs);
  }
  get path() {
    return "/v1/projects/" + this.id;
  }
  get current(): Binding {
    return this.redirect ?? this;
  }

  start() {
    if (!this.host.check() || this.redirect || this.jobs.size) return;
    this.cache.state = "HANDSHAKING";
    this.cache.reason = "not_ready";
    const hello = new Poll(
      this.host.timing,
      (signal) => this.host.hello(this.id ?? this.ref, signal),
      (data) => this.host.bind(this, data),
      (err) => this.failure(err),
    );
    this.jobs.set("hello", hello);
    void hello.run();
  }

  merge(other: Binding) {
    this.stop();
    this.redirect = other;
    for (const alias of this.cache.known) other.track(alias);
    for (const waiter of this.waiters) other.waiters.add(waiter);
    this.waiters.clear();
    other.notify();
  }

  authorize(id: string, actions: string[]) {
    this.stop();
    this.id = id;
    this.discover = actions.includes("discover");
    this.cache.invoke = actions.includes("invoke");
    this.watch();
    for (const alias of this.cache.known) this.track(alias);
  }

  private track(alias: string) {
    this.cache.known.add(alias);
    if (!this.discover && this.cache.invoke && this.jobs.has("") && !this.jobs.has(alias))
      this.watch(alias);
  }

  private watch(alias = "") {
    const path = this.path + "/availability" + (alias ? "?alias=" + encodeURIComponent(alias) : "");
    const poll = new Poll(
      this.host.timing,
      async (signal) => {
        const epoch = this.epoch;
        const target = this.targetEpoch.get(alias);
        return { epoch, target, data: await this.host.snapshot(path, signal) };
      },
      ({ epoch, target, data }) => {
        if (epoch !== this.epoch || target !== this.targetEpoch.get(alias) || !this.host.check())
          return;
        if (data.projectId !== this.id) throw Error("Mismatched snapshot");
        this.cache.apply(data, this.discover, alias || undefined);
        if (this.cache.state === "ARCHIVED") this.stop();
        this.notify();
      },
      (err) => this.failure(err, alias),
    );
    this.jobs.set(alias, poll);
    void poll.run();
  }

  private failure(err: unknown, alias?: string) {
    if (err instanceof CorgiApiError && this.reject(err, alias)) return;
    if (err instanceof CorgiApiError && !err.retryable && err.statusCode === 400) {
      this.jobs.get(alias ?? "hello")?.stop();
    }
    if (this.cache.state === "HANDSHAKING" && !alias) {
      this.cache.state = "UNAVAILABLE";
      this.cache.reason = "snapshot_missing";
    }
    this.notify();
  }

  reject(err: CorgiApiError, alias?: string) {
    if (this.redirect || !this.host.check() || !this.jobs.size) return false;
    if (err.statusCode === 401) this.host.invalid();
    else if (err.code === "project_inaccessible") this.finish("UNAUTHORIZED", err.code);
    else if (err.code === "project_suspended") {
      this.epoch++;
      this.cache.state = "SUSPENDED";
      this.cache.reason = err.code;
      this.notify();
    } else if (alias && ["target_disabled", "target_inaccessible"].includes(err.code)) {
      // Full snapshots cover every alias. Exact queries invalidate only their own lane.
      const lane = this.discover ? "" : alias;
      this.targetEpoch.set(lane, (this.targetEpoch.get(lane) ?? 0) + 1);
      this.cache.deny(alias, err.code);
      this.notify();
    } else return false;
    return true;
  }

  private stop() {
    this.epoch++;
    clearTimeout(this.expiry);
    for (const job of this.jobs.values()) job.stop();
    this.jobs.clear();
  }

  finish(state: "CLOSED" | "UNAUTHORIZED", reason: string) {
    this.stop();
    this.cache.state = state;
    this.cache.reason = reason;
    this.cache.clear();
    this.notify();
  }

  private notify() {
    clearTimeout(this.expiry);
    const ms = this.cache.expiresIn();
    if (this.jobs.size && Number.isFinite(ms)) {
      this.expiry = setTimeout(() => this.notify(), Math.ceil(ms));
      this.expiry.unref?.();
    }
    for (const waiter of this.waiters) waiter();
    if (this.id && this.cache.state !== "CLOSED" && this.cache.state !== "HANDSHAKING")
      for (const event of this.cache.changes(this.id)) this.host.emit(event);
  }

  status(alias?: string): Status {
    this.host.check();
    return this.cache.status(alias);
  }

  guard(alias?: string) {
    const p = this.status();
    if (
      !this.id ||
      ["CLOSED", "UNAUTHORIZED", "ARCHIVED", "HANDSHAKING"].includes(p.state) ||
      (alias && p.state !== "AVAILABLE")
    )
      throw new ProjectUnavailableError(p);
    if (alias) {
      const a = this.status(alias);
      if (a.state !== "AVAILABLE") throw new AgentUnavailableError(a);
    }
  }

  private wait({ timeout }: Wait, alias?: string) {
    return new Promise<void>((resolve, reject) => {
      if (!Number.isFinite(timeout) || timeout <= 0) throw RangeError("timeout");
      const timer = setTimeout(() => done("wait_timeout"), timeout);
      const done = (err?: string) => {
        clearTimeout(timer);
        this.current.waiters.delete(check);
        if (err) reject(Error(err));
        else resolve();
      };
      const check = () => {
        const s = this.current.status(alias);
        if (s.state === "AVAILABLE") done();
        else if (["CLOSED", "ARCHIVED", "UNAUTHORIZED"].includes(s.state))
          done(s.reason ?? s.state);
      };
      this.waiters.add(check);
      check();
    });
  }

  private observable(alias?: string) {
    return {
      status: () => this.current.status(alias),
      isAvailable: () => this.current.status(alias).state === "AVAILABLE",
      waitUntilReady: (opts: Wait) => this.current.wait(opts, alias),
    };
  }

  readonly handle = {
    ...this.observable(),
    agent: (alias: string) => this.current.agent(alias),
    summary: async (opts?: Options) => {
      const b = this.current;
      b.guard();
      return b.host.get<ProjectSummary>(b.path, opts, b);
    },
    listAgents: async (cursor?: string, opts?: Options): Promise<AgentCatalogPage> => {
      const b = this.current;
      b.guard();
      const raw = await b.host.get<{
        items: { alias: string; card_url: string }[];
        next_cursor?: string;
      }>(b.path + "/agents" + query(cursor), opts, b);
      return {
        items: raw.items.map((row) => ({ alias: row.alias, cardUrl: row.card_url })),
        nextCursor: raw.next_cursor,
      };
    },
  };

  private agent(alias: string) {
    if (
      typeof alias !== "string" ||
      !alias.trim() ||
      /[\\/]/.test(alias) ||
      alias === "." ||
      alias.includes("..")
    )
      throw TypeError("Invalid alias");
    this.track(alias);
    const get = (send = false) => {
      const b = this.current;
      b.guard(send ? alias : undefined);
      return b.host.agent(b, alias);
    };
    return {
      ...this.observable(alias),
      send: async (text: string, opts?: Options) =>
        get(true).sendMessage({ message: { role: "ROLE_USER", parts: [{ text }] } }, opts),
      sendMessage: async (req: SendMessageRequest, opts?: Options) =>
        get(true).sendMessage(req, opts),
      sendAndWait: async (req: SendMessageRequest, opts?: Scoped<SendAndWaitOptions>) =>
        get(true).sendAndWait(req, opts),
      resumeInput: async (
        task: string,
        context: string,
        data: Record<string, unknown>,
        opts?: Scoped<ResumeInputOptions>,
      ) => get(true).resumeInput(task, context, data, opts),
      async *streamMessage(req: SendMessageRequest, opts?: Options) {
        yield* get(true).streamMessage(req, opts);
      },
      discoverCard: async (opts?: Options) => get().discoverCard(opts),
      getTask: async (id: string, opts?: Options) => get().getTask(id, opts),
      listTasks: async (query?: ListTasksQuery, opts?: Options) => get().listTasks(query, opts),
      cancelTask: async (id: string, opts?: Options) => get().cancelTask(id, opts),
      async *subscribeTask(id: string, opts?: Options) {
        yield* get().subscribeTask(id, opts);
      },
      downloadArtifact: async (url: string, opts?: Options) => {
        const b = this.current;
        const target = new URL(url);
        const projects = target.searchParams.getAll("project");
        if (target.pathname !== new URL(b.host.endpoint + "/artifacts/download").pathname ||
            projects.length !== 1 || projects[0] !== b.id)
          throw new TypeError("Invalid project artifact URL");
        return get().downloadArtifact(url, opts);
      },
    };
  }
}

export type ProjectClient = Binding["handle"];
export type ProjectAgent = ReturnType<ProjectClient["agent"]>;
