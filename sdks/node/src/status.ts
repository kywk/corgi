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
  project?: ProjectResult;
  agents?: Status[];
  receipt?: Registration;
  item?: RegistrationItem;
  required?: boolean;
  requirementHash?: string;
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

export class Cache {
  state: State = "INITIALIZING";
  reason: string | null = "not_ready";
  error?: CorgiApiError;
  project?: ProjectResult;
  receipt?: Registration;
  etag?: string;
  private last = new Map<string, Status>();
  private evidence = new Map<string, { online: number; status: number }>();
  private disconnect = Infinity;
  private link: Connection = "Initializing";
  constructor(readonly declaration: Declaration) {}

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

  install(project: ProjectResult, base: number, etag?: string) {
    const evidence = new Map<string, { online: number; status: number }>();
    for (const row of project.agents) {
      const prev = this.project?.agents.find(a => a.name === row.name);
      const old = this.evidence.get(row.name);
      const observed = Date.parse(row.observedAt);
      const same = prev && Date.parse(prev.observedAt) === observed;
      evidence.set(row.name, {
        online: Math.min(base + Math.min(Date.parse(row.onlineValidUntil), observed + 30000),
          same && old ? old.online : Infinity),
        status: Math.min(base + Date.parse(row.statusValidUntil), performance.now() + 90000,
          prev?.statusValidUntil === row.statusValidUntil && old ? old.status : Infinity),
      });
    }
    this.evidence = evidence;
    this.project = project;
    this.etag = etag;
    this.state = project.available ? "AVAILABLE" : "UNAVAILABLE";
    this.reason = project.available ? null : project.errors?.[0]?.code ?? "project_unavailable";
    this.success();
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
    return next - now;
  }

  clear() {
    this.project = undefined;
    this.receipt = undefined;
    this.error = undefined;
    this.etag = undefined;
    this.evidence.clear();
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
      return { state, reason, revision, connection, error, ...structuredClone({ project, receipt }), agents,
        unavailable: required.filter(a => !a.available).map(a => a.name!),
        notReady: required.filter(a => !a.ready).map(a => a.name!) };
    }
    const demand = this.declaration.manifest?.agents.find(a => a.name === name);
    const row = project?.agents.find(r => r.name === name);
    const item = receipt?.items.find(r => r.kind === "agent" && r.name === name);
    const registration = row?.registration ?? item?.status;
    const problem = item && !row?.registration ? item.error : row?.error;
    const pending = registration && registration !== "enabled" ? registration : undefined;
    const now = performance.now();
    const evidence = this.evidence.get(name);
    const fresh = !!evidence && now < evidence.status;
    const online = fresh && now < evidence.online && registration !== "revoked" ? row?.online ?? "unknown" : "unknown";
    const allowed = online === "online" || row?.allowQueue && !this.declaration.requireOnline;
    const available = state === "AVAILABLE" && fresh && !!allowed && !!row?.enabled && row.available &&
      !!row.bindingId && Number.isSafeInteger(row.bindingRevision) && !pending && !problem &&
      !!project?.permissions.actions.includes("invoke");
    return {
      ...structuredClone({ ...row, item, error: problem }),
      name, revision, connection, required: demand?.required, requirementHash: demand?.requirementHash,
      registration, available, ready: available && online === "online" && row.ready, online,
      state: state === "AVAILABLE" && !available ? "UNAVAILABLE" : state,
      reason: reason ?? (row?.reason?.endsWith("_revoked") ? row.reason : undefined) ?? pending ?? problem?.code ?? (!fresh && row ? "snapshot_expired" :
        row?.available && !allowed ? "online_required" : row?.reason ??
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
      this.last.set(key, current);
      const emit = (type: EventType) => events.push({ type, projectId, name: key || undefined,
        previous, current, reason: current.reason, revision: current.revision, observedAt: Date.now() });
      if (!key) {
        if (previous?.connection !== current.connection) emit("connectionChanged");
        if (previous?.state !== current.state || previous.reason !== current.reason) emit("projectStatusChanged");
        continue;
      }
      const changed = (fields: (keyof Status)[]) => fields.some(k => previous?.[k] !== current[k]);
      const registration = changed(["registration", "pendingApproval", "desiredRevision"]);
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
