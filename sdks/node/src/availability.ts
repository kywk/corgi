import { CorgiApiError } from "./errors.js";
import type { AgentStatus, Declaration, ProjectResult, Registration, RegistrationItem } from "./registration.js";

export type State = "INITIALIZING" | "HANDSHAKING" | "AVAILABLE" | "UNAVAILABLE" |
  "SUSPENDED" | "UNAUTHORIZED" | "ARCHIVED" | "CLOSED";

export interface Status extends Partial<Omit<AgentStatus, "reason" | "error">> {
  state: State;
  reason: string | null;
  revision: number;
  error?: CorgiApiError | AgentStatus["error"];
  project?: ProjectResult;
  agents?: Status[];
  receipt?: Registration;
  item?: RegistrationItem;
  required?: boolean;
  requirementHash?: string;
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
      category: "AgentUnavailableError",
      code: status.reason ?? status.state,
      message: status.reason ?? status.state,
      retryable: false,
    });
  }
}

export class Cache {
  state: State = "INITIALIZING";
  reason: string | null = "not_ready";
  error?: CorgiApiError;
  project?: ProjectResult;
  receipt?: Registration;
  private last = new Map<string, Pick<Status, "state" | "reason">>();
  constructor(readonly declaration: Declaration) {}

  clear() {
    this.project = undefined;
    this.receipt = undefined;
    this.error = undefined;
  }

  status(name?: string): Status {
    const { state, reason, project, receipt, error } = this;
    const revision = project?.revision ?? -1;
    if (!name) {
      const names = new Set([
        ...(this.declaration.manifest?.agents.map(a => a.name) ?? []),
        ...(project?.agents.map(a => a.name) ?? []),
      ]);
      return { state, reason, revision, error, ...structuredClone({ project, receipt }),
        agents: [...names].map(n => this.status(n)) };
    }
    const demand = this.declaration.manifest?.agents.find(a => a.name === name);
    const row = project?.agents.find(r => r.name === name);
    const item = receipt?.items.find(r => r.kind === "agent" && r.name === name);
    const registration = item?.status ?? row?.registration;
    const problem = item ? item.error : row?.error;
    const pending = registration && registration !== "enabled" ? registration : undefined;
    // Only the handshake supplies an executable pair. A receipt reports progress.
    const available = state === "AVAILABLE" && !!row?.enabled && row.available &&
      !!row.bindingId && Number.isSafeInteger(row.bindingRevision) && !pending && !problem &&
      !!project?.permissions.actions.includes("invoke");
    return {
      ...structuredClone({ ...row, item, error: problem }),
      name, revision, required: demand?.required, requirementHash: demand?.requirementHash,
      registration, available, ready: available && row.ready, online: row?.online ?? "unknown",
      state: state === "AVAILABLE" && !available ? "UNAVAILABLE" : state,
      reason: reason ?? item?.error?.code ?? pending ?? row?.reason ?? problem?.code ??
        (available ? null : row?.bindingId ? "execution_unavailable" : "unassigned"),
    };
  }

  changes(projectId: string) {
    const events: StatusChange[] = [];
    const names = new Set([...this.last.keys(), "",
      ...(this.declaration.manifest?.agents.map(a => a.name) ?? []),
      ...(this.project?.agents.map(a => a.name) ?? [])]);
    for (const key of [...names].sort()) {
      const status = this.status(key || undefined);
      const prev = this.last.get(key);
      this.last.set(key, { state: status.state, reason: status.reason });
      if (prev?.state === status.state && prev.reason === status.reason) continue;
      events.push({
        projectId, alias: key || undefined, previous: prev?.state ?? "HANDSHAKING",
        current: status.state, reason: status.reason, revision: status.revision, observedAt: Date.now(),
      });
    }
    return events;
  }
}
