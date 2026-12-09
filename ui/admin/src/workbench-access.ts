import { canBrowseProjectResources, resourceLibraryAccess } from './agent-resources-api';
import type { AdminRole, AdminScope, AdminSession, LoginRole } from './api';
import { auditRoles, canList, hasGrant, managementRoles, platformRoles, roleLabels, taskRoles } from './enterprise/model';
import type { ScopedSession } from './enterprise/model';
import { canReadGovernanceSettings } from './governance-settings';
import { canOpenKeyRequests, keyRequestsHref } from './key-requests-api';
import { canOpenKeyReviews } from './key-review-api';
import { adminHref, agentResourcesHref, projectHref, scopeQuery } from './routes';
import type { AdminPage } from './routes';
import { anyWorkbenchAction } from './workbench-auth';

export const v1Roles = Object.keys(roleLabels) as AdminRole[];

export function canManageEventSubscriptions(session: AdminSession) {
  return session.grants?.some(grant => grant.role === 'platform_admin' && !grant.scope.workspace_id) ||
    session.workbench?.assignments.some(assignment => assignment.role === 'superadmin' && !assignment.revoked_at) || false;
}

export function canReportKeyLeak(session: AdminSession) {
  return Boolean(session.grants?.some(grant => grant.role === 'platform_admin' || grant.permissions?.includes('key.leak.report'))) ||
    anyWorkbenchAction(session, 'key.leak.report');
}

export function legacyConsoleRole({ role, actor, grants }: AdminSession): LoginRole | undefined {
  if (role !== 'platform_admin' && role !== 'project_admin') return;
  if (grants === undefined) return role;

  // V1 bootstrap and Project keys keep their original console and routes.
  if (grants.length !== 1) return;
  const [grant] = grants;
  if (grant.role !== role || grant.scope.workspace_id || grant.permissions?.length) return;
  if (role === 'platform_admin' && actor?.kind === 'system' && !grant.scope.project_id) return role;
  if (role === 'project_admin' && actor?.kind === 'consumer' && grant.scope.project_id) return role;
}

// V1 feature pages still use their published Gateway gates. PW03 owns the newer action and scope projection.
export function v1PageAllowed(page: AdminPage, session: ScopedSession, scope: AdminScope, connected: boolean, legacyRole?: LoginRole) {
  if (legacyRole && (page === 'release-inbox' || page === 'workflows' || page === 'costs' || page === 'overview')) return false;
  switch (page) {
    case 'workbench':
    case 'providers':
    case 'rudy':
    case 'access': return false;
    case 'scope': return true;
    case 'event-subscriptions': return connected && canManageEventSubscriptions(session);
    case 'key-leak-report': return connected && canReportKeyLeak(session);
    case 'key-requests': return connected && canOpenKeyRequests(session);
    case 'key-reviews': return connected && canOpenKeyReviews(session, scope);
    case 'governance-settings': return connected && canReadGovernanceSettings(session);
    case 'overview':
    case 'release-inbox':
    case 'costs': return canList(session.grants, managementRoles, scope);
    case 'company-agents':
    case 'nodes': return hasGrant(session.grants, platformRoles, {});
    case 'agent-resources': return connected && Boolean(resourceLibraryAccess(session.grants));
    case 'projects':
      return canList(session.grants, managementRoles, scope) || connected && !scope.workspace_id &&
        (scope.project_id ? Boolean(resourceLibraryAccess(session.grants, scope.project_id)) : canBrowseProjectResources(session.grants));
    case 'tasks':
    case 'workflows': return canList(session.grants, taskRoles, scope);
    case 'audit': return canList(session.grants, auditRoles, scope);
  }
}

export function v1EntryHref(page: AdminPage, scope: AdminScope, session: ScopedSession, connected: boolean) {
  if (page === 'key-requests') return keyRequestsHref(scope);
  if (page === 'company-agents' || page === 'agent-resources' || page === 'nodes' || page === 'event-subscriptions' ||
    page === 'key-leak-report' || page === 'governance-settings') return adminHref(page);
  if (page === 'projects' && scope.project_id) {
    if (connected && !canList(session.grants, managementRoles, scope) && resourceLibraryAccess(session.grants, scope.project_id)) {
      return agentResourcesHref(scope.project_id);
    }
    const projectAccess = hasGrant(session.grants, managementRoles, { project_id: scope.project_id });
    return projectHref(scope.project_id, !projectAccess || scope.workspace_id ? 'agents' : undefined, scope.workspace_id);
  }
  return adminHref(page, { query: scopeQuery(scope) });
}

function entryScopes(session: ScopedSession, eligible: readonly AdminRole[]) {
  const scopes = new Map<string, AdminScope>();
  for (const grant of session.grants) {
    if (eligible.includes(grant.role)) scopes.set(JSON.stringify(scopeQuery(grant.scope)), grant.scope);
  }
  const available = [...scopes.values()];
  return available.filter(scope => !available.some(other => other !== scope &&
    (!other.project_id || (other.project_id === scope.project_id && !other.workspace_id))));
}

export function v1Home(session: ScopedSession, scope: AdminScope, legacyRole?: LoginRole) {
  if (legacyRole) return adminHref('projects');
  if (canList(session.grants, managementRoles, scope) && (scope.project_id || hasGrant(session.grants, platformRoles, {}))) {
    return adminHref('overview', { query: scopeQuery(scope) });
  }
  const managed = entryScopes(session, managementRoles);
  if (managed.length) {
    const [scope] = managed;
    return managed.length === 1 && scope.project_id
      ? projectHref(scope.project_id, 'agents', scope.workspace_id) : adminHref('scope');
  }
  for (const [role, page] of [['operator', 'tasks'], ['auditor', 'audit']] as const) {
    if (scope.project_id && canList(session.grants, [role], scope)) return adminHref(page, { query: scopeQuery(scope) });
    const scopes = entryScopes(session, [role]);
    if (scopes.length) {
      const first = scopes.length === 1 ? scopes[0] : {};
      return adminHref(page, { query: { ...scopeQuery(first), all: first.project_id ? undefined : '1' } });
    }
  }
  return adminHref('scope');
}
