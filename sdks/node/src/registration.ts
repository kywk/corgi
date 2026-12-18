import { randomUUID } from "node:crypto";
import { Ajv2020 } from "ajv/dist/2020.js";
import formats from "ajv-formats";
import schemas from "./responses.cjs";
import { CorgiApiError } from "./errors.js";
import { executeHttpRequest, normalizeRetryPolicy, sleepWithSignal, validateUrl } from "./http.js";
import { validate, type ManifestInput, type Manifest, type ResourceIndex } from "./manifest/index.js";
import { ManifestError, check, limit, parseJSON } from "./manifest/json.js";
import type { FetchLike, RetryPolicy } from "./types.js";

export type Source = "discover" | "manifest" | "hybrid";
export type RegistrationMode = "auto" | "verify-only";
export type Profile = "standard" | "background" | "realtime";
export interface SubprojectSelector {
  parent: string;
  externalProjectId: string;
}
export interface ProjectOptions {
  subproject?: SubprojectSelector;
  profile?: Profile;
  requireOnline?: boolean;
  ref?: string;
  source?: Source;
  manifest?: ManifestInput;
  registration?: RegistrationMode;
}
export interface Options extends ProjectOptions {
  instanceId?: string | false;
  appName?: string;
  appVersion?: string;
  endpoint: string;
  apiKey: string;
  projects?: readonly (string | ProjectOptions)[];
  fetch?: FetchLike;
  allowInsecureHttp?: boolean;
  retryPolicy?: RetryPolicy;
  maxAttempts?: number;
  timeoutMs?: number;
  backoffMs?: number;
  maxBackoffMs?: number;
}
export interface Problem {
  code: string;
  message: string;
  traceId: string;
  retryable: boolean;
  actionRequired: "admin" | "consumer" | "none";
  reasons?: string[];
  retryAfter?: number;
  index?: number;
}
export type RegistrationState = "submitted" | "pending_review" | "reviewing" | "testing" |
  "changes_requested" | "rejected" | "approved" | "enabled" | "disabled" | "retired" | "revoked";
interface Pin {
  bindingId?: string;
  bindingRevision?: number;
}
export interface AgentStatus extends Pin {
  name: string;
  enabled: boolean;
  online: "online" | "offline" | "unknown";
  available: boolean;
  ready: boolean;
  observedAt: string;
  onlineValidUntil: string;
  statusValidUntil: string;
  lastOnlineAt?: string;
  reason?: string;
  error?: Problem;
  registration?: RegistrationState;
  allowQueue?: boolean;
  activeRevision?: number;
  desiredRevision?: number;
  pendingApproval?: boolean;
  capabilities?: string[];
}
export interface RegistrationItem extends Pin {
  name: string;
  kind: "agent" | "skill" | "harness" | "namespace" | "retirement";
  itemId: string;
  revision: number;
  status: RegistrationState;
  actionRequired: Problem["actionRequired"];
  dependencies?: string[];
  suggestion?: string;
  error?: Problem;
}
export interface Registration {
  registrationId: string;
  items: RegistrationItem[];
  errors?: Problem[];
}
export interface ProjectSummary {
  id: string;
  slug: string | null;
  name: string;
  parentProjectId: string | null;
}
export interface ProjectResult extends ProjectSummary {
  index: number;
  accessClient: string;
  permissions: { access: true; createSubproject: boolean; actions: string[] };
  available: boolean;
  revision: number;
  agents: AgentStatus[];
  missing: ResourceIndex[];
  errors?: Problem[];
  serverMinInterval?: number;
}
export interface PlanResult {
  workspace: { id: string; name: string };
  apiKey: { name: string; expiresAt: string | null };
  protocolVersion: "1.0";
  supported: string[];
  negotiated: string[];
  projects: ProjectResult[];
  errors: Problem[];
}
export interface RegistrationResult extends PlanResult {
  projects: (ProjectResult & { registration?: Registration })[];
}

const ajv = new Ajv2020({ strict: false, ownProperties: true });
(formats as unknown as typeof import("ajv-formats").default)(ajv);
const text = { type: "string", minLength: 1 };
const digest = { type: "string", pattern: "^[a-f0-9]{64}$" };
const timestamp = { type: "string", format: "date-time" };
const record = (properties: Record<string, unknown>) => ({
  type: "object", properties, required: Object.keys(properties), additionalProperties: false,
});
const array = (items: object) => ({ type: "array", items });
const receipt = record({
  receiptId: text, taskId: text, nodeId: text, attemptId: text,
  leaseVersion: { type: "integer", maximum: Number.MAX_SAFE_INTEGER },
  resultDigest: digest, issuedAt: timestamp, expiresAt: timestamp,
});
const { Message, Task } = schemas.components.schemas;
function nativeSchema(base: typeof Task, fields: Record<string, unknown>) {
  return { ...schemas, ...base, properties: { ...fields, ...base.properties } };
}
export const validMessage = ajv.compile(nativeSchema(Message, {
  consumerTools: array(record({ name: text, execution: { const: "consumer" } })),
}));
const taskSchema = ajv.compile<import("./messages.js").NativeTask>(nativeSchema(Task, {
  executionReceipt: receipt,
  toolCall: record({ toolCallId: text, name: text, arguments: { type: "object" } }),
}));
export function validTask(value: unknown): value is import("./messages.js").NativeTask {
  return taskSchema(value) && (!value.executionReceipt || value.executionReceipt.taskId === value.taskId);
}
export const validReceipt = ajv.compile(receipt);
export const validResult = ajv.compile(record({
  toolCallId: text, messageId: Message.properties.messageId,
  status: { enum: ["completed", "failed"] }, output: Message.properties.input,
}));
export const validResources = ajv.compile<import("./messages.js").TaskResources>(record({
  skills: array(record({
    name: text, version: text, manifestSha256: digest, loaded: { const: true },
    files: array(record({ path: { ...text, pattern: "^(?!/|[A-Za-z]:|.*(?:^|/)[.]{1,2}(?:/|$)|.*\\\\).+" }, sha256: digest })),
  })),
}));
export function subprojectSchema<T>(name: string) {
  return ajv.compile<T>({ ...schemas, $ref: "#/components/schemas/" + name });
}
const processId = randomUUID();
export type Snapshot = Pick<ProjectResult, "id" | "accessClient" | "available" | "revision" | "agents" | "serverMinInterval">;
const snapshot = ajv.compile<Snapshot>({ ...schemas, $ref: "#/components/schemas/Snapshot" });
const handshake = ajv.compile<PlanResult>({ ...schemas, $ref: "#/components/schemas/HandshakeResult" });
const registration = ajv.compile<Registration>({ ...schemas, $ref: "#/components/schemas/Registration" });

function reference(ref: string | undefined) {
  check(typeof ref === "string" &&
    /^(?:prj_[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}|(?!.*--)[a-z0-9][a-z0-9-]{1,61}[a-z0-9])$/.test(ref),
    "Invalid project reference");
  return ref;
}

export interface Declaration {
  subproject?: SubprojectSelector;
  ref: string;
  source: Source;
  mode: RegistrationMode;
  manifest?: Manifest;
  body: string;
  profile: Profile;
  requireOnline: boolean;
}

export function declare(p: ProjectOptions, defaults: ProjectOptions = {}): Declaration {
  check(p && typeof p === "object");
  const manifest = p.manifest === undefined ? undefined : validate(p.manifest);
  const project = manifest?.project;
  let subproject: SubprojectSelector | undefined;
  if (p.subproject !== undefined) {
    check(p.subproject && typeof p.subproject === "object" && p.ref === undefined && !manifest &&
      Object.keys(p.subproject).every(k => k === "parent" || k === "externalProjectId") &&
      typeof p.subproject.externalProjectId === "string" && /^[A-Za-z0-9_.-]{1,128}$/.test(p.subproject.externalProjectId),
      "Invalid subproject selector");
    subproject = { parent: reference(p.subproject.parent), externalProjectId: p.subproject.externalProjectId };
  }
  const ref = subproject ? subproject.parent + "/" + subproject.externalProjectId :
    reference(p.ref ?? (typeof project === "string" ? project : project?.id));
  if (project) check(typeof project === "string" ? ref === project :
    ref === project.id || ref === project.slug, "Project mismatch");
  const source = p.source ?? defaults.source ?? (manifest ? "manifest" : "discover");
  const mode = p.registration ?? defaults.registration ?? "auto";
  check(defaults.registration !== "verify-only" || mode === "verify-only", "Cannot override verify-only");
  check(mode === "auto" || mode === "verify-only", "Invalid registration mode");
  let request: string;
  if (source === "discover") {
    check(!manifest, "Discovery cannot carry a manifest");
    request = JSON.stringify({ ...(subproject ? { subproject } : { ref }), source, manifestVersion: "1.0" });
  } else {
    check(manifest && (source === "manifest" || source === "hybrid"), "Manifest required");
    request = manifest.handshake(source);
  }
  // Keep exact decimals in the already serialized project.
  const body = '{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],' +
    '"optional":["incremental_sync"]},"projects":[' + request + ']}';
  limit(Buffer.byteLength(body), 4 << 20);
  const profile = p.profile ?? defaults.profile ?? "standard";
  const requireOnline = p.requireOnline ?? defaults.requireOnline ?? false;
  check(["standard", "background", "realtime"].includes(profile) && typeof requireOnline === "boolean");
  return { ref, subproject, source, mode, manifest, body, profile, requireOnline };
}

export function failure(code: string, category = "HandshakeError") {
  return new CorgiApiError({ statusCode: 0, code, category, message: code, retryable: false });
}

export function problemError(p: Problem) {
  return new CorgiApiError({ ...p, statusCode: 0, retryAfterSeconds: p.retryAfter });
}

function verify(data: unknown, d: Declaration): PlanResult {
  if (!handshake(data) || !data.workspace || !data.apiKey || !data.supported.includes("agent_bindings") ||
      !data.negotiated.includes("agent_bindings") ||
      data.negotiated.some(x => !data.supported.includes(x) ||
        !["agent_bindings", "incremental_sync"].includes(x)) ||
      data.projects.length + data.errors.length !== 1 ||
      (data.projects[0] ?? data.errors[0])?.index !== 0)
    throw failure("invalid_handshake");
  const p = data.projects[0];
  if (!p) {
    if (d.source === "hybrid" && data.errors[0]?.code === "binding_conflict")
      throw failure("version_conflict", "VersionConflictError");
    return data;
  }
  const m = d.manifest;
  const selector = d.subproject;
  if (p.parentProjectId !== null && (p.parentProjectId === p.id || p.permissions.createSubproject ||
      p.slug !== null || d.source !== "discover" || p.missing.length || !selector && d.ref !== p.id))
    throw failure("invalid_handshake");
  const matches = selector
    ? p.parentProjectId && (!selector.parent.startsWith("prj_") || selector.parent === p.parentProjectId)
    : d.ref === p.id || d.ref === p.slug;
  if (!matches || typeof m?.project === "object" &&
      (m.project.id !== p.id || m.project.slug !== undefined && m.project.slug !== p.slug))
    throw failure("project_inaccessible", "AuthorizationError");
  if (m?.accessClient && m.accessClient !== p.accessClient)
    throw failure("access_client_mismatch", "AuthorizationError");
  const actions = p.permissions?.actions ?? [];
  if (p.permissions.createSubproject && !actions.includes("discover")) throw failure("invalid_handshake");
  const exact = d.source === "manifest" && (actions.includes("invoke") ||
    actions.includes("requestAgent") || !m?.agents.length &&
    actions.some(action => action === "registerSkill" || action === "registerHarness"));
  if (!actions.includes("discover") && !exact)
    throw failure("permission_denied", "AuthorizationError");
  const names = new Set<string>();
  for (const row of p.agents) {
    const demand = m?.agents.find(a => a.name === row.name);
    if (d.source === "hybrid" && row.error?.code === "binding_conflict")
      throw failure("version_conflict", "VersionConflictError");
    if (d.source === "manifest" && !demand) throw failure("invalid_handshake");
    if (names.has(row.name) || demand?.bindingId && row.bindingId &&
        (demand.bindingId !== row.bindingId || demand.bindingRevision !== row.bindingRevision))
      throw failure("version_conflict", "VersionConflictError");
    names.add(row.name);
  }
  if (d.source === "hybrid" && p.errors?.some(e => e.code === "binding_conflict"))
    throw failure("version_conflict", "VersionConflictError");
  if (p.missing.length) {
    if (!m || p.missing.some(r => !actions.includes(r.kind === "skill" ? "registerSkill" : "registerHarness")))
      throw failure("permission_denied", "AuthorizationError");
    try { m.register(p.missing); } catch { throw failure("invalid_missing"); }
  }
  return data;
}

export class Control {
  readonly endpoint: string;
  readonly declarations: Declaration[];
  private readonly attempts: number;
  private readonly timeout: number;
  private readonly backoff: number;
  private readonly maxBackoff: number;

  constructor(private readonly options: Options, background = false) {
    for (const value of [options.appName, options.appVersion])
      check(value === undefined || typeof value === "string" && /^[a-zA-Z0-9._-]{1,64}$/.test(value));
    check(options.instanceId === undefined || options.instanceId === false ||
      typeof options.instanceId === "string" && /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(options.instanceId));
    let url: URL;
    try { url = validateUrl(options.endpoint, !!options.allowInsecureHttp); }
    catch { throw new ManifestError("Invalid endpoint"); }
    check(!url.search && !url.hash && typeof options.apiKey === "string" && /^\S+$/.test(options.apiKey),
      "Invalid connection options");
    this.endpoint = url.href.replace(/\/+$/, "");
    this.attempts = options.maxAttempts ?? 3;
    check(Number.isInteger(this.attempts) && this.attempts >= 1 && this.attempts <= 3, "Invalid maxAttempts");
    this.timeout = options.timeoutMs ?? 5000;
    this.backoff = options.backoffMs ?? 5000;
    this.maxBackoff = options.maxBackoffMs ?? 60000;
    for (const ms of [this.timeout, this.backoff, this.maxBackoff])
      check(Number.isSafeInteger(ms) && ms > 0 && ms <= 2147483647, "Invalid timing");
    if (background) {
      this.attempts = 1;
      this.timeout = Math.min(this.timeout, 5000);
    }
    if (options.registration !== undefined)
      check(["auto", "verify-only"].includes(options.registration), "Invalid registration mode");
    if (options.source !== undefined)
      check(["discover", "manifest", "hybrid"].includes(options.source), "Invalid source");
    if (options.projects !== undefined) {
      check(Array.isArray(options.projects) && options.projects.length &&
        options.manifest === undefined && options.ref === undefined && options.subproject === undefined);
      this.declarations = Array.from(options.projects, p =>
        declare(typeof p === "string" ? { ref: p } : p, options));
    } else this.declarations = [declare(options)];
    check(new Set(this.declarations.map(d => d.ref)).size === this.declarations.length, "Duplicate project");
  }

  async plan(d: Declaration, signal: AbortSignal) {
    return (await this.hello(d, signal)).hello;
  }

  async hello(d: Declaration, signal: AbortSignal) {
    const result = await this.request("/v1/handshake", d.body, signal);
    return { hello: verify(result.data, d), base: result.base, start: result.start };
  }

  async poll(d: Declaration, project: ProjectResult, tag: string | undefined, signal: AbortSignal) {
    const m = d.manifest;
    const opts = this.options;
    const headers: Record<string, string> = {
      "Corgi-Sdk-Language": "node", "Corgi-Sdk-Version": "0.1.0",
    };
    if (opts.instanceId !== false) headers["Corgi-Instance-Id"] = opts.instanceId ?? processId;
    if (opts.appName) headers["Corgi-App-Name"] = opts.appName;
    if (opts.appVersion) headers["Corgi-App-Version"] = opts.appVersion;
    if (m) headers["Corgi-Manifest-Hash"] = m.manifestHash;
    let path = "/v1/projects/" + project.id + "/availability";
    let body: string | undefined;
    // A handshake does not guarantee a persisted Manifest index.
    if (m?.agents.length) {
      path += "/query";
      body = JSON.stringify({ manifestHash: m.manifestHash, includeDiscovered: d.source === "hybrid",
        agents: m.agents.map(({ name, requirementHash, bindingId, bindingRevision }) =>
          ({ name, requirementHash, bindingId, bindingRevision })) });
    } else if (tag) headers["If-None-Match"] = tag;
    const result = await this.request(path, body, signal, headers);
    const { data, base, etag } = result;
    if (data === undefined && tag && tag === etag && !body) return;
    if (!snapshot(data) || !Number.isSafeInteger(data.revision)) throw failure("invalid_snapshot");
    if (data.id !== project.id || data.accessClient !== project.accessClient)
      throw failure("identity_mismatch", "AuthorizationError");
    const names = new Set<string>();
    for (const row of data.agents) {
      const demand = m?.agents.find(a => a.name === row.name);
      if (d.source === "manifest" && !demand) throw failure("invalid_snapshot", "AuthorizationError");
      if (names.has(row.name) || demand?.bindingId && row.bindingId &&
          (row.bindingId !== demand.bindingId || row.bindingRevision !== demand.bindingRevision) ||
          d.source === "hybrid" && row.error?.code === "binding_conflict")
        throw failure("version_conflict", "VersionConflictError");
      names.add(row.name);
    }
    return { data, base, start: result.start, etag: body ? undefined : etag };
  }

  async submit(d: Declaration, p: ProjectResult, explicit: boolean, signal: AbortSignal) {
    const m = d.manifest;
    if (!m || d.mode === "verify-only" || !(m.agents.length || m.resources.length)) return;
    const actions = p.permissions.actions;
    const canRequest = actions.includes("requestAgent") && m.agents.length > 0;
    const canRegister = m.resources.some(r =>
      actions.includes(r.kind === "skill" ? "registerSkill" : "registerHarness"));
    if (explicit && !canRequest && !canRegister) throw failure("permission_denied", "AuthorizationError");
    if (!explicit && !p.missing.length && !(canRequest && m.agents.some(a => {
      const row = p.agents.find(r => r.name === a.name);
      return !a.bindingId && (!row || !row.registration &&
        (row.reason === "unassigned" || row.error?.code === "unassigned"));
    }))) return;
    const body = m.register(p.missing);
    limit(Buffer.byteLength(body), 4 << 20);
    const { data: result } = await this.request("/v1/projects/" + p.id + "/registrations", body, signal);
    if (!registration(result) ||
        result.items.some(item => item.kind === "agent" && !m.agents.some(a => a.name === item.name)))
      throw failure("invalid_registration", "RegistrationError");
    return result;
  }

  private async request(path: string, body: string | undefined, signal: AbortSignal,
    observation?: Record<string, string>) {
    const opts = this.options;
    for (let attempt = 1; ; attempt++) {
      signal.throwIfAborted();
      const ctrl = new AbortController();
      const abort = () => ctrl.abort();
      signal.addEventListener("abort", abort, { once: true });
      const timer = setTimeout(abort, this.timeout);
      let delay: number;
      try {
        const aborted = new Promise<never>((_, reject) => {
          ctrl.signal.addEventListener("abort", () => reject(ctrl.signal.reason), { once: true });
        });
        const start = performance.now();
        const request = executeHttpRequest({
          url: this.endpoint + path, method: body ? "POST" : "GET", body, signal: ctrl.signal, conditional: !body,
          headers: { Authorization: "Bearer " + opts.apiKey, Accept: "application/json",
            ...(body && { "Content-Type": "application/json" }), ...observation },
          fetch: opts.fetch ?? globalThis.fetch, allowRetry: false,
          allowInsecureHttp: !!opts.allowInsecureHttp, retryPolicy: normalizeRetryPolicy(),
        }).then(async res => {
          const date = Date.parse(res.headers.get("date") ?? "");
          const etag = res.headers.get("etag") ?? undefined;
          if (observation && (!Number.isFinite(date) || !body && !etag))
            throw failure("invalid_snapshot");
          const base = start - (Number.isFinite(date) ? date : Date.now());
          if (!body && res.status === 304) return { data: undefined, start, base, etag };
          if (res.status !== 200 && !(path.endsWith("/registrations") && res.status === 201))
            throw failure("invalid_response");
          const text = await res.text();
          try { return { data: structuredClone(parseJSON(text)), start, base, etag }; }
          catch { throw new SyntaxError("Invalid control response"); }
        });
        return await Promise.race([request, aborted]);
      } catch (cause) {
        signal.throwIfAborted();
        const category = path.endsWith("/handshake") ? "HandshakeError" : "RegistrationError";
        const err = cause instanceof CorgiApiError ? cause : cause instanceof SyntaxError ?
          failure("invalid_response", category) : new CorgiApiError({ statusCode: 0,
            code: "transport_error", message: "Control request failed", retryable: true });
        if (observation || !err.retryable || attempt >= this.attempts) {
          if (err.category === "ExecutionError")
            throw new CorgiApiError({ ...err, message: err.message, category });
          throw err;
        }
        delay = Math.max((err.retryAfter ?? 0) * 1000,
          Math.min(this.maxBackoff, this.backoff * 2 ** (attempt - 1)));
      } finally {
        clearTimeout(timer);
        signal.removeEventListener("abort", abort);
      }
      await sleepWithSignal(delay, signal);
    }
  }
}

export function expiry(h: PlanResult) {
  const until = h.apiKey.expiresAt === null ? Infinity : Date.parse(h.apiKey.expiresAt);
  if (!(until > Date.now())) throw failure("key_expired", "AuthenticationError");
  return until;
}

export async function run(options: Options, write: boolean, signal?: AbortSignal): Promise<RegistrationResult> {
  const control = new Control({ ...options });
  const ds = control.declarations;
  if (write) check(ds.every(d => d.mode !== "verify-only"), "Cannot register in verify-only mode");
  const ctrl = new AbortController();
  const abort = () => ctrl.abort();
  if (signal?.aborted) abort();
  signal?.addEventListener("abort", abort, { once: true });
  try {
    const results = await Promise.all(ds.map(d => control.plan(d, ctrl.signal)));
    const first = results[0]!;
    const result: RegistrationResult = { ...first, projects: [], errors: [] };
    const seen = new Map<string, Declaration>();
    for (const [index, h] of results.entries()) {
      expiry(h);
      if (h.workspace.id !== first.workspace.id || h.apiKey.name !== first.apiKey.name)
        throw failure("identity_mismatch", "AuthorizationError");
      const p = h.projects[0];
      if (!p) {
        result.errors.push({ ...h.errors[0]!, index });
        continue;
      }
      const d = ds[index]!;
      const previous = seen.get(p.id);
      if (previous) {
        if (!compatible(previous, d)) throw failure("version_conflict", "VersionConflictError");
        continue;
      }
      seen.set(p.id, d);
      result.projects.push({ ...p, index });
    }
    if (write) await Promise.all(result.projects.map(async p => {
      const receipt = await control.submit(ds[p.index]!, p, true, ctrl.signal);
      if (receipt) p.registration = receipt;
    }));
    ctrl.signal.throwIfAborted();
    return result;
  } finally {
    abort();
    signal?.removeEventListener("abort", abort);
  }
}

export function compatible(a: Declaration, b: Declaration) {
  return a.profile === b.profile && a.requireOnline === b.requireOnline && a.source === b.source && a.mode === b.mode &&
    a.manifest?.manifestHash === b.manifest?.manifestHash &&
    a.manifest?.accessClient === b.manifest?.accessClient;
}
