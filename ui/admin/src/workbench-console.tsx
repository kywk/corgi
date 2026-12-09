import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { DataTable, EmptyState, Field, Loading, Notice, PageHeader } from '@agent-gateway/ui';
import type { AdminClient, AdminConnection, AdminRequest, ReportScope } from './api';
import { AuditExportPage, AuditExportStart } from './audit-export';
import { Panel } from './components';
import { CostPage } from './enterprise/costs';
import { AuditSearchPage, DiagnosticsPage } from './enterprise/diagnostics';
import { auditRoles, canList, hasGrant, roleLabels } from './enterprise/model';
import type { EnterpriseResources, ScopedSession } from './enterprise/model';
import { OverviewPage } from './enterprise/overview';
import { gatewayEnterprise, useScopedClient } from './enterprise/scoped-client';
import { WorkflowPage } from './enterprise/workflows';
import { EventDeliveriesPage, EventSubscriptionsPage } from './event-subscriptions';
import { KeyLeakReportPage } from './key-leak-report';
import { canOpenKeyRequests, keyRequestsHref } from './key-requests-api';
import { KeyRequestsPage } from './key-requests';
import { KeyReviewsPage } from './key-reviews';
import { canReadGovernanceSettings, canWriteGovernanceSettings, GovernanceSettingsPage } from './governance-settings';
import { ProjectNodeAvailability } from './nodes';
import { ProvidersPage } from './providers';
import { RudyGatewayPage } from './rudy-gateway';
import { adminHref, projectHref, scopeQuery, useRoute } from './routes';
import type { AdminPage, AdminRoute } from './routes';
import { RudyEntry } from './rudy-context';
import { RudyHandoffRoute } from './rudy-handoff';
import { RudyAssistant } from './rudy-model-diagnosis';
import { canManageEventSubscriptions, canReportKeyLeak, v1PageAllowed } from './workbench-access';
import type { WorkbenchScope, WorkbenchSession } from './workbench-auth';
import { anyWorkbenchAction, legacyScopeForProject, workbenchAction, workbenchGlobalAdmin, workbenchHref, workbenchRoles,
  workbenchScopeQuery, workbenchScopesForLegacy } from './workbench-auth';
import { IdentityPage } from './workbench-identity';
import { WorkbenchProjectPage } from './workbench-publication';
import { canReadRehearsals } from './workbench-rehearsal';
import { adminNavigation, WorkbenchShell } from './workbench-shell';

type LegacyContentProps = {
  client: AdminClient; request: AdminRequest; resources: EnterpriseResources; session: ScopedSession;
  route: AdminRoute; globalAdministrator: boolean; onAccessLost: () => void;
};
type Props = {
  connection: AdminConnection; session: ScopedSession & { workbench: WorkbenchSession };
  onLogout: () => Promise<void>; legacyContent: (props: LegacyContentProps) => ReactNode;
};

export function WorkbenchConsole({ connection, session, onLogout, legacyContent }: Props) {
  const route = useRoute();
  const projection = session.workbench;
  const scope = {
    workspace_id: route.query.get('workbench_workspace_id') || undefined,
    project_id: route.query.get('workbench_project_id') || undefined,
  };
  const selected = projection.workspaces.find(workspace => workspace.id === scope.workspace_id);
  const scoped = route.query.has('workbench_workspace_id') || route.query.has('workbench_project_id');
  const legacyScoped = Boolean(route.scope.project_id || route.scope.workspace_id);
  const validScope = !scoped || Boolean(selected && (!scope.project_id || selected.project_ids.includes(scope.project_id)) &&
    !legacyScoped && route.query.getAll('workbench_workspace_id').length <= 1 && route.query.getAll('workbench_project_id').length <= 1 &&
    !(route.query.has('workbench_project_id') && !scope.project_id));
  const globalAdministrator = workbenchGlobalAdmin(session) || workbenchAction(session, 'roles.assign');

  function allowed(page: AdminPage, target: WorkbenchScope, current = false) {
    const legacy = current && !target.workspace_id ? route.scope : {};
    const fromLegacy = (name: AdminPage) => v1PageAllowed(name, session, legacy, true);
    const report = (action: string) => target.workspace_id
      ? workbenchAction(session, action, target) || workbenchGlobalAdmin(session)
      : anyWorkbenchAction(session, action) || fromLegacy(page) || globalAdministrator;
    switch (page) {
      case 'scope':
      case 'access': return true;
      case 'workbench': return current && route.id === 'rehearsal'
        ? canReadRehearsals(session, target) : report('settings.read') || report('release.publish');
      case 'providers': return anyWorkbenchAction(session, 'provider.read') || globalAdministrator;
      case 'event-subscriptions':
        return canManageEventSubscriptions(session) && (!current || !target.workspace_id && !legacy.project_id && !legacy.workspace_id);
      case 'key-leak-report':
        return canReportKeyLeak(session) && (!current || !target.workspace_id && !legacy.project_id && !legacy.workspace_id);
      case 'key-requests': return canOpenKeyRequests(session) && (!current || !target.workspace_id);
      case 'key-reviews': return report('key.review') || report('audit.read');
      case 'governance-settings':
        return canReadGovernanceSettings(session) && (!current || !target.workspace_id && !legacy.project_id && !legacy.workspace_id);
      case 'rudy': return (workbenchGlobalAdmin(session) || workbenchAction(session, 'provider.settings.write') ||
        !route.id && workbenchAction(session, 'project.write')) &&
        (!current || !target.workspace_id && !legacy.project_id && !legacy.workspace_id && !route.detail);
      case 'overview': return report('statistics.read');
      case 'costs': return report('cost.read');
      case 'audit':
        if (current && route.detail === 'export') return anyWorkbenchAction(session, 'audit.export') ||
          session.grants.some(grant => grant.permissions?.includes('audit.export'));
        return report('audit.read');
      case 'tasks':
      case 'workflows':
        return target.workspace_id ? globalAdministrator || workbenchAction(session, 'settings.read', target)
          : globalAdministrator || fromLegacy(page) || anyWorkbenchAction(session, 'settings.read');
      case 'projects': return globalAdministrator || fromLegacy(page) ||
        anyWorkbenchAction(session, 'settings.read', 'project.write', 'key.issue', 'agent.write', 'harness.write', 'skill.write');
      case 'release-inbox': return globalAdministrator || fromLegacy(page);
      case 'nodes': return target.project_id ? globalAdministrator || workbenchAction(session, 'settings.read', target)
        : globalAdministrator || fromLegacy(page);
      case 'company-agents':
      case 'agent-resources': return globalAdministrator || fromLegacy(page);
    }
  }

  function href(page: AdminPage, target: WorkbenchScope = scope) {
    if (page === 'key-reviews' && !target.workspace_id) return adminHref(page, { query: scopeQuery(route.scope) });
    if (page === 'key-requests') {
      const legacy = legacyScopeForProject(session, target);
      const project = route.page === 'projects' ? route.id : route.scope.project_id;
      return keyRequestsHref(legacy ?? (project ? { project_id: project, workspace_id: route.scope.workspace_id } : {}));
    }
    if (page === 'rudy' || page === 'event-subscriptions' || page === 'key-leak-report' || page === 'governance-settings') return adminHref(page);
    if (page === 'projects') {
      const legacy = legacyScopeForProject(session, target);
      return legacy ? projectHref(legacy.project_id) : adminHref(page);
    }
    return page === 'company-agents' || page === 'agent-resources' || page === 'nodes' && !target.project_id || page === 'release-inbox'
      ? adminHref(page) : workbenchHref(page, target);
  }

  function home(target: WorkbenchScope) {
    const projectionScope = !target.workspace_id && projection.workspaces.length === 1
      ? { workspace_id: projection.workspaces[0].id } : target;
    const workspace = projection.workspaces.find(item => item.id === projectionScope.workspace_id);
    const next = workspace?.project_ids.length === 1 && !projectionScope.project_id
      ? { ...projectionScope, project_id: workspace.project_ids[0] } : projectionScope;
    if (globalAdministrator || anyWorkbenchAction(session, 'release.publish') && allowed('workbench', next)) return href('workbench', next);
    if (allowed('providers', next)) return href('providers', next);
    if (allowed('overview', next)) return href('overview', next);
    if (allowed('audit', next)) return href('audit', next);
    return href('scope', next);
  }

  const entry = home(validScope ? scope : {});
  useEffect(() => { if (route.isEntry) window.location.replace(entry); }, [route.isEntry, entry]);
  const canOpen = !route.notFound && validScope && allowed(route.page, scope, true);
  const roles = [...new Set([
    ...projection.assignments.map(assignment => workbenchRoles[assignment.role] ?? assignment.role),
    ...session.grants.map(grant => roleLabels[grant.role]),
  ])];
  const scopeKey = JSON.stringify([route.page, scope.workspace_id, scope.project_id, route.scope.project_id, route.scope.workspace_id,
    route.page === 'projects' ? route.id : undefined]);
  const visibleWorkspaces = projection.workspaces;
  const scopePicker = <div className="enterprise-picker">
    <Field label="目前 Workspace">{control => <select {...control} value={canOpen ? scope.workspace_id ?? '' : ''}
      onChange={event => {
        const workspace = visibleWorkspaces.find(item => item.id === event.currentTarget.value);
        const next = { workspace_id: workspace?.id };
        const keepPage = canScopePage(route.page) && allowed(route.page, next);
        window.location.hash = keepPage ? href(route.page, next) : home(next);
      }}>
      <option value="">選擇 Workspace</option>
      {visibleWorkspaces.map(workspace => <option value={workspace.id} key={workspace.id}>{workspace.id}</option>)}
    </select>}</Field>
    {selected?.project_ids.length && canOpen ? <Field label="目前 Project">{control => <select {...control} value={scope.project_id ?? ''}
      onChange={event => {
        const next = { workspace_id: scope.workspace_id, project_id: event.currentTarget.value || undefined };
        window.location.hash = canScopePage(route.page) && allowed(route.page, next) ? href(route.page, next) : home(next);
      }}>
      <option value="">Workspace 全部 Project</option>
      {selected.project_ids.map(id => <option value={id} key={id}>{id}</option>)}
    </select>}</Field> : null}
  </div>;

  const location = canOpen && route.page === 'event-subscriptions' && route.detail === 'deliveries' ? '投遞紀錄'
    : canOpen && route.page === 'workbench' && route.id === 'rehearsal' ? '調度演練' : undefined;
  const shell = <WorkbenchShell page={canOpen ? route.page : 'scope'} home={entry} location={location}
    canNavigate={page => allowed(page, canOpen ? scope : {})} href={page => href(page, canOpen ? scope : {})}
    workspace={canOpen ? scope.workspace_id ?? route.scope.workspace_id : undefined}
    project={canOpen ? scope.project_id ?? (route.page === 'projects' ? route.id || undefined : route.scope.project_id) : undefined}
    scopePicker={scopePicker} roles={roles.join('、') || '無有效授權'} actor={session.actor?.id} onLogout={onLogout}
    topbarAction={<RudyEntry global />}>
    {route.isEntry ? <Loading text="正在開啟管理台…" /> : !canOpen ? <>
      <PageHeader title="目前無法存取這個頁面" />
      <Notice message="請從目前已授權的 Workspace 或 Project 重新選擇。" />
      <p><a href={entry}>返回授權首頁</a></p>
    </> : route.page === 'scope' ? <ScopeHome projection={projection} href={home} /> :
      <WorkbenchContent key={scopeKey} connection={connection} session={session} route={route} scope={scope}
        canonical={scoped} globalAdministrator={globalAdministrator} legacyContent={legacyContent}
        canReadTasks={allowed('tasks', scope)} canReadCosts={allowed('costs', scope)} />}
    <RudyHandoffRoute request={connection.request} query={route.query} />
  </WorkbenchShell>;

  const legacyAdmin = workbenchGlobalAdmin(session);
  const diagnose = 'rudy.model.diagnose';
  if (!legacyAdmin && !anyWorkbenchAction(session, diagnose)) return shell;
  const diagnosisWorkspaces = visibleWorkspaces.filter(item => legacyAdmin || workbenchAction(session, diagnose, { workspace_id: item.id }));
  const mappings = canOpen && !scoped ? workbenchScopesForLegacy(session, {
    ...route.scope, project_id: route.page === 'projects' ? route.id || undefined : route.scope.project_id,
  }) : [];
  const contextScope: WorkbenchScope = canOpen ? scoped ? scope : mappings.length === 1 ? mappings[0] : {} : {};
  const source = canOpen && route.id ? route.page === 'providers' ? { providerId: route.id }
    : route.page === 'tasks' ? { taskId: route.id } : undefined : undefined;
  const pageName = location ?? (canOpen ? adminNavigation.flatMap(group => group.pages).find(([page]) => page === route.page)?.[1] : undefined);
  return <RudyAssistant request={connection.request} workspaces={diagnosisWorkspaces} scope={contextScope}
    address={window.location.hash} page={pageName ?? '授權範圍'} pageId={canOpen ? route.page : 'scope'} source={source}
    allowGlobalChat={legacyAdmin || workbenchAction(session, diagnose)}
    scopeForLegacy={legacy => {
      const scopes = workbenchScopesForLegacy(session, legacy);
      return scopes.length === 1 ? scopes[0] : undefined;
    }}
    canUseHistory={session.actor?.kind === 'human'}
    canReadTasks={target => legacyAdmin || workbenchAction(session, 'settings.read', target)}>{shell}</RudyAssistant>;
}

function canScopePage(page: AdminPage) {
  return page === 'workbench' || page === 'providers' || page === 'overview' || page === 'costs' ||
    page === 'tasks' || page === 'workflows' || page === 'audit' || page === 'access' || page === 'nodes' || page === 'key-reviews';
}

function ScopeHome({ projection, href }: { projection: WorkbenchSession; href: (scope: WorkbenchScope) => string }) {
  return <>
    <PageHeader title="選擇授權範圍" />
    <Panel title="可用 Workspace" flush>
      {projection.workspaces.length ? <DataTable caption="已授權 Workspace">
        <thead><tr><th scope="col">Workspace</th><th scope="col">Project</th></tr></thead>
        <tbody>{projection.workspaces.map(workspace => <tr key={workspace.id}>
          <th scope="row"><a href={href({ workspace_id: workspace.id })}>{workspace.id}</a></th>
          <td>{workspace.project_ids.map(project => <a key={project} className="admin-subline" href={href({
            workspace_id: workspace.id, project_id: project,
          })}>{project}</a>)}</td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="目前沒有已授權的 Workspace" heading="h3" />}
    </Panel>
  </>;
}

function WorkbenchContent({ connection, ...props }: {
  connection: AdminConnection; session: Props['session']; route: AdminRoute; scope: WorkbenchScope; canonical: boolean;
  globalAdministrator: boolean; legacyContent: Props['legacyContent']; canReadTasks: boolean; canReadCosts: boolean;
}) {
  const [failed, setFailed] = useState('');
  const [retry, setRetry] = useState(0);
  const address = window.location.hash;
  const onAccessLost = useCallback(() => setFailed(address), [address]);
  return failed === address ? <Notice message="此範圍或資料目前無法存取。"
    retry={() => { setFailed(''); setRetry(value => value + 1); }} retryLabel="重新檢查存取權" />
    : <ScopedWorkbenchContent key={retry} {...props} connection={connection} onAccessLost={onAccessLost} />;
}

function ScopedWorkbenchContent({ connection, session, route, scope, canonical, globalAdministrator, legacyContent,
  onAccessLost, canReadTasks, canReadCosts }: {
  connection: AdminConnection; session: Props['session']; route: AdminRoute; scope: WorkbenchScope; canonical: boolean;
  globalAdministrator: boolean; legacyContent: Props['legacyContent']; onAccessLost: () => void;
  canReadTasks: boolean; canReadCosts: boolean;
}) {
  const { client, request } = useScopedClient(connection);
  const resources = useMemo(() => gatewayEnterprise(client, request), [client, request]);
  const reportScope: ReportScope = canonical ? workbenchScopeQuery(scope) : scopeQuery(route.scope);
  const legacy = route.scope;
  const canCompare = canonical ? globalAdministrator || workbenchAction(session, 'settings.read', scope)
    : globalAdministrator || hasGrant(session.grants, ['platform_admin', 'project_admin'], legacy);
  switch (route.page) {
    case 'key-leak-report': return <KeyLeakReportPage client={client} />;
    case 'key-requests': return <KeyRequestsPage client={client} route={route} session={session} />;
    case 'key-reviews': return <KeyReviewsPage request={request} session={session} legacy={legacy} canonical={scope} onAccessLost={onAccessLost} />;
    case 'governance-settings': return <GovernanceSettingsPage client={client} editable={canWriteGovernanceSettings(session)} />;
    case 'event-subscriptions':
      return route.detail === 'deliveries' ? <EventDeliveriesPage key={route.id} client={client} id={route.id} />
        : <EventSubscriptionsPage key={route.id} client={client} initialID={route.id} />;
    case 'workbench': return <WorkbenchProjectPage request={request} route={route} scope={scope} session={session}
      canReadTasks={canReadTasks} canReadStatistics={workbenchGlobalAdmin(session) || workbenchAction(session, 'statistics.read', scope)} />;
    case 'rudy': return <RudyGatewayPage request={request} workID={route.id}
      actorID={session.actor?.kind === 'human' ? session.actor.id : undefined}
      canConfigureGateway={workbenchGlobalAdmin(session) || workbenchAction(session, 'provider.settings.write')}
      canCreateWorkspace={workbenchGlobalAdmin(session) || workbenchAction(session, 'project.write')}
      workspaces={session.workbench.workspaces} />;
    case 'providers': return <ProvidersPage request={request} id={route.id} detail={route.detail} scope={scope}
      creating={route.query.has('create')}
      canReadCatalog={workbenchGlobalAdmin(session) || workbenchAction(session, 'provider.read')}
      canConfigure={workbenchGlobalAdmin(session) || workbenchAction(session, 'provider.settings.write')}
      canGrant={Boolean(scope.workspace_id && (workbenchGlobalAdmin(session) || workbenchAction(session, 'provider.grant.write', scope)))} />;
    case 'access': return <IdentityPage request={request} projection={session.workbench} scope={scope}
      canAssign={globalAdministrator} canRevokeSessions={globalAdministrator || workbenchAction(session, 'session.revoke')} />;
    case 'overview': return <OverviewPage resources={resources} route={route} scope={reportScope} session={session} onAccessLost={onAccessLost}
      workbenchLinks={{ tasks: canReadTasks, costs: canReadCosts }} />;
    case 'costs': {
      const mapped = workbenchScopesForLegacy(session, legacy);
      const canEditBudget = !canonical && Boolean(legacy.project_id && !legacy.workspace_id) &&
        (globalAdministrator || mapped.length > 0 && mapped.every(item => workbenchAction(session, 'budget.write', item)));
      return <CostPage read={resources.costs!} route={route} scope={reportScope} onAccessLost={onAccessLost}
        canOpenTask={canReadTasks} budgetRequest={canEditBudget ? request : undefined} />;
    }
    case 'tasks': return route.detail === 'agent-configuration' && !canCompare ? <Notice message="目前無法存取任務配置比對。" />
      : <DiagnosticsPage resources={resources} route={route} scope={reportScope} session={session} onAccessLost={onAccessLost}
        canCompare={canCompare} canReadCosts={canReadCosts} />;
    case 'workflows': return <WorkflowPage reads={resources.workflows!} id={route.id} query={route.query} scope={reportScope} onAccessLost={onAccessLost} />;
    case 'nodes':
      if (scope.project_id) return <ProjectNodeAvailability request={request} scope={reportScope} />;
      break;
    case 'audit': {
      if (route.detail === 'export' && route.id) return <AuditExportPage request={request} id={route.id} back={route.query.get('return_to') ?? undefined} />;
      if (route.detail === 'revision') break;
      const canExport = canonical ? workbenchAction(session, 'audit.export', scope) ||
        hasGrant(session.grants, auditRoles, {}, 'audit.export') :
        workbenchAction(session, 'audit.export') || hasGrant(session.grants, auditRoles, legacy, 'audit.export');
      return <AuditSearchPage audit={resources.audit!} route={route} scope={reportScope} session={session} onAccessLost={onAccessLost}
        exportControls={canExport ? (filters, keyword) => <AuditExportStart request={request} canonical={canonical || workbenchAction(session, 'audit.export') && !legacy.project_id}
          scope={canonical ? scope : legacy} filters={filters} keyword={keyword} /> : undefined} />;
    }
  }
  if (route.page === 'projects' && (legacy.workspace_id && !route.id || legacy.project_id && route.id && legacy.project_id !== route.id)) {
    return <Notice message="Project 與 Workspace 的網址範圍不一致。" />;
  }
  if (route.page === 'audit' && !globalAdministrator && !canList(session.grants, auditRoles, legacy)) {
    return <Notice message="目前無法存取這筆既有版本紀錄。" />;
  }
  return legacyContent({ client, request, resources, session, route, globalAdministrator, onAccessLost });
}
