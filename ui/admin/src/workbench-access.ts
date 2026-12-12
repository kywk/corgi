import type { AdminScope, AdminSession } from './api';
import { adminHref, projectHref, scopeQuery } from './routes';
import type { AdminPage } from './routes';
import { anyWorkbenchAction, workbenchAction } from './workbench-auth';

export type ResourceAccess = 'manage' | 'read';

export function canManageEventSubscriptions(session: AdminSession) {
  return workbenchAction(session, 'event.subscription.write');
}

export function canReportKeyLeak(session: AdminSession) {
  return anyWorkbenchAction(session, 'key.leak.report');
}

export function canReadGovernanceSettings(session: AdminSession) {
  return anyWorkbenchAction(session, 'settings.read', 'governance.settings.write');
}

export function canWriteGovernanceSettings(session: AdminSession) {
  return workbenchAction(session, 'governance.settings.write');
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
      return anyWorkbenchAction(session, 'provider.read');
    case 'event-subscriptions':
      return canManageEventSubscriptions(session) && (!current || !scope.workspace_id);
    case 'key-leak-report':
      return canReportKeyLeak(session) && (!current || !scope.workspace_id);
    case 'key-requests':
      return hasScopedAction(session, scope, 'key.issue', 'key.approve');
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
      if (current && routeDetail === 'rehearsal') return canReadRehearsals(session, scope);
      return hasScopedAction(session, scope, ...projectActions) || (!scope.workspace_id && session.workspaces.length > 0);
    case 'company-agents':
      return workbenchAction(session, 'agent.write') || workbenchAction(session, 'audit.read') || workbenchAction(session, 'release.publish');
    case 'agent-resources':
      return Boolean(resourceLibraryAccess(session));
    case 'release-inbox':
      return hasScopedAction(session, scope, 'agent.write', 'release.publish', 'harness.write', 'skill.write');
    case 'nodes':
      return scope.project_id
        ? hasScopedAction(session, scope, 'settings.read', 'agent.write', 'release.publish')
        : workbenchAction(session, 'platform.policy.write');
  }
}

export function entryHref(page: AdminPage, scope: AdminScope) {
  if (page === 'providers') {
    return adminHref(page, { query: scopeQuery({ workspace_id: scope.workspace_id }) });
  }
  if (page === 'nodes' || page === 'company-agents' || page === 'agent-resources') {
    return adminHref(page, { query: scopeQuery(page === 'nodes' ? scope : {}) });
  }
  if (page === 'rudy' || page === 'event-subscriptions' || page === 'key-leak-report' || page === 'governance-settings' || page === 'access') {
    return adminHref(page, page === 'access' ? { query: scopeQuery(scope) } : {});
  }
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
  if (pageAllowed('projects', session, scope) && anyWorkbenchAction(session, 'release.publish', 'project.write', 'key.issue', 'workspace.write')) {
    return adminHref('projects', { query: scopeQuery(scope) });
  }
  if (pageAllowed('providers', session, scope)) return adminHref('providers');
  if (pageAllowed('overview', session, scope)) return adminHref('overview', { query: scopeQuery(scope) });
  if (pageAllowed('audit', session, scope)) return adminHref('audit', { query: scopeQuery(scope) });
  return adminHref('scope', { query: scopeQuery(scope) });
}
