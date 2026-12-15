import { CorgiApiError } from "./errors.js";
export type State =
  | "INITIALIZING"
  | "HANDSHAKING"
  | "AVAILABLE"
  | "UNAVAILABLE"
  | "SUSPENDED"
  | "UNAUTHORIZED"
  | "ARCHIVED"
  | "CLOSED";

export interface Status {
  state: State;
  reason: string | null;
  revision: number;
  enabled?: boolean;
}
export interface StatusChange {
  projectId: string;
  alias?: string;
  previous: State;
  current: State;
  reason: string | null;
  revision: number;
  observedAt: number;
}
export type EventName = "project.statusChanged" | "agent.statusChanged";
export type Listener = (event: StatusChange) => void;

export class ProjectUnavailableError extends CorgiApiError {
  readonly name = "ProjectUnavailableError";
  constructor(readonly status: Status) {
    super({
      statusCode: 0,
      code: status.reason ?? status.state,
      message: status.reason ?? status.state,
      retryable: false,
    });
  }
}
export class AgentUnavailableError extends CorgiApiError {
  readonly name = "AgentUnavailableError";
  constructor(readonly status: Status) {
    super({
      statusCode: 0,
      code: status.reason ?? status.state,
      message: status.reason ?? status.state,
      retryable: false,
    });
  }
}

interface Availability {
  enabled: boolean;
  available: boolean;
  reason: string | null;
}
interface Target extends Availability {
  alias: string;
  kind: "agent" | "group";
}
export interface Snapshot {
  projectId: string;
  revision: number;
  project: Availability;
  targets: Target[];
}

export class Cache {
  state: State = "INITIALIZING";
  reason: string | null = "not_ready";
  revision = -1;
  invoke = false;
  known = new Set<string>();
  private enabled?: boolean;
  private until = Infinity;
  private targets = new Map<string, Target & { until: number }>();
  private last = new Map<string, Status>();

  constructor(private ttl: number) {}

  clear() {
    this.until = Infinity;
    this.enabled = undefined;
    this.targets.clear();
  }

  apply(data: Snapshot, discover: boolean, alias?: string) {
    if (
      !Number.isSafeInteger(data.revision) ||
      data.revision < this.revision ||
      !Array.isArray(data.targets) ||
      typeof data.project?.enabled !== "boolean" ||
      typeof data.project.available !== "boolean" ||
      data.targets.some(
        (t) =>
          !t.alias ||
          typeof t.alias !== "string" ||
          typeof t.enabled !== "boolean" ||
          typeof t.available !== "boolean" ||
          !["agent", "group"].includes(t.kind),
      )
    ) {
      throw Error("Invalid or stale snapshot");
    }
    const until = performance.now() + this.ttl;
    this.revision = data.revision;
    if (!alias) {
      const p = data.project;
      this.enabled = p.enabled;
      this.reason = p.reason;
      this.state =
        p.reason === "project_archived"
          ? "ARCHIVED"
          : !p.enabled || p.reason === "project_suspended"
            ? "SUSPENDED"
            : p.available === true
              ? "AVAILABLE"
              : "UNAVAILABLE";
      this.until = until;
      if (!discover) return;
      this.targets.clear();
    } else {
      this.targets.delete(alias);
    }
    for (const row of data.targets) {
      if (alias && row.alias !== alias) continue;
      this.known.add(row.alias);
      this.targets.set(row.alias, { ...row, until });
    }
  }

  deny(alias: string, reason: string) {
    const row = this.targets.get(alias);
    if (row)
      this.targets.set(alias, {
        ...row,
        available: false,
        reason,
        enabled: reason === "target_disabled" ? false : row.enabled,
        until: Infinity,
      });
  }

  status(alias?: string): Status {
    const now = performance.now();
    let { state, reason, revision } = this;
    const row = alias ? this.targets.get(alias) : undefined;
    if ((state === "AVAILABLE" || state === "SUSPENDED") && now >= this.until) {
      state = "UNAVAILABLE";
      reason = "snapshot_expired";
    }
    if (alias && state === "AVAILABLE") {
      if (!this.invoke) {
        state = "UNAVAILABLE";
        reason = "action_denied";
      } else if (!row || now >= row.until || !row.enabled || !row.available) {
        state = "UNAVAILABLE";
        reason = !row ? "target_inaccessible" : now >= row.until ? "snapshot_expired" : row.reason;
      } else reason = null;
    }
    return { state, reason, revision, enabled: alias ? row?.enabled : this.enabled };
  }

  changes(projectId: string) {
    const events: StatusChange[] = [];
    for (const key of ["", ...Array.from(this.known).sort()]) {
      const status = this.status(key || undefined);
      const prev = this.last.get(key);
      this.last.set(key, status);
      if (prev?.state === status.state && prev.reason === status.reason) continue;
      events.push({
        projectId,
        alias: key || undefined,
        previous: prev?.state ?? "HANDSHAKING",
        current: status.state,
        reason: status.reason,
        revision: this.revision,
        observedAt: Date.now(),
      });
    }
    return events;
  }

  expiresIn() {
    const now = performance.now();
    let next = this.until > now ? this.until : Infinity;
    for (const target of this.targets.values())
      if (target.until > now) next = Math.min(next, target.until);
    return next - now;
  }
}
