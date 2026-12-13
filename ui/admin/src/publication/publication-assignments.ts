import type { WorkspaceAgentAssignment } from '../api';
import { availableAssignments, modelLabel as managedLabel } from '../agent-builder/agent-builder';
import type { Scope } from '../agent-builder/agent-builder';
import type { ProviderModelRef, PublicationAgent } from '../workbench/workbench-api';

type Assignment = WorkspaceAgentAssignment & {
  agent: { kind?: string };
  remote_revision?: number;
  grant_enabled?: boolean;
};

export function publicationAssignments(scope: Scope, assignments: Assignment[], models: ProviderModelRef[]) {
  const managed = availableAssignments(scope, assignments.filter(item => item.agent.kind !== 'remote'), models);
  const remote = assignments.filter(item => item.agent.kind === 'remote' && item.agent.enabled &&
    item.workspace_id === scope.workspace_id && item.project_id === scope.project_id &&
    item.agent_id === item.agent.id && item.grant_enabled === true &&
    (item.remote_revision ?? 0) > 0 && (item.revision ?? 0) > 0);
  return [...managed, ...remote];
}

export function pinAssignment(item: Assignment): PublicationAgent {
  return item.agent.kind === 'remote'
    ? { remote_revision: item.remote_revision!, assignment_revision: item.revision! }
    : { company_revision: item.agent.revision!, assignment_revision: item.revision! };
}

export function matchesPin(pin: PublicationAgent, item: Assignment) {
  const next = pinAssignment(item);
  return pin.assignment_revision === next.assignment_revision && pin.remote_revision === next.remote_revision &&
    pin.company_revision === next.company_revision;
}

export function modelLabel(item: Assignment) {
  return item.agent.kind === 'remote'
    ? `${item.agent_id} · 遠端 A2A v${item.remote_revision}／分配 v${item.revision}`
    : managedLabel(item);
}
