import { json } from './api';
import type { AdminRequest, AdminScope, AdminSession } from './api';
import { auditRoles, canList, platformRoles } from './enterprise/model';
import { anyWorkbenchAction, workbenchAction, workbenchScopesForLegacy } from './workbench-auth';
import type { WorkbenchScope } from './workbench-auth';

export const reviewStatuses = { due: '到期', overdue: '逾期', done: '已完成' } as const;
export type ReviewStatus = keyof typeof reviewStatuses;
export type ReviewOutcome = 'keep' | 'revoke';

export interface KeyReview {
  id: string;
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
  if (scope.project_id) query.set('project_id', scope.project_id);
  if (scope.workspace_id) query.set('workspace_id', scope.workspace_id);
  return (await request<{ reviews: KeyReview[] }>(`/key-reviews?${query}`, { signal })).reviews;
}

export function attestKeyReview(request: AdminRequest, review: KeyReview, outcome: ReviewOutcome, note: string) {
  const path = `/projects/${encodeURIComponent(review.project_id)}/key-reviews/${encodeURIComponent(review.id)}/attest`;
  return request<KeyReview>(path, json('POST', { outcome, note }));
}

function canReadWorkbenchReviews(session: AdminSession, scope: WorkbenchScope) {
  return workbenchAction(session, 'key.review', scope) || workbenchAction(session, 'audit.read', scope);
}

export function canOpenKeyReviews(session: AdminSession, legacy: AdminScope) {
  return canList(session.grants ?? [], auditRoles, legacy) || (legacy.project_id
    ? canReadWorkbenchReviews(session, {}) || workbenchScopesForLegacy(session, legacy).some(scope => canReadWorkbenchReviews(session, scope))
    : anyWorkbenchAction(session, 'key.review', 'audit.read'));
}

export function keyReviewScopes(session: AdminSession, legacy: AdminScope, canonical: WorkbenchScope) {
  if (!canonical.workspace_id) return [legacy];
  const workspace = session.workbench?.workspaces.find(item => item.id === canonical.workspace_id);
  return (workspace?.legacy_scopes ?? []).filter(mapping =>
    (!canonical.project_id || canonical.project_id === mapping.project_id) &&
    (canReadWorkbenchReviews(session, { workspace_id: canonical.workspace_id, project_id: mapping.project_id }) ||
      canList(session.grants ?? [], auditRoles, mapping.legacy_scope))).map(mapping => mapping.legacy_scope);
}

export function canAttestKeyReview(session: AdminSession, scope: AdminScope) {
  return canList(session.grants ?? [], platformRoles, scope) || workbenchAction(session, 'key.review') ||
    workbenchScopesForLegacy(session, scope).some(mapped => workbenchAction(session, 'key.review', mapped));
}
