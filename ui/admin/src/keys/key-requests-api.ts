import { AdminError, json } from '../api';
import type { AdminRequest, AdminScope, AdminSession, KeyEntry, KeyIssue } from '../api';
import { adminHref } from '../routes';
import { managementAction } from '../workbench/workbench-auth';

export const keyRequestStatuses = {
  pending: '待審核', approved: '待領取', rejected: '已駁回', expired: '已失效', issued: '已領取',
} as const;
export type KeyRequestStatus = keyof typeof keyRequestStatuses;
type KeyRequestInput = Omit<KeyIssue, 'environment'> & { replacesLineageId?: string };

export interface KeyRequest extends Omit<KeyRequestInput, 'expiresAt' | 'replacesLineageId'> {
  id: string;
  workspaceId: string;
  lineageId?: string;
  environment: 'prod';
  expiresAt: string | null;
  replacesLineageId: string | null;
  status: KeyRequestStatus;
  requestedBy: string;
  decidedBy: string | null;
  decidedAt: string | null;
  reason: string | null;
  requestExpiresAt: string;
  keyId: string | null;
}

export const keyRequestsHref = (scope: AdminScope, id?: string, lineage?: string, focus?: string) =>
  adminHref('key-requests', { id, query: { workspace_id: scope.workspace_id, replacesLineageId: lineage, focus } });

const requestsPath = (workspace: string) => `/workspaces/${encodeURIComponent(workspace)}/key-requests`;

export async function readKeyRequests(request: AdminRequest, scope: AdminScope, status: string, signal: AbortSignal) {
  if (!scope.workspace_id) throw new AdminError(404);
  const query = new URLSearchParams();
  if (status) query.set('status', status);
  const rows: KeyRequest[] = [];
  let revision: number | undefined;
  const seen = new Set<string>();
  do {
    const path = requestsPath(scope.workspace_id) + (query.size ? '?' + query : '');
    if (seen.has(path)) throw new AdminError(409);
    seen.add(path);
    const page = await request<{ items: KeyRequest[]; revision: number; next_cursor?: string }>(path, { signal });
    if (revision !== undefined && revision !== page.revision) throw new AdminError(409);
    revision = page.revision;
    if (page.items.some(row => row.workspaceId !== scope.workspace_id)) throw new AdminError(404);
    rows.push(...page.items.map(item => ({ ...item, revision: page.revision })));
    if (!page.next_cursor) return rows;
    query.set('cursor', page.next_cursor);
  } while (!signal.aborted);
  throw signal.reason;
}

export const submitKeyRequest = (request: AdminRequest, scope: { workspace_id: string }, body: KeyRequestInput) =>
  request<KeyRequest>(requestsPath(scope.workspace_id), json('POST', { ...body, environment: 'prod' }));

export const decideKeyRequest = (request: AdminRequest, item: KeyRequest, decision: 'approve' | 'reject', reason: string) =>
  request<KeyRequest>(`${requestsPath(item.workspaceId)}/${encodeURIComponent(item.id)}/${decision}`,
    json('POST', { revision: item.revision, [decision === 'approve' ? 'note' : 'reason']: reason || undefined }));

export function claimKeyRequest(request: AdminRequest, item: KeyRequest) {
  if (!item.lineageId) throw new AdminError(409);
  return request<{ key: KeyEntry; token: string }>(
    `/workspaces/${encodeURIComponent(item.workspaceId)}/api-keys/${encodeURIComponent(item.lineageId)}/claim`,
    json('POST', { revision: item.revision }));
}

export function canOpenKeyRequests(session: AdminSession, scope: AdminScope = {}) {
  const scopes = scope.workspace_id ? [scope] : session.workspaces.map(w => ({ workspace_id: w.id }));
  return scopes.some(target => canActOnKeyRequest(session, 'key.issue', target) || canActOnKeyRequest(session, 'key.approve', target));
}

export function canActOnKeyRequest(session: AdminSession, action: 'key.issue' | 'key.approve', scope: AdminScope) {
  return managementAction(session, action, { workspace_id: scope.workspace_id });
}
