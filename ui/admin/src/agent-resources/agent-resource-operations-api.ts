import { json } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import type { ResourceProblem, ResourceVersion } from './agent-resources-api';
import type { ReleaseTarget } from '../enterprise/model';

export const upgradeTargetLimit = 50;

interface ResourceReference {
  resource_id: string;
  revision: number;
}

export interface ResourceUsageRow {
  ref: ResourceReference;
  target: ReleaseTarget;
  target_revision: number;
  fields: string[];
}

interface UsagePage {
  usage: ResourceUsageRow[];
  total: number;
  next_cursor?: string;
}

interface UpgradeTarget {
  target: ReleaseTarget;
  expected_revision: number;
}

export interface ResourceUpgradeResult extends UpgradeTarget {
  status: 'ready' | 'blocked' | 'draft_created';
  changes: { field: string; before: ResourceReference; after: ResourceReference }[];
  blockers: ResourceProblem[];
  draft_id?: string;
  draft_version?: number;
}

interface UpgradeReceipt {
  results: ResourceUpgradeResult[];
}

export interface ResourceUpgradePreview extends UpgradeReceipt {
  preview_id: string;
  expires_at: string;
}

export const releaseTargetKey = ({ project_id, workspace_id, agent_id }: ReleaseTarget) =>
  JSON.stringify([project_id, workspace_id, agent_id]);

export function agentResourceOperationsAPI(request: AdminRequest, id: string, scope?: Required<AdminScope>) {
  const prefix = scope ? `/workspaces/${encodeURIComponent(scope.workspace_id)}/projects/${encodeURIComponent(scope.project_id)}` : '';
  const path = `${prefix}/agent-resources/${encodeURIComponent(id)}`;

  function usage(revision: number | undefined, cursor: string | undefined, signal?: AbortSignal, limit = 12) {
    const query = new URLSearchParams({ limit: String(limit) });
    if (revision !== undefined) query.set('revision', String(revision));
    if (cursor) query.set('cursor', cursor);
    return request<UsagePage>(`${path}/usage?${query}`, { signal });
  }

  return {
    usage,
    preview: (from_revision: number, to_revision: number, targets: UpgradeTarget[]) =>
      request<ResourceUpgradePreview>(`${path}/upgrades/preview`, json('POST', { from_revision, to_revision, targets })),
    apply: (preview_id: string, idempotency_key: string) =>
      request<UpgradeReceipt>(`${path}/upgrades/apply`, json('POST', { preview_id, idempotency_key })),
    revoke: (revision: number, change_reason_code: string, idempotency_key: string) =>
      request<ResourceVersion>(`${path}/versions/${revision}/revoke`, json('POST', { change_reason_code, idempotency_key })),
  };
}

export type ResourceOperationsAPI = ReturnType<typeof agentResourceOperationsAPI>;
