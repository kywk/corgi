import { json } from './api';
import type { AdminRequest, AdminScope, AdminSession, KeyEntry } from './api';
import { adminHref, scopeQuery } from './routes';
import { anyWorkbenchAction, workbenchAction, workbenchScopesForLegacy } from './workbench-auth';

export const keyRequestStatuses = {
  pending: '待審核', approved: '待領取', rejected: '已駁回', expired: '已失效', issued: '已領取',
} as const;
export type KeyRequestStatus = keyof typeof keyRequestStatuses;

export interface KeyRequestInput {
  name: string;
  workspace_ids: string[];
  owner_actor_id: string;
  owning_team: string;
  description: string;
  expires_at?: string;
  replaces_lineage_id?: string;
}

export interface KeyRequest extends Omit<KeyRequestInput, 'expires_at' | 'replaces_lineage_id'> {
  id: string;
  project_id: string;
  environment: 'prod';
  expires_at: string | null;
  replaces_lineage_id: string | null;
  status: KeyRequestStatus;
  requested_by: string;
  decided_by: string | null;
  decided_at: string | null;
  reason: string | null;
  request_expires_at: string;
  key_id: string | null;
}

export const keyRequestsHref = (scope: AdminScope, id?: string, lineage?: string, focus?: string) =>
  adminHref('key-requests', { id, query: { ...scopeQuery(scope), replaces_lineage_id: lineage, focus } });

const requestsPath = (project: string) => `/projects/${encodeURIComponent(project)}/key-requests`;
const requestPath = (item: KeyRequest) => `${requestsPath(item.project_id)}/${encodeURIComponent(item.id)}`;

export async function readKeyRequests(request: AdminRequest, scope: AdminScope, status: string, signal: AbortSignal) {
  const query = new URLSearchParams();
  if (scope.project_id) query.set('project_id', scope.project_id);
  if (scope.workspace_id) query.set('workspace_id', scope.workspace_id);
  if (status) query.set('status', status);
  return (await request<{ requests: KeyRequest[] }>(`/key-requests${query.size ? `?${query}` : ''}`, { signal })).requests;
}

export const submitKeyRequest = (request: AdminRequest, project: string, body: KeyRequestInput) =>
  request<KeyRequest>(requestsPath(project), json('POST', body));

export const decideKeyRequest = (request: AdminRequest, item: KeyRequest, decision: 'approve' | 'reject', reason: string) =>
  request<KeyRequest>(`${requestPath(item)}/${decision}`, json('POST', decision === 'approve' ? { note: reason || undefined } : { reason }));

export const claimKeyRequest = (request: AdminRequest, item: KeyRequest) =>
  request<{ key: KeyEntry; token: string }>(`${requestPath(item)}/issue`, { method: 'POST' });

export function canOpenKeyRequests(session: AdminSession) {
  return anyWorkbenchAction(session, 'key.issue', 'key.approve') ||
    Boolean(session.grants?.some(grant => grant.role === 'platform_admin' || grant.role === 'project_admin'));
}

export function canActOnKeyRequest(session: AdminSession, action: 'key.issue' | 'key.approve', scope: AdminScope) {
  return workbenchAction(session, action) || workbenchScopesForLegacy(session, scope).some(mapped => workbenchAction(session, action, mapped)) ||
    Boolean(session.grants?.some(grant => (grant.role === 'platform_admin' || action === 'key.issue' && grant.role === 'project_admin') &&
      (!grant.scope.project_id || grant.scope.project_id === scope.project_id) &&
      (!grant.scope.workspace_id || !scope.workspace_id || grant.scope.workspace_id === scope.workspace_id)));
}
