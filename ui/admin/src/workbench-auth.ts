import type { AdminSession } from './api';
import { adminHref } from './routes';
import type { AdminPage } from './routes';

export type WorkbenchScope = { workspace_id?: string; project_id?: string };

export const workbenchRoles = {
  superadmin: '平台管理者',
  'ai manager': 'AI 管理者',
  'workspace admin': 'Workspace 管理者',
  'workspace manager': 'Workspace 配置管理者',
  'business manager': '營運管理者',
  audit: '稽核人員',
} as const;

export type WorkbenchRole = keyof typeof workbenchRoles;

export interface WorkbenchAssignment {
  id: string;
  role: WorkbenchRole;
  scope: WorkbenchScope;
  actor_id?: string;
  group_id?: string;
  issuer?: string;
  permissions?: string[];
  revision: number;
  revoked_at?: string;
}

export interface WorkbenchWorkspace {
  id: string;
  project_ids: string[];
  legacy_scopes?: { project_id: string; legacy_scope: Required<WorkbenchScope> }[];
}

export interface WorkbenchSession {
  assignments: (WorkbenchAssignment & { actions: string[] })[];
  workspaces: WorkbenchWorkspace[];
}

export function workbenchScopeQuery(scope: WorkbenchScope) {
  return { workbench_workspace_id: scope.workspace_id, workbench_project_id: scope.project_id };
}

export function workbenchHref(page: AdminPage, scope: WorkbenchScope, id?: string, detail?: string) {
  return adminHref(page, { id, detail, query: workbenchScopeQuery(scope) });
}

export function workbenchGlobalAdmin(session: AdminSession) {
  return session.grants?.some(grant => grant.role === 'platform_admin' && !grant.scope.project_id && !grant.scope.workspace_id) ?? false;
}

export function workbenchAction(session: AdminSession, action: string, scope: WorkbenchScope = {}) {
  return session.workbench?.assignments.some(assignment => !assignment.revoked_at && assignment.actions.includes(action) &&
    (!assignment.scope.workspace_id || assignment.scope.workspace_id === scope.workspace_id) &&
    (!assignment.scope.project_id || assignment.scope.project_id === scope.project_id)) ?? false;
}

// An aggregate v1 read can be offered if the Gateway has at least one eligible grant.
// Authorization of each v1 row remains with the v1 handler and its mapping.
export function anyWorkbenchAction(session: AdminSession, ...actions: string[]) {
  return session.workbench?.assignments.some(assignment => !assignment.revoked_at &&
    actions.some(action => assignment.actions.includes(action))) ?? false;
}

export function legacyScopeForProject(session: AdminSession, scope: WorkbenchScope) {
  return session.workbench?.workspaces.find(workspace => workspace.id === scope.workspace_id)
    ?.legacy_scopes?.find(mapping => mapping.project_id === scope.project_id)?.legacy_scope;
}

export function workbenchScopesForLegacy(session: AdminSession, scope: WorkbenchScope) {
  return session.workbench?.workspaces.flatMap(workspace => (workspace.legacy_scopes ?? []).flatMap(mapping =>
    mapping.legacy_scope.project_id === scope.project_id && (!scope.workspace_id || mapping.legacy_scope.workspace_id === scope.workspace_id)
      ? [{ workspace_id: workspace.id, project_id: mapping.project_id }] : [])) ?? [];
}
