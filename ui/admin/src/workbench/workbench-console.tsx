import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { DataTable, EmptyState, Field, Loading, Notice, PageHeader } from '@agent-gateway/ui';
import type { AdminClient, AdminConnection, AdminScope, AdminSession } from '../api';
import { AuditExportPage, AuditExportStart } from '../audit-export';
import { Panel, ReadFeedback, useAdminRead } from '../components';
import { CompanyAgentsPage } from '../company-agents';
import { AgentResourcesPage } from '../agent-resources/agent-resource-route';
import { CompanyEvaluation, CompanyEvaluationEntry } from '../enterprise/agent-evaluation';
import { CostPage } from '../enterprise/costs';
import { AuditSearchPage, DiagnosticsPage } from '../enterprise/diagnostics';
import type { EnterpriseResources } from '../enterprise/model';
import { OverviewPage } from '../enterprise/overview';
import { releaseTargetEnabled } from '../enterprise/release-api';
import { TransferInbox } from '../projects/transfer-inbox';
import { ReleaseInboxPage, ReleaseInboxSummary } from '../enterprise/release-inbox';
import { AuditRevision, canReadAgentLifecycle, GovernedCatalog } from '../enterprise/releases';
import { gatewayEnterprise, useAccessRecovery, useScopedClient } from '../enterprise/scoped-client';
import { WorkflowPage } from '../enterprise/workflows';
import { EventDeliveriesPage, EventSubscriptionsPage } from '../event-subscriptions';
import { GovernanceSettingsPage } from '../governance-settings';
import { KeyLeakReportPage } from '../keys/key-leak-report';
import { WorkspaceKeys } from '../keys/keys';
import { KeyRequestsPage } from '../keys/key-requests';
import { KeyReviewsPage } from '../keys/key-reviews';
import { NodesPage, ProjectNodeAvailability } from '../nodes';
import { ProjectPage, ProjectsPage } from '../projects/projects';
import { RegistrationCenter } from '../registrations/center';
import { ProvidersPage } from '../providers/providers';
import { loginReturn, projectHref, useRoute } from '../routes';
import type { AdminPage, AdminRoute } from '../routes';
import { RudyEntry, rudyDiagnosisAction, rudyScopeAllowed } from '../rudy/rudy-context';
import { RudyGatewayPage } from '../rudy/rudy-gateway';
import { RudyHandoffRoute } from '../rudy/rudy-handoff';
import { RudyAssistant } from '../rudy/rudy-model-diagnosis';
import { canWriteGovernanceSettings, entryHref, homeHref, pageAllowed, platformPage, resourceLibraryAccess } from './workbench-access';
import type { WorkbenchWorkspace } from './workbench-auth';
import { anyWorkbenchAction, authorizationKey, coversScope, isSuperadmin, workbenchAction, workbenchRoles } from './workbench-auth';
import { publicationAPI } from './workbench-api';
import { IdentityPage } from './workbench-identity';
import { adminNavigation, WorkbenchShell } from './workbench-shell';

type Props = {
  connection: AdminConnection;
  session: AdminSession;
  onLogout: () => Promise<void>;
  resources?: EnterpriseResources;
  mode?: string;
  fixtureControls?: ReactNode;
};

export function WorkbenchConsole(props: Props) {
  const { session, mode } = props;
  const effective = useMemo(() => effectiveSession(session), [session]);
  return <SessionConsole {...props} key={JSON.stringify([mode, authorizationKey(effective)])} session={effective} />;
}

function effectiveSession(session: AdminSession) {
  const assignments = session.assignments.filter(item => !item.revoked_at);
  const workspaces = session.workspaces.flatMap(workspace => {
    const workspace_id = workspace.id;
    const project_ids = workspace.project_ids.filter(project_id =>
      assignments.some(item => coversScope(item, { workspace_id, project_id })));
    return project_ids.length || assignments.some(item => coversScope(item, { workspace_id }))
      ? [{ id: workspace_id, project_ids }] : [];
  });
  return { ...session, assignments, workspaces };
}

function SessionConsole({ connection, session, onLogout, resources, mode, fixtureControls }: Props) {
  const route = useRoute();
  const address = window.location.hash;
  const [failed, setFailed] = useState<string>();
  const onAccessLost = useCallback(() => setFailed(address), [address]);
  if (failed !== undefined && failed !== address) setFailed(undefined);
  const accessLost = failed === address;
  const scope = route.scope;
  const selected = session.workspaces.find(workspace => workspace.id === scope.workspace_id);
  const globalAdministrator = isSuperadmin(session) || workbenchAction(session, 'roles.assign');
  const validScope = !scope.workspace_id || Boolean(
    selected && (!scope.project_id || selected.project_ids.includes(scope.project_id)),
  );

  const allowed = (page: AdminPage, target: AdminScope, current = false) =>
    pageAllowed(page, session, target, current ? route.id : '', current ? route.detail : '', current);

  const entry = homeHref(session, validScope ? scope : {});
  const creatingProvider = route.page === 'providers' && route.query.has('create');
  const pageAuthorized = !route.notFound && validScope && allowed(route.page, scope, true) &&
    (!creatingProvider || workbenchAction(session, 'provider.settings.write'));
  const canOpen = pageAuthorized && !accessLost;
  const currentScope = canOpen ? scope : {};
  const [previous, setPrevious] = useState<{ href: string; scope: AdminScope }>();
  const origin = canOpen && scope.workspace_id ? loginReturn(route) : '';
  useEffect(() => {
    if (origin) setPrevious({ href: origin, scope: { workspace_id: scope.workspace_id, project_id: scope.project_id } });
    else if (!canOpen) setPrevious(undefined);
  }, [origin, canOpen, scope.workspace_id, scope.project_id]);
  const back = previous && session.workspaces.some(item => item.id === previous.scope.workspace_id &&
    (!previous.scope.project_id || item.project_ids.includes(previous.scope.project_id))) ? previous.href : undefined;
  const roles = [...new Set(session.assignments.filter(item =>
    !currentScope.workspace_id || coversScope(item, currentScope)).map(assignment => workbenchRoles[assignment.role] ?? assignment.role))];
  const scopeKey = JSON.stringify([route.page, scope.workspace_id, scope.project_id]);
  const visibleWorkspaces = session.workspaces;
  const preferenceKey = session.actor.id ? 'corgi:favorites:' + JSON.stringify([
    window.location.pathname, mode, session.actor.kind, session.actor.id,
  ]) : undefined;
  function switchScope(next: AdminScope) {
    const keepPage = canOpen && !platformPage(route.page, next) && route.page !== 'scope' &&
      !(route.page === 'providers' && next.project_id) && allowed(route.page, next);
    window.location.hash = keepPage ? entryHref(route.page, next) : homeHref(session, next);
  }

  const scopePicker = <div className="enterprise-picker">
    <Field label="目前 Workspace">{control => <select {...control} value={canOpen ? scope.workspace_id ?? '' : ''}
      onChange={event => {
        const workspace = visibleWorkspaces.find(item => item.id === event.currentTarget.value);
        const next: AdminScope = workspace ? { workspace_id: workspace.id } : {};
        switchScope(next);
      }}>
      <option value="">選擇 Workspace</option>
      {visibleWorkspaces.map(workspace => <option value={workspace.id} key={workspace.id}>{workspace.id}</option>)}
    </select>}</Field>
    {selected?.project_ids.length && canOpen ? <Field label="目前 Project">{control => <select {...control} value={scope.project_id ?? ''}
      onChange={event => {
        const next: AdminScope = {
          workspace_id: scope.workspace_id,
          project_id: event.currentTarget.value || undefined,
        };
        switchScope(next);
      }}>
      <option value="">Workspace 全部 Project</option>
      {selected.project_ids.map(id => <option value={id} key={id}>{id}</option>)}
    </select>}</Field> : null}
  </div>;

  const location = canOpen && route.page === 'event-subscriptions' && route.detail === 'deliveries' ? '投遞紀錄'
    : canOpen && route.page === 'projects' && route.detail === 'rehearsal' ? '調度演練'
      : undefined;

  const shell = <WorkbenchShell page={canOpen ? route.page : 'scope'} home={entry} location={location}
    canNavigate={page => allowed(page, currentScope)}
    href={page => entryHref(page, currentScope)}
    workspace={canOpen ? scope.workspace_id : undefined}
    project={canOpen ? scope.project_id : undefined}
    preferenceKey={preferenceKey} deployment={mode} controls={fixtureControls}
    scopePicker={scopePicker} roles={roles.join('、') || '無有效授權'} actor={session.actor?.id} onLogout={onLogout}
    topbarAction={<RudyEntry global />}>
    {canOpen && back && !scope.workspace_id && platformPage(route.page, scope)
      ? <a href={back}>返回原工作區或專案頁面</a> : null}
    {route.isEntry ? <EntryRedirect target={entry} /> : accessLost && pageAuthorized ? <Notice message="找不到或無權存取。"
      retry={() => setFailed(undefined)} retryLabel="重新檢查存取權" /> : !canOpen ? <>
      <PageHeader title="目前無法存取這個頁面" />
      <Notice message="找不到或無權存取。請選擇已授權的範圍，或聯絡平台管理者確認權限。" />
      <p><a href={entry}>返回授權首頁</a></p>
    </> : route.page === 'scope' ? <ScopeHome workspaces={session.workspaces} href={target => homeHref(session, target)} /> :
      <ScopedWorkbenchContent key={scopeKey} connection={connection} session={session} route={route} scope={scope}
        injectedResources={resources} globalAdministrator={globalAdministrator} onAccessLost={onAccessLost}
        canReadTasks={allowed('tasks', scope)} canReadCosts={allowed('costs', scope)} />}
    {canOpen && route.page === 'scope' ? <RudyHandoffRoute request={connection.request} query={route.query} onAccessLost={onAccessLost} /> : null}
  </WorkbenchShell>;

  if (!canOpen || !anyWorkbenchAction(session, rudyDiagnosisAction) || (scope.workspace_id && !rudyScopeAllowed(session, scope))) return shell;
  const canDiagnose = (target: AdminScope) => rudyScopeAllowed(session, target);
  const diagnosisWorkspaces = visibleWorkspaces.map(item => ({
    ...item, project_ids: item.project_ids.filter(id => canDiagnose({ workspace_id: item.id, project_id: id })),
  })).filter(item => item.project_ids.length || canDiagnose({ workspace_id: item.id }));
  const source = canOpen && route.id ? route.page === 'providers' ? { providerId: route.id }
    : route.page === 'tasks' ? { taskId: route.id } : undefined : undefined;
  const pageName = location ?? (canOpen ? adminNavigation.flatMap(group => group.pages).find(([page]) => page === route.page)?.[1] : undefined);
  return <RudyAssistant request={connection.request} workspaces={diagnosisWorkspaces} scope={canOpen ? scope : {}}
    tools={{ preview: Boolean(fixtureControls), session: fixtureControls ? undefined : session,
      links: adminNavigation.flatMap(group => group.pages).filter(([id]) => allowed(id, scope))
        .map(([id, label]) => ({ id, label, href: entryHref(id, scope) })),
      createWorkspace: workbenchAction(session, 'workspace.write') ? connection.createWorkspace : undefined }}
    address={JSON.stringify([address, scope.workspace_id, scope.project_id])} available={canOpen} canDiagnose={canDiagnose} page={pageName ?? '授權範圍'} pageId={canOpen ? route.page : 'scope'} source={source}
    allowGlobalChat={canDiagnose({})}
    canUseHistory={session.actor?.kind === 'human'}
    canReadTasks={target => isSuperadmin(session) || workbenchAction(session, 'settings.read', target)}>{shell}</RudyAssistant>;
}

function EntryRedirect({ target }: { target: string }) {
  useEffect(() => {
    if (window.location.hash !== target) window.location.replace(target);
  }, [target]);
  return <Loading text="正在開啟管理台…" />;
}

function ScopeHome({ workspaces, href }: { workspaces: readonly WorkbenchWorkspace[]; href: (scope: AdminScope) => string }) {
  return <>
    <PageHeader title="選擇授權範圍" />
    <Panel title="可用 Workspace" flush>
      {workspaces.length ? <DataTable caption="已授權 Workspace">
        <thead><tr><th scope="col">Workspace</th><th scope="col">Project</th></tr></thead>
        <tbody>{workspaces.map(workspace => <tr key={workspace.id}>
          <th scope="row"><a href={href({ workspace_id: workspace.id })}>{workspace.id}</a></th>
          <td>{workspace.project_ids.map(project => <a key={project} className="admin-subline" href={href({
            workspace_id: workspace.id, project_id: project,
          })}>{project}</a>)}</td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="目前沒有已授權的 Workspace" heading="h3" />}
    </Panel>
  </>;
}

function ScopedWorkbenchContent({ connection, session, route, scope, injectedResources, globalAdministrator,
  onAccessLost, canReadTasks, canReadCosts }: {
  connection: AdminConnection; session: AdminSession; route: AdminRoute; scope: AdminScope;
  injectedResources?: EnterpriseResources; globalAdministrator: boolean; onAccessLost: () => void;
  canReadTasks: boolean; canReadCosts: boolean;
}) {
  const { client, request } = useScopedClient(connection);
  const resources = useMemo(() => injectedResources ?? gatewayEnterprise(client, request), [injectedResources, client, request]);
  const canCompare = globalAdministrator || workbenchAction(session, 'settings.read', scope);
  const { workspace_id: workspaceID, project_id: projectID } = scope;
  const projectScope = useMemo(() => workspaceID && projectID
    ? { workspace_id: workspaceID, project_id: projectID } : undefined, [workspaceID, projectID]);

  switch (route.page) {
    case 'key-leak-report': return <KeyLeakReportPage client={client} />;
    case 'transfers':
      return workspaceID && <TransferInbox workspace={workspaceID} request={request} session={session}
        focus={route.query.get('focus')} onAccessLost={onAccessLost} />;
    case 'registrations':
      return projectScope && <RegistrationCenter request={request} scope={projectScope} session={session}
        id={route.id} onAccessLost={onAccessLost} />;
    case 'api-keys': return <WorkspaceKeys key={JSON.stringify(scope)} client={client} scope={scope} session={session} />;
    case 'key-requests': return <KeyRequestsPage client={client} route={route} session={session} />;
    case 'key-reviews': return <KeyReviewsPage request={request} session={session} scope={scope} onAccessLost={onAccessLost} />;
    case 'governance-settings': return <GovernanceSettingsPage client={client} editable={canWriteGovernanceSettings(session)} />;
    case 'event-subscriptions':
      return route.detail === 'deliveries' ? <EventDeliveriesPage key={route.id} client={client} id={route.id} />
        : <EventSubscriptionsPage key={route.id} client={client} initialID={route.id} />;
    case 'projects':
      if (route.id) {
        if (!projectScope) return <Notice message="Project 頁面必須同時指定 Workspace 與 Project。" />;
        return <ProjectPage client={client} resources={resources} route={route}
          scope={projectScope} session={session} onAccessLost={onAccessLost} />;
      }
      return <ProjectsPage client={client} session={session} scope={scope} />;
    case 'company-agents':
      return <CatalogContent resources={resources} client={client} route={route} session={session} onAccessLost={onAccessLost} />;
    case 'agent-resources': {
      const access = resourceLibraryAccess(session);
      return access ? <AgentResourcesPage request={request} access={access} session={session} />
        : <Notice message="目前無法存取 Harness 與 Skill 資源庫。" />;
    }
    case 'release-inbox':
      return <ReleaseInboxPage read={resources.releaseInbox} route={route} scope={scope} onAccessLost={onAccessLost} />;
    case 'rudy': return <RudyGatewayPage request={request} workID={route.id}
      actorID={session.actor?.kind === 'human' ? session.actor.id : undefined}
      canConfigureGateway={globalAdministrator || workbenchAction(session, 'provider.settings.write')}
      canCreateWorkspace={globalAdministrator || workbenchAction(session, 'workspace.write')}
      workspaces={session.workspaces} />;
    case 'providers': return <ProvidersPage client={client} session={session} id={route.id} detail={route.detail} scope={scope}
      creating={route.query.has('create')}
      canReadCatalog={globalAdministrator || anyWorkbenchAction(session, 'provider.read')}
      canConfigure={globalAdministrator || workbenchAction(session, 'provider.settings.write')}
      canGrant={Boolean(scope.workspace_id && (globalAdministrator || workbenchAction(session, 'provider.grant.write', scope)))} />;
    case 'access': return <IdentityPage request={request} projection={session} scope={scope}
      canAssign={globalAdministrator} canRevokeSessions={globalAdministrator || workbenchAction(session, 'session.revoke')} />;
    case 'overview': return <OverviewPage request={injectedResources ? undefined : request} resources={resources} route={route} scope={scope} session={session} onAccessLost={onAccessLost} />;
    case 'costs': {
      const canEditBudget = Boolean(scope.workspace_id && scope.project_id) &&
        (globalAdministrator || workbenchAction(session, 'budget.write', scope));
      const taskBudget = workspaceID && !projectID && !injectedResources && workbenchAction(session, 'cost.read', { workspace_id: workspaceID })
        ? { request, canWrite: workbenchAction(session, 'budget.write', { workspace_id: workspaceID }) } : undefined;
      return <CostPage taskBudget={taskBudget} read={resources.costs!} route={route} scope={scope} onAccessLost={onAccessLost}
        canOpenTask={canReadTasks} budgetRequest={canEditBudget ? request : undefined} />;
    }
    case 'tasks': return route.detail === 'agent-configuration' && !canCompare ? <Notice message="目前無法存取任務配置比對。" />
      : <DiagnosticsPage resources={resources} route={route} scope={scope} session={session} onAccessLost={onAccessLost}
        canCompare={canCompare} canReadCosts={canReadCosts} />;
    case 'workflows': return <>
      {!injectedResources && !route.id && scope.workspace_id && scope.project_id && session.actor.kind === 'human' &&
        workbenchAction(session, 'agent.write', scope) ? <a className="button"
          href={projectHref({ workspace_id: scope.workspace_id, project_id: scope.project_id }, 'designer')}>流程設計器</a> : null}
      <WorkflowPage reads={resources.workflows!} id={route.id} query={route.query} scope={scope} onAccessLost={onAccessLost} />
    </>;
    case 'nodes':
      return scope.project_id && scope.workspace_id
        ? <ProjectNodeAvailability request={request} scope={scope} />
        : <NodesPage client={client} />;
    case 'audit': {
      if (route.detail === 'export' && route.id) return <AuditExportPage request={request} id={route.id} back={route.query.get('return_to') ?? undefined} />;
      if (route.detail === 'revision' && resources.governance) {
        return <AuditRevision governance={resources.governance}
          target={{ workspace_id: scope.workspace_id, project_id: scope.project_id, agent_id: route.id }}
          revision={Number(route.query.get('revision'))}
          linked={route.query.has('linked')} session={session} onAccessLost={onAccessLost} />;
      }
      const canExport = workbenchAction(session, 'audit.export', scope) || isSuperadmin(session);
      return <AuditSearchPage audit={resources.audit!} route={route} scope={scope} session={session} onAccessLost={onAccessLost}
        exportControls={canExport ? (filters, keyword) => <AuditExportStart request={request} scope={scope}
          filters={filters} keyword={keyword} /> : undefined} />;
    }
    default: return <Notice message="找不到這個管理頁面。" />;
  }
}

function CatalogContent({ resources, client, route, session, onAccessLost }: {
  resources: EnterpriseResources; client?: AdminClient; route: AdminRoute;
  session: AdminSession; onAccessLost: () => void;
}) {
  const publication = useMemo(() => client && publicationAPI(client.request), [client]);
  const inspect = useCallback((signal: AbortSignal) => resources.releaseEnabled!(undefined, signal), [resources]);
  const checkRelease = useCallback((id: string, signal: AbortSignal) => releaseTargetEnabled(
    resources.governance!, { agent_id: id }, signal), [resources]);
  const mode = useAdminRead(inspect, undefined, Boolean(resources.releaseEnabled));
  const denied = useAccessRecovery(mode.failure, onAccessLost);
  if (denied) return null;
  if (route.id && route.detail === 'evaluation' && publication) {
    return <CompanyEvaluation key={route.id} agent={route.id} api={resources.evaluation} governance={publication}
      session={session} />;
  }
  if (resources.releaseEnabled && mode.data === undefined) return <ReadFeedback resource={mode} label="發布治理設定" />;
  const summary = resources.releaseInbox && !route.id && !route.agentId
    ? <ReleaseInboxSummary read={resources.releaseInbox} onAccessLost={onAccessLost} /> : undefined;
  const lifecycleRead = canReadAgentLifecycle(session);
  if ((mode.data !== false || route.id || lifecycleRead) && resources.governance && resources.companyAgents) {
    return <GovernedCatalog client={client} catalog={resources.companyAgents} detail={resources.companyAgent} governance={resources.governance} route={route}
      session={session} lifecycleFixtures={resources.lifecycleFixtures} summary={summary} showTaskHistory={Boolean(resources.taskAgentConfiguration)} onAccessLost={onAccessLost} />;
  }
  return client ? <CompanyAgentsPage client={client} checkRelease={resources.governance ? checkRelease : undefined}
    selectedId={route.agentId} summary={summary} showTaskHistory={Boolean(resources.taskAgentConfiguration)} onAccessLost={onAccessLost}
    evaluation={resources.evaluation ? agent => <CompanyEvaluationEntry agent={agent} session={session} /> : undefined} /> : null;
}
