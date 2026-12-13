import { json } from '../api';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { anyWorkbenchAction, workbenchAction } from '../workbench/workbench-auth';

export const reviewStatuses = { due: '到期', overdue: '逾期', done: '已完成' } as const;
export type ReviewStatus = keyof typeof reviewStatuses;
export type ReviewOutcome = 'keep' | 'revoke';

export interface KeyReview {
  id: string;
  workspace_id?: string;
  project_id: string;
  lineage_id: string;
  due_at: string;
  status: ReviewStatus;
  attested_by: string | null;
  attested_at: string | null;
  outcome: ReviewOutcome | null;
  note: string | null;
}

export async function readKeyReviews(request: AdminRequest, scope: AdminScope, status: ReviewStatus, signal: AbortSignal) {
  const query = new URLSearchParams({ status });
  if (scope.workspace_id) query.set('workspace_id', scope.workspace_id);
  if (scope.workspace_id && scope.project_id) query.set('project_id', scope.project_id);
  return (await request<{ reviews: KeyReview[] }>(`/key-reviews?${query}`, { signal })).reviews;
}

export function attestKeyReview(request: AdminRequest, review: KeyReview & { workspace_id: string }, outcome: ReviewOutcome, note: string) {
  const path = `/workspaces/${encodeURIComponent(review.workspace_id)}/projects/${encodeURIComponent(review.project_id)}/key-reviews/${encodeURIComponent(review.id)}/attest`;
  return request<KeyReview>(path, json('POST', { outcome, note }));
}

function canReadScopeReviews(session: AdminSession, scope: AdminScope) {
  return workbenchAction(session, 'key.review', scope) || workbenchAction(session, 'audit.read', scope);
}

export function canOpenKeyReviews(session: AdminSession, scope: AdminScope = {}) {
  return scope.workspace_id
    ? canReadScopeReviews(session, scope)
    : anyWorkbenchAction(session, 'key.review', 'audit.read');
}

export function keyReviewScopes(session: AdminSession, scope: AdminScope = {}): AdminScope[] {
  if (scope.workspace_id) {
    return canReadScopeReviews(session, scope) ? [scope] : [];
  }
  const workspaces = session.workspaces
    .filter(workspace => canReadScopeReviews(session, { workspace_id: workspace.id }))
    .map(workspace => ({ workspace_id: workspace.id }));
  return workspaces;
}

export function canAttestKeyReview(session: AdminSession, scope: AdminScope) {
  return Boolean(scope.workspace_id && workbenchAction(session, 'key.review', scope));
}
