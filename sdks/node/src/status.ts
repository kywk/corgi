import { CorgiApiError } from "./errors.js";
import type { AgentStatus, Declaration, ProjectResult, Registration, RegistrationItem } from "./registration.js";

export type Connection = "Initializing" | "Connected" | "Degraded" | "Disconnected" | "Unauthorized" | "Closed";
export type State = "INITIALIZING" | "HANDSHAKING" | "AVAILABLE" | "UNAVAILABLE" | "UNAUTHORIZED" | "CLOSED";
export interface Status extends Partial<Omit<AgentStatus, "reason" | "error">> {
  state: State;
  connection: Connection;
  reason: string | null;
  revision: number;
  error?: CorgiApiError | AgentStatus["error"];
  projects?: Status[];
  project?: ProjectResult;
  agents?: Status[];
  receipt?: Registration;
  item?: RegistrationItem;
  required?: boolean;
  requirementHash?: string;
  manifestHash?: string;
  desiredRequirementHash?: string;
  unavailable?: string[];
  notReady?: string[];
}
export type AgentInfo = Readonly<Status>;
export type Capabilities = readonly string[];
export type EventType = "connectionChanged" | "projectStatusChanged" | "agentStatusChanged" |
  "registrationChanged" | "bindingChanged" | "online" | "offline" | "available" | "unavailable" | "statusChanged";
export interface StatusEvent {
  type: EventType;
  projectId: string;
  name?: string;
  previous?: Status;
  current: Status;
  reason: string | null;
  revision: number;
  observedAt: number;
}
export type Listener = (event: StatusEvent) => void;

export class ProjectUnavailableError extends CorgiApiError {
  readonly name = "ProjectUnavailableError";
  constructor(readonly status: Status) {
    const code = status.reason ?? status.state;
    super({ statusCode: 0, code, message: code, retryable: false });
  }
}
export class AgentUnavailableError extends CorgiApiError {
  readonly name = "AgentUnavailableError";
  constructor(readonly status: Status) {
    const code = status.reason ?? status.state;
    const problem = status.error;
    super({ statusCode: 0, code, message: problem?.message ?? code, retryable: problem?.retryable ?? false,
      reasons: problem?.reasons, traceId: problem?.traceId, actionRequired: problem?.actionRequired,
      retryAfterSeconds: problem?.retryAfter,
      category: status.online === "offline" ? "AgentOfflineError" : "AgentUnavailableError" });
  }
}

interface Prior { status: Status; online: number; expires: number }

const invalidatesPin = /_(revoked|disabled|denied|suspended|mismatch)$/;

function pinKey(name: string, id: string, revision: number) {
  return JSON.stringify([name, id, revision]);
}

export class Cache {
  state: State = "INITIALIZING";
  reason: string | null = "not_ready";
  error?: CorgiApiError;
  projects?: Status[];
  project?: ProjectResult;
  receipt?: Registration;
  etag?: string;
  private last = new Map<string, Status>();
  private evidence = new Map<string, { online: number; status: number }>();
  private disconnect = Infinity;
  private link: Connection = "Initializing";
  private readonly retained = new Map<string, Cache>();
  private rotation = 0;
  private readonly history = new Map<string, Prior>();
  switching = false;

  constructor(public declaration: Declaration) {}

  replace(next: Declaration, keep: boolean) {
    // Keep the old snapshot and its deadlines separate from the new declaration.
    const old = new Cache(this.declaration);
    old.project = this.project;
    old.evidence = this.evidence;
    old.state = this.state;
    old.reason = this.reason;
    const previous = new Map(this.retained);
    this.retained.clear();
    if (keep) for (const { name } of next.manifest!.agents) {
      const view = previous.get(name) ?? old;
      if (view !== old || view.status(name).available) this.retained.set(name, view);
    }
    this.rotation = 0;
    this.declaration = next;
  }

  nextPoll() {
    if (!this.retained.size || this.rotation++ % 2 === 0) return this;
    const views = [...new Set(this.retained.values())];
    return views[(this.rotation / 2 - 1) % views.length]!;
  }

  installRetained(view: Cache, project: ProjectResult, base: number, start: number) {
    const previous = view.project!;
    view.install(project, base, start);
    // Project revision and rate limits apply across manifests, agent rows do not.
    this.project = { ...project, agents: this.project!.agents };
    this.state = view.state;
    this.reason = view.reason;
    this.success();
    if (!project.available) {
      this.retained.clear();
      this.history.clear();
      return;
    }
    for (const [name, held] of this.retained) {
      if (held !== view) continue;
      const pin = previous.agents.find(a => a.name === name)!;
      const key = pinKey(name, pin.bindingId!, pin.bindingRevision!);
      const current = view.status(name);
      if (current.bindingId !== pin.bindingId || current.activeRevision !== pin.bindingRevision ||
          invalidatesPin.test(current.reason ?? "")) {
        this.retained.delete(name);
        this.history.delete(key);
      } else if (this.history.delete(key)) {
        this.remember(current);
      }
    }
  }

  remember(status: Status) {
    const { name, bindingId, bindingRevision } = status;
    if (!name || !bindingId || !bindingRevision || !status.available) return;
    const evidence = (this.retained.get(name) ?? this).evidence.get(name);
    if (!evidence) return;
    const prior = { status, online: evidence.online, expires: evidence.status };
    this.history.set(pinKey(name, bindingId, bindingRevision), prior);
  }

  // A continuation can use the previous version only under its own unexpired evidence.
  continuation(name: string, original: { bindingId: string; bindingRevision: number; manifestHash?: string }) {
    const current = this.status(name);
    if (current.bindingId === original.bindingId && current.bindingRevision === original.bindingRevision)
      return { ...current, manifestHash: original.manifestHash };
    const prior = this.history.get(pinKey(name, original.bindingId, original.bindingRevision));
    const now = performance.now();
    if (!prior || now >= prior.expires || !this.project?.available ||
        now >= prior.online && (!prior.status.allowQueue || this.declaration.requireOnline))
      throw new AgentUnavailableError({ ...current, available: false, ready: false, reason: "status_expired" });
    return { ...prior.status, manifestHash: original.manifestHash };
  }

  deny(name: string, id: string, revision: number, code: string) {
    this.history.delete(pinKey(name, id, revision));
    const old = this.retained.get(name)?.status(name);
    const retained = old?.bindingId === id && old.bindingRevision === revision;
    if (retained) this.retained.delete(name);
    const row = this.project?.agents.find(a => a.name === name);
    if (row?.bindingId !== id || row.bindingRevision !== revision) return retained;
    row.available = row.ready = false;
    row.reason = code;
    if (code.endsWith("_revoked")) {
      row.online = "unknown";
      row.registration = "revoked";
      row.enabled = false;
    }
    return true;
  }

  get period() { return { standard: 10000, realtime: 5000, background: 30000 }[this.declaration.profile]; }
  get minimum() { return (this.project?.serverMinInterval ?? 0) * 1000; }
  get connection(): Connection {
    if (this.state === "CLOSED") return "Closed";
    if (this.state === "UNAUTHORIZED") return "Unauthorized";
    return performance.now() >= this.disconnect ? "Disconnected" : this.link;
  }

  success() {
    this.link = "Connected";
    this.disconnect = performance.now() + Math.max(30000, Math.max(this.period * 11 / 10, this.minimum) + 6000);
    this.error = undefined;
  }

  get recovering() { return this.link === "Degraded"; }

  failed(error: CorgiApiError) {
    this.error = error;
    this.link = "Degraded";
    if (!this.project && !Number.isFinite(this.disconnect))
      this.disconnect = performance.now() + Math.max(30000, this.period * 11 / 10 + 6000);
  }

  install(project: ProjectResult, base: number, start: number, etag?: string) {
    for (const [key, prior] of this.history)
      if (performance.now() >= prior.expires || !project.available || !project.permissions.actions.includes("resume")) this.history.delete(key);
    const evidence = new Map<string, { online: number; status: number }>();
    for (const row of project.agents) {
      const prev = this.project?.agents.find(a => a.name === row.name);
      const old = this.evidence.get(row.name);
      const observed = Date.parse(row.observedAt);
      const same = prev && prev.bindingId === row.bindingId && prev.bindingRevision === row.bindingRevision &&
        Date.parse(prev.observedAt) === observed;
      evidence.set(row.name, {
        online: Math.min(start + 30000, base + Math.min(Date.parse(row.onlineValidUntil), observed + 30000),
          same && old ? old.online : Infinity),
        status: Math.min(base + Date.parse(row.statusValidUntil), start + 90000,
          prev?.statusValidUntil === row.statusValidUntil && old ? old.status : Infinity),
      });
    }
    this.evidence = evidence;
    this.project = project;
    this.etag = etag;
    this.state = project.available ? "AVAILABLE" : "UNAVAILABLE";
    this.reason = project.available ? null : project.errors?.[0]?.code ?? "project_unavailable";
    this.success();
    for (const [name, old] of this.retained) {
      const row = project.agents.find(a => a.name === name);
      const denied = row?.error?.code ?? row?.reason ?? "";
      const pin = old.status(name);
      const samePin = row?.bindingId === pin.bindingId && row?.bindingRevision === pin.bindingRevision;
      if (!project.available || !project.permissions.actions.includes("invoke") ||
          samePin && !row?.available || invalidatesPin.test(denied) ||
          ["disabled", "retired", "revoked"].includes(row?.registration ?? "")) {
        this.retained.delete(name);
        this.history.delete(pinKey(name, pin.bindingId!, pin.bindingRevision!));
      } else if (row?.enabled && !row.pendingApproval && (!row.registration || row.registration === "enabled")) {
        this.retained.delete(name);
      }
    }
    for (const row of project.agents) {
      if (!row.bindingId || !row.bindingRevision) continue;
      const key = pinKey(row.name, row.bindingId, row.bindingRevision);
      if (this.history.has(key)) {
        this.history.delete(key);
        const status = this.status(row.name);
        if (status.bindingId === row.bindingId && status.bindingRevision === row.bindingRevision)
          this.remember(status);
      }
    }
  }

  get valid() {
    const now = performance.now();
    return [...this.evidence.values()].every(e => now < Math.min(e.online, e.status));
  }

  nextExpiry() {
    const now = performance.now();
    let next = this.disconnect > now ? this.disconnect : Infinity;
    for (const e of this.evidence.values()) {
      if (e.online > now) next = Math.min(next, e.online);
      if (e.status > now) next = Math.min(next, e.status);
    }
    for (const [name, view] of this.retained) {
      const e = view.evidence.get(name)!;
      if (e.online > now) next = Math.min(next, e.online);
      if (e.status > now) next = Math.min(next, e.status);
    }
    return next - now;
  }

  clear() {
    this.project = undefined;
    this.receipt = undefined;
    this.error = undefined;
    this.etag = undefined;
    this.evidence.clear();
    this.retained.clear();
    this.history.clear();
    this.switching = false;
    this.disconnect = Infinity;
    this.link = "Initializing";
  }

  status(name?: string): Status {
    const { state, reason, project, receipt, error, connection } = this;
    const revision = project?.revision ?? -1;
    if (!name) {
      const names = new Set([
        ...(this.declaration.manifest?.agents.map(a => a.name) ?? []),
        ...(project?.agents.map(a => a.name) ?? []),
      ]);
      const agents = [...names].map(n => this.status(n));
      const required = agents.filter(a => a.required);
      const copy = error && new CorgiApiError({ ...error, message: error.message, reasons: [...error.reasons] });
      return { state, reason, revision, connection, error: copy, ...structuredClone({ project, receipt }), agents,
        unavailable: required.filter(a => !a.available).map(a => a.name!),
        notReady: required.filter(a => !a.ready).map(a => a.name!) };
    }
    const demand = this.declaration.manifest?.agents.find(a => a.name === name);
    const row = project?.agents.find(r => r.name === name);
    const item = receipt?.items.find(r => r.kind === "agent" && r.name === name);
    const registration = row?.registration ?? (row?.enabled ? "enabled" : item?.status);
    const problem = item && !row?.registration && row?.error?.code === "unassigned" ? item.error :
      row?.error ?? (!row?.registration && !row?.enabled ? item?.error : undefined);
    const pending = registration && registration !== "enabled" ? registration : undefined;
    const now = performance.now();
    const desiredRevision = row?.desiredRevision ?? demand?.bindingRevision ?? row?.bindingRevision;
    const pendingApproval = row?.pendingApproval ??
      (!!pending && !["rejected", "revoked", "retired", "disabled"].includes(pending));
    const old = this.retained.get(name);
    if (old && !this.switching) {
      const active = old.status(name);
      return { ...active, revision, connection, required: demand?.required, registration,
        item: structuredClone(item), desiredRequirementHash: demand?.requirementHash,
        desiredRevision, pendingApproval };
    }
    const evidence = this.evidence.get(name);
    const fresh = !!evidence && now < evidence.status;
    const revoked = registration === "revoked" || problem?.code.endsWith("_revoked");
    const online = fresh && now < evidence.online && !revoked ? row?.online ?? "unknown" : "unknown";
    const allowed = online === "online" || row?.allowQueue && !this.declaration.requireOnline;
    const authorized = !!project?.permissions.actions.includes("invoke");
    const available = !this.switching && !pendingApproval && state === "AVAILABLE" &&
      fresh && !!allowed && !!row?.enabled && row.available &&
      !!row.bindingId && Number.isSafeInteger(row.bindingRevision) && !pending && !problem &&
      authorized;
    return {
      ...structuredClone({ ...row, item, error: problem }),
      name, revision, connection, required: demand?.required, requirementHash: demand?.requirementHash,
      activeRevision: row?.enabled && !pending && !pendingApproval ? row.bindingRevision : undefined,
      desiredRevision, pendingApproval, desiredRequirementHash: demand?.requirementHash,
      manifestHash: demand && this.declaration.manifest?.manifestHash,
      registration, available, ready: available && online === "online" && row.ready, online,
      state: state === "AVAILABLE" && !available ? "UNAVAILABLE" : state,
      reason: this.switching ? "reloading" :
        (project?.parentProjectId && !row?.available ? row?.reason ?? problem?.code : undefined) ?? reason ??
        (row?.reason?.endsWith("_revoked") ? row.reason : undefined) ??
        pending ?? problem?.code ?? (row?.enabled && !authorized ? "permission_denied" : !fresh && row ? "status_expired" :
        row?.available && !allowed ? "runtime_unavailable" : row?.reason ??
        (available ? null : row?.bindingId ? "execution_unavailable" : "unassigned")),
    };
  }

  changes(projectId: string) {
    const events: StatusEvent[] = [];
    const project = this.status();
    const names = new Set(["", ...this.last.keys(), ...project.agents!.map(a => a.name!)]);
    for (const key of names) {
      const current = key ? this.status(key) : project;
      const previous = this.last.get(key);
      if (key && !project.agents!.some(a => a.name === key)) this.last.delete(key);
      else this.last.set(key, current);
      const emit = (type: EventType) => events.push({ type, projectId, name: key || undefined,
        previous, current, reason: current.reason, revision: current.revision, observedAt: Date.now() });
      if (!key) {
        if (previous?.connection !== current.connection) emit("connectionChanged");
        if (previous?.state !== current.state || previous.reason !== current.reason) emit("projectStatusChanged");
        continue;
      }
      const changed = (fields: (keyof Status)[]) => fields.some(k => previous?.[k] !== current[k]);
      const registration = changed(["registration", "pendingApproval", "desiredRevision", "desiredRequirementHash"]);
      const binding = changed(["bindingId", "bindingRevision", "activeRevision"]);
      if (registration) emit("registrationChanged");
      if (binding) emit("bindingChanged");
      if (previous?.online !== current.online && current.online !== "unknown") emit(current.online!);
      if (!!previous?.available !== current.available) emit(current.available ? "available" : "unavailable");
      if (registration || binding || changed(["state", "enabled", "online", "available", "ready", "reason", "allowQueue"]) ||
          JSON.stringify(previous?.capabilities) !== JSON.stringify(current.capabilities)) {
        emit("agentStatusChanged");
        emit("statusChanged");
      }
    }
    return events;
  }
}
