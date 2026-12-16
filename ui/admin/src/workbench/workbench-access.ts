import type { AdminScope, AdminSession } from '../api';
import { adminHref, projectHref, scopeQuery } from '../routes';
import type { AdminPage } from '../routes';
import { canOpenKeyRequests } from '../keys/key-requests-api';
import { coversScope, canReadKeys, anyWorkbenchAction, workbenchAction } from './workbench-auth';

export type ResourceAccess = 'manage' | 'read';

export function canManageEventSubscriptions(session: AdminSession) {
  return workbenchAction(session, 'event.subscription.write');
}

export function canReportKeyLeak(session: AdminSession) {
  return anyWorkbenchAction(session, 'key.leak.report');
}

export function canReadGovernanceSettings(session: AdminSession) {
  return workbenchAction(session, 'settings.read');
}

export function canWriteGovernanceSettings(session: AdminSession) {
  return workbenchAction(session, 'governance.settings.write');
}

export function hasWorkspaceAdminAction(session: AdminSession, workspace_id?: string, action = 'project.write') {
  return Boolean(workspace_id && session.actor.kind === 'human' && session.actor.id && session.assignments.some(a =>
    a.role === 'workspace admin' && a.scope.workspace_id === workspace_id && coversScope(a, { workspace_id }) &&
    (a.actions.includes(action) || a.actions.includes('*'))));
}

export function canReadSubprojects(session: AdminSession, scope: AdminScope) {
  return Boolean(scope.workspace_id && scope.project_id && session.actor.kind === 'human' &&
    session.actor.id && workbenchAction(session, 'settings.read', scope));
}

export function canReadRehearsals(session: AdminSession, scope: AdminScope) {
  if (session.actor.kind !== 'human' || !scope.workspace_id || !scope.project_id) return false;
  return workbenchAction(session, 'evaluation.run', scope) || workbenchAction(session, 'roles.assign', scope);
}

export function resourceLibraryAccess(session: AdminSession, scope: AdminScope = {}): ResourceAccess | undefined {
  if (scope.workspace_id && scope.project_id) {
    if (workbenchAction(session, 'harness.write', scope) || workbenchAction(session, 'skill.write', scope)) return 'manage';
    if (workbenchAction(session, 'settings.read', scope) || workbenchAction(session, 'audit.read', scope) ||
      workbenchAction(session, 'agent.write', scope) || workbenchAction(session, 'release.publish', scope)) return 'read';
    return undefined;
  }
  if (workbenchAction(session, 'harness.write') || workbenchAction(session, 'skill.write')) return 'manage';
  if (workbenchAction(session, 'audit.read') || workbenchAction(session, 'settings.read')) return 'read';
  return undefined;
}

export function hasScopedAction(session: AdminSession, scope: AdminScope, ...actions: string[]) {
  return scope.workspace_id
    ? actions.some(action => workbenchAction(session, action, scope))
    : anyWorkbenchAction(session, ...actions);
}

const projectActions = [
  'workspace.write', 'project.write', 'agent.write', 'group.write',
  'harness.write', 'skill.write', 'release.publish', 'evaluation.run',
  'key.issue', 'key.approve', 'key.suspend', 'budget.write',
  'settings.read', 'cost.read', 'statistics.read',
];

export function pageAllowed(page: AdminPage, session: AdminSession, scope: AdminScope = {}, routeId = '', routeDetail = '', current = false) {
  switch (page) {
    case 'scope':
    case 'access':
      return true;
    case 'providers':
      return hasScopedAction(session, scope, 'provider.read') &&
        (!current || routeDetail !== 'edit' || workbenchAction(session, 'provider.settings.write'));
    case 'event-subscriptions':
      return canManageEventSubscriptions(session) && (!current || !scope.workspace_id);
    case 'key-leak-report':
      return hasScopedAction(session, scope, 'key.leak.report') && (!current || !scope.workspace_id);
    case 'transfers': return hasWorkspaceAdminAction(session, scope.workspace_id) && (!current || !scope.project_id);
    case 'registrations':
      return Boolean(scope.workspace_id && scope.project_id && session.actor.kind === 'human' &&
        session.actor.id && workbenchAction(session, 'registration.read', scope));
    case 'api-keys': return canReadKeys(session, scope);
    case 'key-requests': return Boolean(scope.workspace_id && canOpenKeyRequests(session, scope));
    case 'key-reviews':
      return hasScopedAction(session, scope, 'key.review', 'audit.read');
    case 'governance-settings':
      return canReadGovernanceSettings(session) && (!current || !scope.workspace_id);
    case 'rudy':
      return (workbenchAction(session, 'provider.settings.write') || (!routeId && workbenchAction(session, 'workspace.write'))) &&
        (!current || (!scope.workspace_id && !routeDetail));
    case 'overview':
      return hasScopedAction(session, scope, 'statistics.read');
    case 'costs':
      return hasScopedAction(session, scope, 'cost.read');
    case 'audit':
      if (current && routeDetail === 'export') return hasScopedAction(session, scope, 'audit.export');
      return hasScopedAction(session, scope, 'audit.read');
    case 'tasks':
      return hasScopedAction(session, scope, 'settings.read', 'statistics.read', 'cost.read');
    case 'workflows':
      return hasScopedAction(session, scope, 'settings.read', 'workflow.approve');
    case 'projects':
      if (current && routeDetail) {
        const has = (...actions: string[]) => hasScopedAction(session, scope, ...actions);
        switch (routeDetail) {
          case 'designer': return session.actor.kind === 'human' && has('agent.write');
          case 'agents': return has('agent.write', 'release.publish', 'settings.read', 'project.write', 'roles.assign');
          case 'agent-resources': return Boolean(resourceLibraryAccess(session, scope));
          case 'subprojects': return canReadSubprojects(session, scope);
          case 'policy': return has('settings.read', 'project.write');
          case 'costs': return has('cost.read', 'budget.write');
          case 'tasks': return has('settings.read', 'statistics.read');
          case 'evaluation': return has('evaluation.run');
          case 'rehearsal': return canReadRehearsals(session, scope);
        }
      }
      return hasScopedAction(session, scope, ...projectActions);
    case 'company-agents':
      return (!current || !scope.workspace_id) && (workbenchAction(session, 'agent.write') || workbenchAction(session, 'audit.read') || workbenchAction(session, 'release.publish'));
    case 'agent-resources':
      return (!current || !scope.workspace_id) && Boolean(resourceLibraryAccess(session));
    case 'release-inbox':
      return hasScopedAction(session, scope, 'agent.write', 'release.publish', 'harness.write', 'skill.write');
    case 'nodes':
      return scope.project_id
        ? hasScopedAction(session, scope, 'settings.read', 'agent.write', 'release.publish')
        : workbenchAction(session, 'platform.policy.write');
  }
}

export function platformPage(page: AdminPage, scope: AdminScope) {
  return page === 'company-agents' || page === 'agent-resources' || page === 'rudy' ||
    page === 'event-subscriptions' || page === 'key-leak-report' || page === 'governance-settings' ||
    (page === 'nodes' && !scope.project_id);
}

export function entryHref(page: AdminPage, scope: AdminScope) {
  if (page === 'providers' || page === 'key-requests' || page === 'transfers') {
    return adminHref(page, { query: scopeQuery({ workspace_id: scope.workspace_id }) });
  }
  if (platformPage(page, scope)) return adminHref(page);
  if (page === 'projects' && scope.workspace_id && scope.project_id) {
    return projectHref({ workspace_id: scope.workspace_id, project_id: scope.project_id });
  }
  return adminHref(page, { query: scopeQuery(scope) });
}

export function homeHref(session: AdminSession, scope: AdminScope = {}) {
  if (scope.workspace_id && scope.project_id && pageAllowed('projects', session, scope)) {
    return projectHref({ workspace_id: scope.workspace_id, project_id: scope.project_id });
  }
  if (!scope.workspace_id && !scope.project_id && workbenchAction(session, 'statistics.read')) {
    return adminHref('overview');
  }
  if (pageAllowed('projects', session, scope) && hasScopedAction(session, scope, 'release.publish', 'agent.write', 'project.write', 'key.issue', 'workspace.write')) {
    return adminHref('projects', { query: scopeQuery(scope) });
  }
  if (pageAllowed('providers', session, scope)) return entryHref('providers', scope);
  if (pageAllowed('overview', session, scope)) return adminHref('overview', { query: scopeQuery(scope) });
  if (pageAllowed('audit', session, scope)) return adminHref('audit', { query: scopeQuery(scope) });
  return adminHref('scope', { query: scopeQuery(scope) });
}
