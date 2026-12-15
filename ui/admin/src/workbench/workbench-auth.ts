import type { AdminScope, AdminSession } from '../api';

export type WorkbenchScope = AdminScope;

export const workbenchRoles = {
  superadmin: '平台超級管理者',
  'ai manager': 'AI 管理者',
  'workspace admin': 'Workspace 管理者',
  'workspace manager': 'Workspace 配置管理者',
  'business manager': '商務檢視者',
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
  permissions?: ('audit.export' | 'key.leak.report')[];
  revision: number;
  revoked_at?: string;
  actions: string[];
}

export interface WorkbenchWorkspace {
  id: string;
  project_ids: string[];
}

export function coversScope(assignment: WorkbenchAssignment, scope: WorkbenchScope) {
  return !assignment.revoked_at &&
    (!assignment.scope.workspace_id || assignment.scope.workspace_id === scope.workspace_id) &&
    (!assignment.scope.project_id || assignment.scope.project_id === scope.project_id);
}

export function workbenchAction(session: AdminSession, action: string, scope: WorkbenchScope = {}) {
  return session.assignments.some(assignment => coversScope(assignment, scope) &&
    (assignment.actions.includes('*') || assignment.actions.includes(action)));
}

export function anyWorkbenchAction(session: AdminSession, ...actions: string[]) {
  return session.assignments.some(assignment => !assignment.revoked_at &&
    (assignment.actions.includes('*') || actions.some(action => assignment.actions.includes(action))));
}

export function isSuperadmin(session: AdminSession) {
  return session.assignments.some(assignment => !assignment.revoked_at &&
    assignment.role === 'superadmin' && !assignment.scope.workspace_id && !assignment.scope.project_id);
}

export function authorizationKey(session: AdminSession) {
  return JSON.stringify([
    session.actor.kind,
    session.actor.id,
    session.assignments.map(assignment => [assignment.id, assignment.revision, assignment.role, assignment.scope, assignment.actions, assignment.revoked_at ?? '']),
  ]);
}

export function sessionKey(session: AdminSession) {
  return JSON.stringify([
    authorizationKey(session),
    session.workspaces.map(workspace => [workspace.id, workspace.project_ids]),
  ]);
}

// Check role, permission and scope on the same assignment.
export function managementAction(session: AdminSession, action: string, scope: AdminScope) {
  return session.actor.kind === 'human' && session.assignments.some(a =>
    coversScope(a, scope) && (a.actions.includes('*') || a.actions.includes(action)) &&
    (a.role === 'superadmin' || a.role === 'workspace admin' ||
      (a.role === 'workspace manager' && action === 'release.publish')));
}

export function canReadKeys(session: AdminSession, scope: AdminScope) {
  const workspace = { workspace_id: scope.workspace_id };
  return Boolean(scope.workspace_id && session.actor.kind === 'human' && (
    ['key.issue', 'key.suspend', 'key.approve', 'key.review'].some(action => managementAction(session, action, workspace)) ||
    session.assignments.some(a => a.role === 'business manager' && coversScope(a, workspace) && a.actions.includes('settings.read'))
  ));
}
