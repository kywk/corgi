import { subprojects, type SubprojectRequest, type SubprojectObservation, type SubprojectDetail } from "./subprojects.js";
export type { CreateSubprojectOptions, CreateSubprojectRequest, ListSubprojectsQuery,
  RenameSubprojectRequest, ArchiveSubprojectRequest, SubprojectStatusRow, SubprojectStatuses,
  SubprojectStatus, SubprojectSummary, SubprojectDetail, SubprojectPage } from "./subprojects.js";
import { validate, type ManifestInput, type Manifest } from "./manifest/index.js";
import { validReceipt, validResources, validResult, validTask } from "./registration.js";
import type { ExecutionReceipt, TaskResources, ToolResult } from "./messages.js";
export type { ConsumerTool, ToolCall, ToolResult, ExecutionReceipt, TaskResources } from "./messages.js";
import { Messages, message, events, type MessageRequest, type MessageInput, type NativeStreamEvent, type NativeTask, type SendMessageResponse } from "./messages.js";
export type { NativeTask, NativeMessage, NativeStreamEvent as StreamEvent, SendMessageResponse, MessageRequest, MessageInput } from "./messages.js";
import { AgentClient } from "./agent-client.js";
import { StaticTokenProvider } from "./auth.js";
import { CorgiApiError, parseApiError } from "./errors.js";
import { executeHttpRequest, normalizeRetryPolicy } from "./http.js";
import { Control, compatible, declare, expiry, failure, problemError, run,
  type Options, type Declaration, type ProjectResult, type PlanResult, type RegistrationResult } from "./registration.js";
import {
  Cache,
  ProjectUnavailableError,
  AgentUnavailableError,
  type Status,
  type EventType,
  type Listener,
} from "./status.js";
import type {
  AgentCatalogPage,
  FetchLike,
  ListTasksQuery,
  Task,
} from "./types.js";

export {
  ProjectUnavailableError,
  AgentUnavailableError,
  type State,
  type Status,
  type StatusEvent, type Connection, type Capabilities, type AgentInfo,
  type EventType,
} from "./status.js";

export type { SubprojectSelector, Profile, Options, ProjectSummary, ProjectOptions, RegistrationMode, Source, PlanResult,
  RegistrationResult, Registration, ProjectResult, AgentStatus, Problem, RegistrationItem,
  RegistrationState } from "./registration.js";
import type { ProjectSummary } from "./registration.js";
export type ReloadMode = "when-approved" | "immediate";
export interface Diff {
  previousHash?: string;
  manifestHash: string;
  added: string[];
  removed: string[];
  changed: string[];
  pending: string[];
}
export type ConnectOptions = Options & { deferHandshake?: boolean };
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
  readonly #listeners = new Set<{ type: EventType; fn: Listener }>();
  readonly #lifetime = new AbortController();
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
    this.#control = new Control(this.#options, true);
    this.#endpoint = this.#control.endpoint;
    for (const declaration of this.#control.declarations) {
      if (options.deferHandshake) this.#track(declaration).persistent = true;
      else this.#open(declaration);
    }
  }

  agent(name: string) { return this.project().agent(name); }

  async reloadManifest(input: ManifestInput, mode?: ReloadMode, signal?: AbortSignal): Promise<Diff> {
    return this.project().reloadManifest(input, mode, signal);
  }

  status() {
    const projects = [...new Set(this.#refs.values())].map(b => b.status());
    const blocked = projects.find(p => p.state !== "AVAILABLE");
    const connection = (["Closed", "Unauthorized", "Disconnected", "Degraded", "Initializing", "Connected"] as const)
      .find(c => projects.some(p => p.connection === c))!;
    return { connection, state: blocked?.state ?? "AVAILABLE", reason: blocked?.reason ?? null, projects,
      revision: Math.max(...projects.map(p => p.revision)),
      unavailable: projects.flatMap(p => p.unavailable ?? []),
      notReady: projects.flatMap(p => p.notReady ?? []) };
  }

  async refresh(signal?: AbortSignal): Promise<void> {
    await Promise.all([...new Set(this.#refs.values())].map(b => b.refresh(signal)));
  }

  async #wait(opts: Wait, method: "waitUntilAvailable" | "waitUntilReady") {
    return wait([...new Set(this.#refs.values())], opts, method === "waitUntilReady");
  }

  waitUntilAvailable(opts: Wait) { return this.#wait(opts, "waitUntilAvailable"); }

  waitUntilReady(opts: Wait) {
    return this.#wait(opts, "waitUntilReady");
  }

  project(ref?: string): ProjectClient {
    const all = new Set([...this.#refs.values()].filter(b => b.persistent));
    const binding =
      ref === undefined && all.size === 1
        ? all.values().next().value
        : ref === undefined
          ? undefined
          : this.#refs.get(ref);
    if (!binding) throw failure("project_selection_required", "ConfigurationError");
    return binding.handle;
  }

  readonly projects = {
    open: (ref: string) => this.#open(declare({ ref, profile: this.#options.profile, requireOnline: this.#options.requireOnline })),
    list: async (cursor?: string, opts?: Call) => {
      const data = await this.#get<{ items: ProjectSummary[]; next_cursor?: string }>(
        "/v1/projects" + query(cursor),
        opts,
      );
      return { items: data.items, nextCursor: data.next_cursor };
    },
  };

  on(type: EventType, fn: Listener) {
    if (this.#closed) throw failure("closed");
    const entry = { type, fn };
    this.#listeners.add(entry);
    return () => { this.#listeners.delete(entry); };
  }

  async close() {
    this.#closed = true;
    clearTimeout(this.#expiry);
    this.#listeners.clear();
    this.#lifetime.abort();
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
    const binding = this.#track(d);
    binding.persistent = true;
    if (!binding.cache.project) queueMicrotask(() => binding.start());
    return binding.handle;
  }

  #track(d: Declaration): Binding {
    const ref = d.ref;
    if (!this.#checkKey()) throw Error("Client closed or key invalid");
    let b = this.#refs.get(ref);
    if (!b) {
      b = new Binding(d, {
        endpoint: this.#endpoint,
        control: this.#control,
        acquire: declaration => {
          const child = this.#track(declaration);
          child.users++;
          return child;
        },
        release: child => {
          if (--child.users || child.persistent) return;
          for (const [key, value] of this.#refs) if (value === child) this.#refs.delete(key);
          child.finish("CLOSED", "closed");
        },
        invalidateReads: project => {
          if (!project.parentProjectId) return;
          const parent = this.#refs.get(project.parentProjectId);
          if (!parent) return;
          const selector = this.#refs.get(project.id)?.declaration.subproject;
          for (const ticket of parent.pendingReads) {
            ticket.add("id:" + project.id);
            if (selector) ticket.add("external:" + selector.externalProjectId);
          }
        },
        observeChild: (parent, row) => {
          const child = (row.id && this.#refs.get(row.id)) ||
            (row.externalProjectId && this.#refs.get(parent.declaration.ref + "/" + row.externalProjectId));
          if (!child || child === parent || child.cache.project && child.cache.project.parentProjectId !== parent.id)
            return;
          child.observeSummary(row.summary);
        },
        projectRequest: ({ path, signal, body, key, method }, binding) => executeHttpRequest({
          url: this.#endpoint + path, fetch: this.#transport(binding),
          method: method ?? (key ? "POST" : "GET"), body, subprojectCreate: !!key,
          signal: signal ? AbortSignal.any([signal, this.#lifetime.signal]) : this.#lifetime.signal,
          headers: { Authorization: "Bearer " + this.#options.apiKey, Accept: "application/json",
            ...(body && { "Content-Type": "application/json" }), ...(key && { "Idempotency-Key": key }) },
          allowRetry: !method, retryPolicy: normalizeRetryPolicy(this.#options.retryPolicy),
          allowInsecureHttp: !!this.#options.allowInsecureHttp,
        }),
        bind: (binding, hello) => this.#bind(binding, hello),
        get: <T>(path: string, opts: Call | undefined, b: Binding) =>
          this.#get<T>(path, opts, b),
        post: (b, stream, body, signal, checkNativeSend) => executeHttpRequest({
          url: this.#endpoint + b.path + (stream ? "/messages:stream" : "/messages:send"),
          method: "POST", body, signal, fetch: this.#transport(b),
          headers: { Authorization: "Bearer " + this.#options.apiKey,
            "Content-Type": "application/json", Accept: stream ? "text/event-stream" : "application/json" },
          allowRetry: !stream && b.cache.project?.parentProjectId === null, checkNativeSend, retryPolicy: normalizeRetryPolicy(this.#options.retryPolicy),
          allowInsecureHttp: !!this.#options.allowInsecureHttp,
        }),
        agent: (b, alias) => this.#agent(b, alias),
        check: () => this.#checkKey(),
        invalid: error => this.#invalidate(error.code, error),
        on: (type, fn) => this.on(type, fn),
        emit: event => {
          for (const entry of this.#listeners) {
            if (entry.type !== event.type) continue;
            queueMicrotask(() => {
              if (!this.#listeners.has(entry)) return;
              try { Promise.resolve(entry.fn(structuredClone(event))).catch(() => {}); }
              catch { /* isolate observers */ }
            });
          }
        },
      });
      this.#refs.set(ref, b);
    }
    return b;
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
    const selector = b.declaration.subproject;
    const parent = selector && this.#refs.get(selector.parent);
    if (parent && (parent.id && parent.id !== p.parentProjectId ||
        parent.cache.project && parent.cache.project.accessClient !== p.accessClient))
      throw failure("identity_mismatch", "AuthorizationError");
    const other = this.#refs.get(p.id);
    if (other?.cache.project && (other.cache.project.parentProjectId !== p.parentProjectId ||
        other.cache.project.accessClient !== p.accessClient ||
        selector && other.declaration.subproject &&
        selector.externalProjectId !== other.declaration.subproject.externalProjectId))
      throw failure("identity_mismatch", "AuthorizationError");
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
          connection: this.#closed ? "Closed" : "Unauthorized",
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
      const signal = AbortSignal.any([this.#lifetime.signal, ...(init?.signal ? [init.signal] : [])]);
      const res = await (this.#options.fetch ?? globalThis.fetch)(url, { ...init, signal });
      if ([401, 403, 404].includes(res.status)) {
        // A truncated authorization error must not look like a retryable fetch failure.
        const err = parseApiError(res.status, await res.text().catch(() => ""), res.headers.get("retry-after"));
        signal.throwIfAborted();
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

function requirementTaskPath(project: Binding, name: string, taskId: string) {
  if (typeof name !== "string" || !/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(name) ||
      typeof taskId !== "string" || !/^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$/.test(taskId))
    throw failure("invalid_request", "ConfigurationError");
  return project.path + "/requirements/" + name + "/tasks/" + encodeURIComponent(taskId);
}

function decodeTask(id: string) {
  return (data: unknown) => {
    if (!validTask(data) || data.taskId !== id) throw failure("invalid_task", "ExecutionError");
    return data;
  };
}

interface Host {
  endpoint: string;
  control: Control;
  acquire: (d: Declaration) => Binding;
  release: (b: Binding) => void;
  projectRequest: (request: Parameters<SubprojectRequest>[0], binding?: Binding) => Promise<Response>;
  invalidateReads: (project: ProjectResult) => void;
  observeChild: (parent: Binding, row: SubprojectObservation) => void;
  bind: (b: Binding, h: PlanResult) => void;
  get: <T>(path: string, opts: Call | undefined, b: Binding) => Promise<T>;
  post: (b: Binding, stream: boolean, body: string, signal?: AbortSignal, checkNativeSend?: () => void) => Promise<Response>;
  agent: (b: Binding, alias: string) => AgentClient;
  check: () => boolean;
  invalid: (error: CorgiApiError) => void;
  on: (type: EventType, fn: Listener) => () => void;
  emit: Listener;
}

class Binding {
  users = 0;
  persistent = false;
  id?: string;
  cache: Cache;
  private readonly messages = new Messages();
  private sends = new AbortController();
  private redirect?: Binding;
  private active?: AbortController;
  readonly pendingReads = new Set<Set<string>>();
  readonly waiters = new Set<() => void>();
  private flight?: Promise<void>;
  private pollTimer?: NodeJS.Timeout;
  private expiryTimer?: NodeJS.Timeout;
  private failures = 0;
  private earliest = 0;

  constructor(declaration: Declaration, private host: Host) {
    this.cache = new Cache(declaration);
  }

  get declaration() { return this.cache.declaration; }

  get path() {
    return "/v1/projects/" + this.id;
  }
  get current(): Binding {
    return this.redirect ?? this;
  }

  start() {
    if (this.cache.state !== "CLOSED" && this.host.check() && !this.redirect && !this.flight)
      void this.refresh().catch(() => {});
  }

  private stop() {
    clearTimeout(this.pollTimer);
    clearTimeout(this.expiryTimer);
    this.active?.abort();
    this.active = undefined;
    this.flight = undefined;
  }

  private schedule(delay: number) {
    clearTimeout(this.pollTimer);
    this.pollTimer = setTimeout(() => this.start(), Math.min(2147483647, Math.ceil(delay)));
    this.pollTimer.unref();
  }

  async refresh(signal?: AbortSignal): Promise<void> {
    signal?.throwIfAborted();
    if (this.cache.state === "CLOSED" || !this.host.check()) throw this.cache.error ?? new ProjectUnavailableError(this.status());
    if (!this.flight) {
      const delay = this.earliest - performance.now();
      if (delay > 0) {
        this.schedule(delay);
        throw new CorgiApiError({ statusCode: 429, code: "rate_limited", message: "Refresh deferred",
          retryable: true, retryAfterSeconds: Math.ceil(delay / 1000) });
      }
      clearTimeout(this.pollTimer);
      const ctrl = this.active = new AbortController();
      this.flight = Promise.resolve().then(() => this.sync(ctrl));
    }
    const flight = this.flight;
    if (!signal) return flight;
    let abort!: () => void;
    try {
      await Promise.race([flight, new Promise<never>((_, reject) => {
        abort = () => reject(new DOMException("Aborted", "AbortError"));
        signal.addEventListener("abort", abort, { once: true });
      })]);
    } finally {
      signal.removeEventListener("abort", abort);
    }
  }

  async reload(input: ManifestInput, mode: ReloadMode = "when-approved", signal?: AbortSignal): Promise<Diff> {
    signal?.throwIfAborted();
    if (mode !== "when-approved" && mode !== "immediate") throw failure("invalid_mode", "ConfigurationError");
    if (this.declaration.subproject || this.cache.project?.parentProjectId)
      throw failure("permission_denied", "AuthorizationError");
    const current = this.declaration;
    const next = declare({ manifest: input, source: current.source === "hybrid" ? "hybrid" : "manifest",
      registration: current.mode, profile: current.profile, requireOnline: current.requireOnline });
    if (!this.cache.project) {
      await this.refresh(signal);
      if (this.redirect) return this.current.reload(input, mode, signal);
    }
    this.guard();
    const project = this.cache.project!;
    if (project.parentProjectId) throw failure("permission_denied", "AuthorizationError");
    const manifest = next.manifest!;
    if (next.ref !== project.id && next.ref !== project.slug)
      throw failure("project_inaccessible", "AuthorizationError");
    if (manifest.accessClient && manifest.accessClient !== project.accessClient)
      throw failure("access_client_mismatch", "AuthorizationError");
    const delay = this.earliest - performance.now();
    if (delay > 0)
      throw new CorgiApiError({ statusCode: 429, code: "rate_limited", message: "Reload deferred",
        retryable: true, retryAfterSeconds: Math.ceil(delay / 1000) });
    const before = new Map(current.manifest?.agents.map(a => [a.name, a.requirementHash]));
    const after = new Map(manifest.agents.map(a => [a.name, a.requirementHash]));
    const diff: Diff = {
      previousHash: current.manifest?.manifestHash, manifestHash: manifest.manifestHash,
      added: [...after.keys()].filter(k => !before.has(k)),
      removed: [...before.keys()].filter(k => !after.has(k)),
      changed: [...after.keys()].filter(k => before.has(k) && before.get(k) !== after.get(k)),
      pending: [],
    };

    this.stop();
    const ctrl = this.active = new AbortController();
    const combined = signal ? AbortSignal.any([ctrl.signal, signal]) : ctrl.signal;
    this.cache.switching = mode === "immediate";
    this.notify();
    this.flight = this.exchange(next, project.accessClient, combined);
    try {
      await this.flight;
      combined.throwIfAborted();
      diff.pending = this.status().agents!.filter(a => a.pendingApproval).map(a => a.name!);
      return diff;
    } catch (err) {
      if (!combined.aborted && err instanceof CorgiApiError) {
        if (err.retryAfter) this.earliest = performance.now() + err.retryAfter * 1000;
        if (err.category === "AuthenticationError") this.host.invalid(err);
        else if (err.statusCode === 403 || err.code === "project_inaccessible" || err.code === "access_client_mismatch")
          this.finish("UNAUTHORIZED", err.code, err);
      }
      throw err;
    } finally {
      if (this.active === ctrl) {
        this.active = undefined;
        this.flight = undefined;
        this.cache.switching = false;
        this.earliest = Math.max(this.earliest, performance.now() + this.cache.minimum);
        this.schedule(Math.max(this.earliest - performance.now(), this.cache.period * (0.9 + Math.random() * 0.2)));
        this.notify();
      }
    }
  }

  private async exchange(next: Declaration, client: string, signal: AbortSignal) {
    const { hello, base, start } = await this.host.control.hello(next, signal);
    signal.throwIfAborted();
    this.host.bind(this, hello);
    signal.throwIfAborted();
    const p = hello.projects[0]!;
    if (p.accessClient !== client) throw failure("access_client_mismatch", "AuthorizationError");
    const receipt = await this.host.control.submit(next, p, false, signal);
    signal.throwIfAborted();
    this.cache.replace(next, !this.cache.switching);
    this.cache.switching = false;
    this.cache.receipt = receipt;
    this.cache.install(p, base, start);
    this.failures = 0;
  }

  private async sync(ctrl: AbortController) {
    const { signal } = ctrl;
    signal.throwIfAborted();
    const cache = this.cache;
    let retryAfter = 0;
    try {
      if (!cache.project) {
        if (this.sends.signal.aborted) this.sends = new AbortController();
        cache.state = "HANDSHAKING";
        const { hello, base, start } = await this.host.control.hello(this.declaration, signal);
        signal.throwIfAborted();
        this.host.bind(this, hello);
        if (this.redirect) return this.current.refresh();
        signal.throwIfAborted();
        const project = hello.projects[0]!;
        if (project.parentProjectId && project.revision < this.lastAvailabilityRevision)
          throw failure("stale_snapshot");
        const receipt = await this.host.control.submit(this.declaration, project, false, signal);
        signal.throwIfAborted();
        cache.receipt = receipt;
        cache.install(project, base, start);
        if (project.parentProjectId) this.lastAvailabilityRevision = project.revision;
      } else {
        const p = cache.project;
        if (this.declaration.source === "manifest" && !this.declaration.manifest?.agents.length) {
          const { hello, base, start } = await this.host.control.hello(this.declaration, signal);
          signal.throwIfAborted();
          this.host.bind(this, hello);
          signal.throwIfAborted();
          cache.install(hello.projects[0]!, base, start);
          this.failures = 0;
          return;
        }
        const view = cache.nextPoll();
        const tag = view.valid ? view.etag : undefined;
        const next = await this.host.control.poll(view.declaration, p, tag, signal);
        signal.throwIfAborted();
        if (!next) {
          if (!cache.valid || !tag || tag !== cache.etag) throw failure("expired_snapshot");
          cache.success();
        } else {
          const { data, base, etag } = next;
          if (data.revision < p.revision || data.revision === p.revision && data.agents.some(a => {
            const prev = view.project!.agents.find(r => r.name === a.name);
            return prev && Date.parse(prev.observedAt) > Date.parse(a.observedAt);
          })) throw failure("stale_snapshot");
          if (p.parentProjectId && data.revision > p.revision) {
            this.host.invalidateReads(p);
            this.lastAvailabilityRevision = data.revision;
            if (p.agents.some(old => old.bindingId && !data.agents.some(a => a.name === old.name &&
                a.bindingId === old.bindingId && a.bindingRevision === old.bindingRevision)))
              this.messages.clear();
          }
          if (view === cache) cache.install({ ...p, ...data }, base, next.start, etag);
          else cache.installRetained(view, { ...p, ...data }, base, next.start);
        }
      }
      this.failures = 0;
    } catch (err) {
      if (signal.aborted) {
        if (this.redirect) return this.current.refresh();
        throw signal.reason;
      }
      const error = err instanceof CorgiApiError ? err : failure("invalid_snapshot");
      if (error.category === "AuthenticationError") this.host.invalid(error);
      else if (error.category === "AuthorizationError" || error.category === "VersionConflictError" ||
          !cache.project && !error.retryable) {
        if (cache.project) this.host.invalidateReads(cache.project);
        this.finish(error.category === "AuthorizationError" ? "UNAUTHORIZED" : "UNAVAILABLE", error.code, error);
      } else {
        this.failures++;
        retryAfter = (error.retryAfter ?? 0) * 1000;
        cache.failed(error);
        cache.etag = undefined;
        if (!cache.project) cache.reason = error.code;
      }
      throw error;
    } finally {
      if (this.active === ctrl) {
        this.active = undefined;
        this.flight = undefined;
        const floor = Math.max(cache.minimum, retryAfter);
        this.earliest = performance.now() + floor;
        const interval = this.failures ? 5000 * 2 ** (this.failures - 1) : cache.period;
        this.schedule(Math.max(floor, Math.min(60000, interval * (0.9 + Math.random() * 0.2))));
        this.notify();
      }
    }
  }

  // Summary revisions are per child. Availability revisions belong to the workspace.
  private lastAvailabilityRevision = 0;
  private summaryVersion?: string;
  private summaryRevision = 0;

  observeSummary(summary: SubprojectObservation["summary"]) {
    if (!summary?.permissions.access) {
      this.finish("UNAUTHORIZED", "project_inaccessible");
      return;
    }
    if (summary.revision < this.summaryRevision) throw failure("stale_snapshot");
    this.summaryRevision = summary.revision;
    const { rename, archive } = summary.permissions;
    const version = [summary.revision, rename, archive].join("/");
    if (summary.status === "ARCHIVED") this.finish("UNAVAILABLE", "archived");
    else if ((this.summaryVersion && version !== this.summaryVersion) ||
        (summary.status === "PENDING_CONFIGURATION" && this.cache.project?.available) ||
        (summary.available > 0 && this.cache.project && !this.cache.project.available))
      this.finish("UNAVAILABLE", "stale_snapshot");
    this.summaryVersion = version;
  }

  merge(other: Binding) {
    this.stop();
    other.users += this.users;
    other.persistent ||= this.persistent;
    this.redirect = other;
    for (const waiter of this.waiters) other.waiters.add(waiter);
    this.waiters.clear();
    other.notify();
  }

  finish(state: "CLOSED" | "UNAUTHORIZED" | "UNAVAILABLE", reason: string, error?: CorgiApiError) {
    this.stop();
    this.sends.abort();
    this.messages.clear();
    this.cache.state = state;
    this.cache.reason = reason;
    this.cache.clear();
    this.cache.error = error;
    this.notify();
  }

  private notify() {
    clearTimeout(this.expiryTimer);
    const delay = this.cache.nextExpiry();
    if (Number.isFinite(delay)) {
      this.expiryTimer = setTimeout(() => this.notify(), Math.min(2147483647, Math.ceil(delay)));
      this.expiryTimer.unref();
    }
    for (const waiter of this.waiters) waiter();
    if (this.cache.state !== "CLOSED")
      for (const event of this.cache.changes(this.id ?? this.declaration.ref)) this.host.emit(event);
  }

  status(alias?: string): Status {
    this.host.check();
    return this.cache.status(alias);
  }

  guard() {
    if (!this.host.check() || !this.id || !this.cache.project)
      throw new ProjectUnavailableError(this.status());
  }

  private async submit(name: string, request: MessageRequest, stream: boolean, opts?: Call) {
    this.guard();
    const req = message(request);
    const original = req.taskId && this.messages.original(req.taskId, req.contextId, name);
    const selected = () => original ? this.cache.continuation(name, original) : this.status(name);
    const status = selected();
    if (!status.available || !status.bindingId || !status.bindingRevision)
      throw new AgentUnavailableError(status);
    if (req.taskId !== undefined && !this.cache.project?.permissions.actions.includes("resume"))
      throw failure("permission_denied", "AuthorizationError");
    const { bindingId, bindingRevision } = status;
    const { body, decode } = this.messages.prepare({ name, bindingId, bindingRevision }, req,
      status.manifestHash);
    if (!original) this.cache.remember(status);
    const generation = this.declaration;
    const checkPin = () => {
      const current = selected();
      if (!current.available) throw new AgentUnavailableError(current);
      if (this.current !== this || this.declaration !== generation ||
          current.bindingId !== bindingId || current.bindingRevision !== bindingRevision)
        throw failure("version_mismatch", "VersionConflictError");
    };
    const signal =
      AbortSignal.any([this.sends.signal, ...(opts?.signal ? [opts.signal] : [])]);
    try {
      const response = await this.host.post(this, stream, body, signal, stream ? undefined : checkPin);
      if (response.status !== 200) {
        await response.body?.cancel();
        throw failure("invalid_response", "ExecutionError");
      }
      return { response, decode, signal };
    } catch (err) {
      if (err instanceof CorgiApiError) {
        if (["project_suspended", "access_client_mismatch"].includes(err.code)) {
          this.finish("UNAUTHORIZED", err.code, err);
        } else if (["agent_not_configured", "version_mismatch", "version_conflict", "binding_conflict", "binding_disabled",
          "binding_revoked", "resource_revoked", "target_disabled", "dependency_unavailable",
          "permission_denied"].includes(err.code)) {
          if (!this.cache.deny(name, bindingId, bindingRevision, err.code)) throw err;
          this.cache.etag = undefined;
          if (this.active) {
            this.stop();
            this.cache.switching = false;
            this.schedule(Math.max(0, this.earliest - performance.now()));
          }
          this.notify();
        }
      }
      throw err;
    }
  }

  private observable(alias?: string) {
    return {
      status: () => this.current.status(alias),
      refresh: (signal?: AbortSignal) => this.current.refresh(signal),
      on: (type: EventType, fn: Listener) => this.host.on(type, e => {
        if (e.projectId === (this.current.id ?? this.current.declaration.ref) && (!alias || alias === e.name))
          return fn(e);
      }),
      isAvailable: () => this.current.status(alias).state === "AVAILABLE",
      waitUntilAvailable: (opts: Wait) => wait([this.current], opts, false, alias),
      waitUntilReady: (opts: Wait) => wait([this.current], opts, true, alias),
    };
  }

  readonly handle = {
    ...this.observable(),
    subprojectRef: (externalProjectId: string): SubprojectClient => childReference(this.current, this.host, externalProjectId),
    ...subprojects(() => {
      const b = this.current;
      if (!this.host.check()) throw b.cache.error ?? failure("closed");
      if (b.declaration.subproject || b.cache.project?.parentProjectId) throw failure("invalid_state");
      return b.id ?? b.declaration.ref;
    }, request => this.host.projectRequest(request), row => this.host.observeChild(this.current, row),
      this.pendingReads),
    reloadManifest: (input: ManifestInput, mode?: ReloadMode, signal?: AbortSignal) =>
      this.current.reload(input, mode, signal),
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
      throw failure("invalid_agent_name", "ConfigurationError");
    const get = () => this.current.host.agent(this.current, alias);
    const requirementTask = async (id: string, cancel: boolean, opts?: Call):
      Promise<Task & Pick<NativeTask, "output" | "executionReceipt" | "toolCall">> => {
      const project = this.current;
      project.guard();
      const path = requirementTaskPath(project, alias, id);
      const response = await project.host.projectRequest({
        path: cancel ? path + ":cancel" : path, signal: opts?.signal,
        ...(cancel && { method: "POST", body: "{}" }),
      }, project);
      const data: unknown = await response.json().catch(() => undefined);
      opts?.signal?.throwIfAborted();
      const { taskId, status, ...fields } = decodeTask(id)(data);
      return { id: taskId, status: { state: status }, ...fields };
    };
    const sendMessage = async (req: MessageRequest, opts?: Call): Promise<SendMessageResponse> => {
      const { response, decode } = await this.current.submit(alias, req, false, opts);
      return { task: decode(await response.text()) };
    };
    const binding = this;
    async function* streamMessage(req: MessageRequest, opts?: Call) {
      const { response, decode, signal } = await binding.current.submit(alias, req, true, opts);
      yield* events(response, decode, signal);
    }
    return {
      ...this.observable(alias),
      isOnline: () => this.current.status(alias).online === "online",
      info: (): Readonly<Status> => Object.freeze(this.current.status(alias)),
      capabilities: (): readonly string[] => Object.freeze(this.current.status(alias).capabilities ?? []),
      isReady: () => !!this.current.status(alias).ready,
      send: (input: MessageInput, opts?: SendOptions) =>
        sendMessage({ input, messageId: opts?.messageId }, opts),
      sendMessage,
      streamMessage,
      stream: streamMessage,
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
      getTask: (id: string, opts?: Call) => requirementTask(id, false, opts),
      listTasks: async (query?: ListTasksQuery, opts?: Call) => get().listTasks(query, opts),
      cancelTask: (id: string, opts?: Call) => requirementTask(id, true, opts),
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

export interface SubprojectClient {
  open(opts?: Call): Promise<void>;
  status(opts?: Call): Promise<SubprojectDetail>;
  refresh(opts?: Call): Promise<void>;
  getTask(name: string, taskId: string, opts?: Call): Promise<NativeTask>;
  cancelTask(name: string, taskId: string, opts?: Call): Promise<NativeTask>;
  submitToolResult(name: string, taskId: string, result: ToolResult, opts?: Call): Promise<NativeTask>;
  verifyReceipt(name: string, taskId: string, receipt: ExecutionReceipt, opts?: Call): Promise<boolean>;
  getTaskResources(name: string, taskId: string, opts?: Call): Promise<TaskResources>;
  invoke(name: string, request: MessageRequest, opts?: Call): Promise<SendMessageResponse>;
  streamMessage(name: string, request: MessageRequest, opts?: Call): AsyncGenerator<NativeStreamEvent>;
  close(): Promise<void>;
}

function childReference(parent: Binding, host: Host, externalProjectId: string): SubprojectClient {
  const { ref, profile, requireOnline } = parent.declaration;
  const declaration = declare({ subproject: { parent: ref, externalProjectId }, profile, requireOnline });
  const lifetime = new AbortController();
  let lease: Binding | undefined;

  async function use<T>(opts: Call | undefined, action: (b: Binding, signal: AbortSignal) => Promise<T>,
    agentName?: string, refresh = false): Promise<T> {
    const signal = opts?.signal ? AbortSignal.any([lifetime.signal, opts.signal]) : lifetime.signal;
    try {
      signal.throwIfAborted();
      if (!host.check()) throw parent.current.cache.error ?? failure("closed");
      if (!parent.current.cache.project) await parent.current.refresh(signal);
      signal.throwIfAborted();
      const source = parent.current.cache.project;
      if (!source || source.parentProjectId) throw failure("invalid_state");
      lease ??= host.acquire(declaration);
      const binding = lease.current;
      if (agentName && !binding.cache.project &&
          (binding.cache.state === "UNAUTHORIZED" || binding.cache.reason === "archived"))
        throw binding.cache.error ?? new ProjectUnavailableError(binding.status());
      if (refresh || !binding.cache.project) await binding.refresh(signal);
      signal.throwIfAborted();
      const child = binding.current;
      const project = child.cache.project;
      if (!project || project.parentProjectId !== source.id || project.accessClient !== source.accessClient)
        throw failure("identity_mismatch", "AuthorizationError");
      return await action(child, signal);
    } catch (err) {
      throw childError(err, agentName);
    }
  }

  function childError(err: unknown, agentName?: string) {
    if (!(err instanceof CorgiApiError)) return err;
    return new CorgiApiError({ ...err, message: err.message, cause: err, externalProjectId, agentName,
      retryable: err.code === "agent_not_configured" ? false : err.retryable });
  }

  function taskRequest<T>(name: string, taskId: string, suffix: string, opts: Call | undefined,
    decode: (data: unknown) => T, payload?: object, validate?: (value: unknown) => boolean) {
    return use(opts, async (child, signal) => {
      const path = requirementTaskPath(child, name, taskId) + suffix;
      let body: string | undefined;
      if (validate || payload) {
        try {
          body = JSON.stringify(payload);
          if (validate && !validate(JSON.parse(body))) throw Error();
        } catch {
          throw failure("invalid_request", "ConfigurationError");
        }
      }
      const response = await host.projectRequest({ path, signal, body, method: body ? "POST" : undefined });
      const data: unknown = await response.json().catch(() => undefined);
      signal.throwIfAborted();
      return decode(data);
    }, name);
  }

  return {
    getTask: (name, id, opts) => taskRequest(name, id, "", opts, decodeTask(id)),
    cancelTask: (name, id, opts) => taskRequest(name, id, ":cancel", opts, decodeTask(id), {}),
    submitToolResult: (name, id, result, opts) =>
      taskRequest(name, id, "/tool-results", opts, decodeTask(id), result, validResult),
    verifyReceipt: (name, id, receipt, opts) => taskRequest(name, id, "/receipt:verify", opts, data => {
      if (!data || typeof data !== "object" || !("valid" in data) || data.valid !== true)
        throw failure("invalid_response", "ExecutionError");
      return true;
    }, receipt, validReceipt),
    getTaskResources: (name, id, opts) => taskRequest(name, id, "/resources", opts, data => {
      if (!validResources(data)) throw failure("invalid_response", "ExecutionError");
      return data;
    }),
    open: opts => use(opts, async () => {}),
    refresh: opts => use(opts, async () => {}, undefined, true),
    status: opts => use(opts, async (child, signal) => {
      // Availability lacks the six-state summary. Never install detail as heartbeat evidence.
      const detail = await parent.handle.getSubproject(child.id!, { signal });
      signal.throwIfAborted();
      if (child.cache.state === "UNAUTHORIZED" || child.cache.state === "CLOSED") child.guard();
      if (detail.externalProjectId !== externalProjectId) {
        child.finish("UNAUTHORIZED", "identity_mismatch");
        throw failure("identity_mismatch", "AuthorizationError");
      }
      // Refresh the shared lease after invalidation, even if the caller only monitors status.
      if (child.cache.reason === "stale_snapshot") await child.refresh(signal);
      return detail;
    }),
    invoke: (name, request, opts) => use(opts, (child, signal) =>
      child.handle.agent(name).sendMessage(request, { signal }), name),
    async *streamMessage(name, request, opts) {
      const stream = await use(opts, async (child, signal) =>
        child.handle.agent(name).streamMessage(request, { signal }), name);
      // The native generator submits and decodes only during iteration.
      try {
        yield* stream;
      } catch (err) {
        throw childError(err, name);
      }
    },
    async close() {
      if (lifetime.signal.aborted) return;
      lifetime.abort(failure("closed"));
      if (lease) host.release(lease.current);
      lease = undefined;
    },
  };
}

export type ProjectClient = Binding["handle"];
export type ProjectAgent = ReturnType<ProjectClient["agent"]>;

function wait(bindings: Binding[], { timeout, signal }: Wait, ready: boolean, alias?: string) {
  return new Promise<boolean>((resolve, reject) => {
    if (!Number.isSafeInteger(timeout) || timeout <= 0 || timeout > 2147483647) throw RangeError("timeout");
    const timer = setTimeout(() => done(false), timeout);
    const abort = () => done(new DOMException("Aborted", "AbortError"));
    const done = (result: boolean | Error) => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", abort);
      for (const b of bindings) b.current.waiters.delete(check);
      if (typeof result === "boolean") resolve(result);
      else reject(result);
    };
    const check = () => {
      let satisfied = true;
      for (const binding of bindings) {
        const b = binding.current;
        const s = b.status(alias);
        if (b.cache.error && !b.cache.recovering) return done(b.cache.error);
        if (s.state === "CLOSED" || s.state === "UNAUTHORIZED") return done(new ProjectUnavailableError(s));
        const required = alias ? [s] : s.agents!.filter(a => a.required);
        for (const a of required) {
          if (!a.available && (a.registration && ["rejected", "revoked", "retired"].includes(a.registration) ||
              ["permission_denied", "version_conflict", "version_mismatch", "binding_revoked", "resource_revoked", "rejected"].includes(a.reason ?? "")))
            return done(new AgentUnavailableError(a));
          if (!(ready ? a.ready : a.available)) satisfied = false;
        }
        if (s.state !== "AVAILABLE" || b.cache.switching) satisfied = false;
      }
      if (satisfied) done(true);
    };
    if (signal?.aborted) return abort();
    signal?.addEventListener("abort", abort, { once: true });
    for (const b of bindings) b.waiters.add(check);
    check();
  });
}
