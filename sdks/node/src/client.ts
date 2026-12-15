import { validate, type ManifestInput, type Manifest } from "./manifest/index.js";
import { Messages, message, events, type MessageRequest, type MessageInput, type NativeTask, type SendMessageResponse } from "./messages.js";
export type { NativeTask, NativeMessage, NativeStreamEvent as StreamEvent, SendMessageResponse, MessageRequest, MessageInput } from "./messages.js";
import { AgentClient } from "./agent-client.js";
import { StaticTokenProvider } from "./auth.js";
import { CorgiApiError, parseApiError } from "./errors.js";
import { executeHttpRequest, normalizeRetryPolicy } from "./http.js";
import { Control, compatible, declare, expiry, failure, problemError, run,
  type Options, type Declaration, type PlanResult, type RegistrationResult } from "./registration.js";
import {
  Cache,
  ProjectUnavailableError,
  AgentUnavailableError,
  type Status,
  type EventName,
  type Listener,
} from "./availability.js";
import type {
  AgentCatalogPage,
  FetchLike,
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

export type { Options, ProjectSummary, ProjectOptions, RegistrationMode, Source, PlanResult,
  RegistrationResult, Registration, ProjectResult, AgentStatus, Problem, RegistrationItem,
  RegistrationState } from "./registration.js";
import type { ProjectSummary } from "./registration.js";
export type ConnectOptions = Options;
export type CorgiClient = Corgi;
type Call = { signal?: AbortSignal };
export type Wait = { timeout: number; signal?: AbortSignal };
type SendOptions = Call & { messageId?: string };

export class Corgi {
  static validate(input: ManifestInput): Manifest {
    return validate(input);
  }

  static plan(options: Options, signal?: AbortSignal): Promise<PlanResult> {
    return run(options, false, signal);
  }

  static register(options: Options, signal?: AbortSignal): Promise<RegistrationResult> {
    return run(options, true, signal);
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
  readonly #control: Control;
  #workspace?: string;
  #keyName?: string;
  #expires = Infinity;
  #expiry?: ReturnType<typeof setTimeout>;
  #invalid = false;
  #closed = false;

  private constructor(options: ConnectOptions) {
    this.#options = { ...options };
    this.#control = new Control(this.#options);
    this.#endpoint = this.#control.endpoint;
    for (const declaration of this.#control.declarations) this.#open(declaration);
  }

  agent(name: string) { return this.project().agent(name); }

  status() {
    const projects = [...new Set(this.#refs.values())].map(b => b.status());
    const blocked = projects.find(p => p.state !== "AVAILABLE");
    return { state: blocked?.state ?? "AVAILABLE", reason: blocked?.reason ?? null, projects };
  }

  async #wait(opts: Wait, method: "waitUntilAvailable" | "waitUntilReady") {
    const group = new AbortController();
    const abort = () => group.abort();
    if (opts.signal?.aborted) abort();
    opts.signal?.addEventListener("abort", abort, { once: true });
    try {
      const waits = [...new Set(this.#refs.values())].map(b =>
        b.handle[method]({ timeout: opts.timeout, signal: group.signal }));
      return (await Promise.all(waits)).every(Boolean);
    } finally {
      abort();
      opts.signal?.removeEventListener("abort", abort);
    }
  }

  waitUntilAvailable(opts: Wait) { return this.#wait(opts, "waitUntilAvailable"); }

  waitUntilReady(opts: Wait) {
    return this.#wait(opts, "waitUntilReady");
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
    open: (ref: string) => this.#open(declare({ ref })),
    list: async (cursor?: string, opts?: Call) => {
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

  #invalidate(reason: string, error?: CorgiApiError) {
    if (this.#closed || this.#invalid) return;
    this.#invalid = true;
    clearTimeout(this.#expiry);
    for (const b of new Set(this.#refs.values())) b.finish("UNAUTHORIZED", reason, error);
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

  #open(d: Declaration): ProjectClient {
    const ref = d.ref;
    if (!this.#checkKey()) throw Error("Client closed or key invalid");
    let b = this.#refs.get(ref);
    if (!b) {
      b = new Binding(d, {
        endpoint: this.#endpoint,
        control: this.#control,
        bind: (binding, hello) => this.#bind(binding, hello),
        get: <T>(path: string, opts: Call | undefined, b: Binding) =>
          this.#get<T>(path, opts, b),
        post: (b, stream, body, signal, checkNativeSend) => executeHttpRequest({
          url: this.#endpoint + b.path + (stream ? "/messages:stream" : "/messages:send"),
          method: "POST", body, signal, fetch: this.#transport(b),
          headers: { Authorization: "Bearer " + this.#options.apiKey,
            "Content-Type": "application/json", Accept: stream ? "text/event-stream" : "application/json" },
          allowRetry: !stream, checkNativeSend, retryPolicy: normalizeRetryPolicy(this.#options.retryPolicy),
          allowInsecureHttp: !!this.#options.allowInsecureHttp,
        }),
        agent: (b, alias) => this.#agent(b, alias),
        check: () => this.#checkKey(),
        invalid: error => this.#invalidate(error.code, error),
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
    } else if (b.cache.state === "UNAUTHORIZED" || b.cache.error) void b.start();
    return b.handle;
  }

  #bind(b: Binding, hello: PlanResult) {
    const ws = hello.workspace.id;
    if (this.#workspace && (this.#workspace !== ws || this.#keyName !== hello.apiKey.name))
      throw failure("identity_mismatch", "AuthorizationError");
    this.#keyName = hello.apiKey.name;
    const expires = expiry(hello);
    this.#workspace = ws;
    this.#expires = Math.min(expires, this.#expires);
    this.#armExpiry();
    if (!this.#checkKey()) return;
    if (hello.errors[0]) throw problemError(hello.errors[0]);
    const p = hello.projects[0]!;
    if (b.id && p.id !== b.id) throw failure("project_inaccessible", "AuthorizationError");
    const other = this.#refs.get(p.id);
    const bySlug = p.slug ? this.#refs.get(p.slug) : undefined;
    for (const match of [other, bySlug]) {
      if (match && match !== b && (!compatible(match.declaration, b.declaration) ||
          match.id && match.id !== p.id)) throw failure("version_conflict", "VersionConflictError");
    }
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
    b.id = p.id;
  }

  async #get<T>(path: string, opts?: Call, b?: Binding): Promise<T> {
    const res = await executeHttpRequest({
      url: this.#endpoint + path, method: "GET", signal: opts?.signal,
      headers: { Authorization: "Bearer " + this.#options.apiKey, Accept: "application/json" },
      fetch: this.#transport(b), allowRetry: true,
      retryPolicy: normalizeRetryPolicy(this.#options.retryPolicy),
      allowInsecureHttp: !!this.#options.allowInsecureHttp,
    });
    return (await res.json()) as T;
  }

  #transport(b?: Binding): FetchLike {
    return async (url, init) => {
      if (!this.#checkKey())
        throw new ProjectUnavailableError({
          state: this.#closed ? "CLOSED" : "UNAUTHORIZED",
          reason: "client_unavailable",
          revision: -1,
        });
      const send = init?.method === "POST" && /\/message:(send|stream)$/.test(String(url));
      if (send) throw failure("alias_execution_forbidden", "AuthorizationError");
      b?.guard();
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
        // A truncated authorization error must not look like a retryable fetch failure.
        const err = parseApiError(res.status, await res.text().catch(() => ""), res.headers.get("retry-after"));
        if (res.status === 401) this.#invalidate(err.code, err);
        else if (err.code === "project_inaccessible") b?.finish("UNAUTHORIZED", err.code);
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
      fetch: this.#transport(b),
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
  control: Control;
  bind: (b: Binding, h: PlanResult) => void;
  get: <T>(path: string, opts: Call | undefined, b: Binding) => Promise<T>;
  post: (b: Binding, stream: boolean, body: string, signal?: AbortSignal, checkNativeSend?: () => void) => Promise<Response>;
  agent: (b: Binding, alias: string) => AgentClient;
  check: () => boolean;
  invalid: (error: CorgiApiError) => void;
  emit: Listener;
}

class Binding {
  id?: string;
  cache: Cache;
  private readonly messages = new Messages();
  private sends = new AbortController();
  private redirect?: Binding;
  private active?: AbortController;
  private waiters = new Set<() => void>();

  constructor(readonly declaration: Declaration, private host: Host) {
    this.cache = new Cache(declaration);
  }

  get path() {
    return "/v1/projects/" + this.id;
  }
  get current(): Binding {
    return this.redirect ?? this;
  }

  async start() {
    if (!this.host.check() || this.redirect || this.active) return;
    if (this.sends.signal.aborted) this.sends = new AbortController();
    this.cache.clear();
    this.cache.state = "HANDSHAKING";
    this.cache.reason = "not_ready";
    const ctrl = this.active = new AbortController();
    const { signal } = ctrl;
    try {
      const hello = await this.host.control.plan(this.declaration, signal);
      if (signal.aborted) return;
      this.host.bind(this, hello);
      if (signal.aborted || !this.host.check()) return;
      const project = hello.projects[0]!;
      this.cache.project = project;
      const receipt = await this.host.control.submit(this.declaration, project, false, signal);
      if (signal.aborted || !this.host.check()) return;
      this.cache.receipt = receipt;
      this.cache.state = project.available ? "AVAILABLE" : "UNAVAILABLE";
      this.cache.reason = project.available ? null : project.errors?.[0]?.code ?? "project_unavailable";
    } catch (err) {
      if (signal.aborted) return;
      const error = err instanceof CorgiApiError ? err : failure("invalid_handshake");
      if (error.category === "AuthenticationError") {
        this.host.invalid(error);
        return;
      }
      this.cache.error = error;
      this.cache.reason = error.code;
      this.cache.state = error.category === "AuthorizationError" ? "UNAUTHORIZED" : "UNAVAILABLE";
    } finally {
      if (this.active === ctrl) {
        this.active = undefined;
        this.notify();
      }
    }
  }

  merge(other: Binding) {
    this.active?.abort();
    this.redirect = other;
    for (const waiter of this.waiters) other.waiters.add(waiter);
    this.waiters.clear();
    other.notify();
  }

  finish(state: "CLOSED" | "UNAUTHORIZED", reason: string, error?: CorgiApiError) {
    this.active?.abort();
    this.sends.abort();
    this.messages.clear();
    this.cache.state = state;
    this.cache.reason = reason;
    this.cache.clear();
    this.cache.error = error;
    this.notify();
  }

  private notify() {
    for (const waiter of this.waiters) waiter();
    if (this.id && this.cache.state !== "CLOSED" && this.cache.state !== "HANDSHAKING")
      for (const event of this.cache.changes(this.id)) this.host.emit(event);
  }

  status(alias?: string): Status {
    this.host.check();
    return this.cache.status(alias);
  }

  guard() {
    if (!this.host.check() || !this.id ||
        ["CLOSED", "UNAUTHORIZED", "ARCHIVED", "HANDSHAKING"].includes(this.cache.state))
      throw new ProjectUnavailableError(this.status());
  }

  private async submit(name: string, request: MessageRequest, stream: boolean, opts?: Call) {
    this.guard();
    const status = this.status(name);
    if (!status.available || !status.bindingId || !status.bindingRevision)
      throw new AgentUnavailableError(status);
    const req = message(request);
    if (req.taskId !== undefined && !this.cache.project?.permissions.actions.includes("resume"))
      throw failure("permission_denied", "AuthorizationError");
    const { bindingId, bindingRevision } = status;
    const { body, decode } = this.messages.prepare({ name, bindingId, bindingRevision }, req,
      status.requirementHash ? this.declaration.manifest?.manifestHash : undefined);
    const project = this.cache.project;
    const checkPin = () => {
      const current = this.status(name);
      if (!current.available) throw new AgentUnavailableError(current);
      if (this.current !== this || this.cache.project !== project ||
          current.bindingId !== bindingId || current.bindingRevision !== bindingRevision)
        throw failure("version_mismatch", "VersionConflictError");
    };
    const signal = stream ? opts?.signal :
      AbortSignal.any([this.sends.signal, ...(opts?.signal ? [opts.signal] : [])]);
    try {
      const response = await this.host.post(this, stream, body, signal, stream ? undefined : checkPin);
      if (response.status !== 200) {
        await response.body?.cancel();
        throw failure("invalid_response", "ExecutionError");
      }
      return { response, decode };
    } catch (err) {
      if (err instanceof CorgiApiError) {
        if (["project_suspended", "access_client_mismatch"].includes(err.code)) {
          this.finish("UNAUTHORIZED", err.code, err);
        } else if (["version_mismatch", "version_conflict", "binding_conflict", "binding_disabled",
          "binding_revoked", "resource_revoked", "target_disabled", "dependency_unavailable",
          "permission_denied"].includes(err.code)) {
          const row = this.cache.project?.agents.find(a => a.name === name);
          if (row?.bindingId === bindingId && row.bindingRevision === bindingRevision) {
            row.available = row.ready = false;
            row.reason = err.code;
            this.notify();
          }
        }
      }
      throw err;
    }
  }

  private wait({ timeout, signal }: Wait, alias?: string, ready = false) {
    return new Promise<boolean>((resolve, reject) => {
      if (!Number.isSafeInteger(timeout) || timeout <= 0 || timeout > 2147483647) throw RangeError("timeout");
      const timer = setTimeout(() => done(false), timeout);
      const abort = () => done(new DOMException("Aborted", "AbortError"));
      const done = (result: boolean | Error) => {
        clearTimeout(timer);
        signal?.removeEventListener("abort", abort);
        this.current.waiters.delete(check);
        if (typeof result === "boolean") resolve(result);
        else reject(result);
      };
      const check = () => {
        const b = this.current;
        const s = b.status(alias);
        if (b.cache.error) done(b.cache.error);
        else if (["CLOSED", "ARCHIVED", "UNAUTHORIZED"].includes(s.state))
          done(new ProjectUnavailableError(s));
        else if (s.registration && ["rejected", "revoked", "retired"].includes(s.registration))
          done(new AgentUnavailableError(s));
        else if (s.state === "AVAILABLE") {
          const required = alias ? [s] : s.agents!.filter(a => a.required);
          if (required.every(a => ready ? a.ready : a.available)) done(true);
        }
      };
      if (signal?.aborted) return abort();
      signal?.addEventListener("abort", abort, { once: true });
      this.waiters.add(check);
      check();
    });
  }

  private observable(alias?: string) {
    return {
      status: () => this.current.status(alias),
      isAvailable: () => this.current.status(alias).state === "AVAILABLE",
      waitUntilAvailable: (opts: Wait) => this.current.wait(opts, alias),
      waitUntilReady: (opts: Wait) => this.current.wait(opts, alias, true),
    };
  }

  readonly handle = {
    ...this.observable(),
    agent: (alias: string) => this.current.agent(alias),
    summary: async (opts?: Call) => {
      const b = this.current;
      b.guard();
      return b.host.get<ProjectSummary>(b.path, opts, b);
    },
    listAgents: async (cursor?: string, opts?: Call): Promise<AgentCatalogPage> => {
      const b = this.current;
      b.guard();
      if (!b.cache.project?.permissions.actions.includes("discover"))
        throw failure("permission_denied", "AuthorizationError");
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
    if (typeof alias !== "string" || !/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(alias))
      throw TypeError("Invalid agent name");
    const get = () => this.current.host.agent(this.current, alias);
    const sendMessage = async (req: MessageRequest, opts?: Call): Promise<SendMessageResponse> => {
      const { response, decode } = await this.current.submit(alias, req, false, opts);
      return { task: decode(await response.text()) };
    };
    const binding = this;
    async function* streamMessage(req: MessageRequest, opts?: Call) {
      const { response, decode } = await binding.current.submit(alias, req, true, opts);
      yield* events(response, decode, opts?.signal);
    }
    return {
      ...this.observable(alias),
      isReady: () => !!this.current.status(alias).ready,
      send: (input: MessageInput, opts?: SendOptions) =>
        sendMessage({ input, messageId: opts?.messageId }, opts),
      sendMessage,
      streamMessage,
      sendAndWait: async (req: MessageRequest, opts?: Call & { timeoutMs?: number }) => {
        const signal = opts?.timeoutMs === undefined ? opts?.signal :
          AbortSignal.any([AbortSignal.timeout(opts.timeoutMs), ...(opts.signal ? [opts.signal] : [])]);
        let last: NativeTask | undefined;
        for await (const event of streamMessage(req, { signal })) last = event.task;
        if (!last) throw failure("empty_stream", "ExecutionError");
        return last;
      },
      resumeInput: (taskId: string, contextId: string, input: MessageInput, opts?: SendOptions) =>
        sendMessage({ taskId, contextId, input, messageId: opts?.messageId }, opts),
      discoverCard: async (opts?: Call) => {
        if (!this.current.cache.project?.permissions.actions.includes("discover"))
          throw failure("permission_denied", "AuthorizationError");
        return get().discoverCard(opts);
      },
      getTask: async (id: string, opts?: Call) => get().getTask(id, opts),
      listTasks: async (query?: ListTasksQuery, opts?: Call) => get().listTasks(query, opts),
      cancelTask: async (id: string, opts?: Call) => get().cancelTask(id, opts),
      async *subscribeTask(id: string, opts?: Call) {
        yield* get().subscribeTask(id, opts);
      },
      downloadArtifact: async (url: string, opts?: Call) => {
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
