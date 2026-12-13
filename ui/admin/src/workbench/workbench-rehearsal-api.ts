import { json } from '../api';
import type { AdminRequest } from '../api';
import type { AgentResourceManifestMetadata } from '../agent-resources/agent-resource-metadata';
import type { PublicationTarget } from './workbench-api';

export type RehearsalFault = 'normal' | 'first_connect_timeout' | 'all_connect_timeout' | 'response_timeout';
export type RehearsalStatus = 'succeeded' | 'failed' | 'blocked' | 'unknown';
type RehearsalStrategy = 'ordered' | 'round_robin';

export interface RehearsalTarget extends PublicationTarget {
  strategy: RehearsalStrategy;
  agent_ids: string[];
}

export interface RehearsalSummary {
  run_id: string;
  execution_kind: 'rehearsal';
  workspace_id: string;
  project_id: string;
  target: PublicationTarget;
  publication_revision: number;
  strategy: RehearsalStrategy;
  fault: RehearsalFault;
  status: RehearsalStatus;
  reason_code?: string;
  requested_by: string;
  created_at: string;
}

export interface RehearsalCandidate {
  agent_id: string;
  outcome: 'succeeded' | 'not_sent' | 'unknown' | 'skipped' | 'not_reached' | 'blocked';
  reason_code?: string;
  injected_fault?: 'connect_timeout' | 'response_timeout';
  snapshot?: {
    model_alias: string;
    provider_id: string;
    provider_model_id: string;
    model_version: number;
    company_revision: number;
    assignment_revision: number;
    policy_version: number;
    resource_policy_sha256?: string;
    agent_resources?: AgentResourceManifestMetadata;
  };
  cost_state: 'not_incurred' | 'released' | 'unknown';
  price_version?: number;
  pending_cost_ceiling: { currency: string; amount_minor: string; amount_micros: string } | null;
}

export interface RehearsalRun extends RehearsalSummary {
  candidates: RehearsalCandidate[];
}

export function rehearsalAPI(request: AdminRequest, workspace: string, project: string) {
  const path = `/workspaces/${encodeURIComponent(workspace)}/projects/${encodeURIComponent(project)}/rehearsals`;
  return {
    targets: (signal: AbortSignal) => request<{ publication_revision: number; can_run: boolean; targets: RehearsalTarget[] }>(
      `${path}/targets`, { signal }),
    runs: (before: string, signal: AbortSignal) => {
      const query = new URLSearchParams({ limit: '20' });
      if (before) query.set('before_run_id', before);
      return request<{ runs: RehearsalSummary[]; next_before_run_id?: string }>(`${path}/runs?${query}`, { signal });
    },
    run: (id: string, signal: AbortSignal) => request<RehearsalRun>(`${path}/runs/${encodeURIComponent(id)}`, { signal }),
    start: (target: PublicationTarget, publication_revision: number, fault: RehearsalFault, idempotency_key: string) =>
      request<RehearsalRun>(`${path}/runs`, json('POST', { target, publication_revision, fault, idempotency_key })),
  };
}
