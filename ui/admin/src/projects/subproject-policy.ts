import { AdminError, json, type AdminRequest, type AdminScope, type AdminSession } from '../api';
import { canReadSubprojects } from '../workbench/workbench-access';
import { coversScope } from '../workbench/workbench-auth';

export type ParentScope = Required<AdminScope>;
export type ClientPolicy = {
  accessClient: string; name: string; createSubproject: boolean; rateLimit: number; revision: number;
};
export type Subproject = {
  id: string; parentProjectId: string; externalProjectId: string; name: string; status: string;
  workspaceId: string; accessClient: string; createdAt: string; lastUsedAt: string | null;
  revision: number; configured: number; available: number; total: number;
};
export type Directory = {
  revision: number; limit: number; activeCount: number; pendingCount: number;
  latestRejection?: { at: string; code: string };
  clients: ClientPolicy[]; subprojects: Subproject[];
};

export function canEditSubprojects(session: AdminSession, scope: ParentScope, action: 'project.write' | 'binding.manage' = 'project.write') {
  return canReadSubprojects(session, scope) && session.assignments.some(a =>
    a.role === 'workspace admin' && a.scope.workspace_id === scope.workspace_id &&
    coversScope(a, { workspace_id: scope.workspace_id }) &&
    (a.actions.includes(action) || a.actions.includes('*')));
}

const workspace = (scope: ParentScope) => '/workspaces/' + encodeURIComponent(scope.workspace_id);
const parent = (scope: ParentScope) => workspace(scope) + '/projects/' + encodeURIComponent(scope.project_id);

export async function readSubprojects(request: AdminRequest, scope: ParentScope, signal: AbortSignal) {
  const data = await request<Directory>(parent(scope) + '/subprojects', { signal });
  if (data.subprojects.some(row => row.parentProjectId !== scope.project_id || row.workspaceId !== scope.workspace_id)) {
    throw new AdminError(404);
  }
  return data;
}

export type Change = { limit: number } | { accessClient: string; createSubproject: boolean } |
  { accessClient: string; rateLimit: number };

export function patchPolicy(request: AdminRequest, scope: ParentScope, data: Directory, change: Change) {
  let path = parent(scope);
  let body;
  if ('rateLimit' in change) {
    const client = data.clients.find(c => c.accessClient === change.accessClient);
    if (!client) throw new AdminError(404);
    path = workspace(scope) + '/access-clients/' + encodeURIComponent(client.accessClient);
    body = { revision: client.revision, rateLimit: change.rateLimit };
  } else {
    body = { revision: data.revision, ...change };
  }
  return request<{ revision: number; auditId: string }>(path + '/subproject-policy', json('PATCH', body));
}
