import { ProjectListLink } from '../project-list-link';
import { ListSearch } from '../list-search';
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Loading, Notice, PageHeader } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, AdminConnection, AdminRequest, AdminScope, LoginRole } from '../api';
import { AgentResourcesPage } from '../agent-resource-route';
import { resourceLibraryAccess } from '../agent-resources-api';
import { NavIcon } from '../brand';
import { CompanyAgentsPage } from '../company-agents';
import { AuditExportPage, AuditExportStart } from '../audit-export';
import { EventDeliveriesPage, EventSubscriptionsPage } from '../event-subscriptions';
import { KeyLeakReportPage } from '../key-leak-report';
import { KeyRequestsPage } from '../key-requests';
import { KeyReviewsPage } from '../key-reviews';
import { canWriteGovernanceSettings, GovernanceSettingsPage } from '../governance-settings';
import { CompanyEvaluation, CompanyEvaluationEntry } from './agent-evaluation';
import { isIdentifier, Panel, ReadFeedback, useAdminRead } from '../components';
import { NodesPage } from '../nodes';
import { ProjectKeys } from '../keys';
import { ProjectModels } from '../models';
import { AuditPage, TasksPage } from '../operations';
import { ProjectAgents, WorkspaceAgentSection } from '../project-agents';
import { ProjectPage, ProjectPageHeader, ProjectResourceLibrary, ProjectsPage } from '../projects';
import { adminHref, agentResourcesHref, projectHref, scopeQuery, useRoute } from '../routes';
import type { AdminRoute } from '../routes';
import { v1EntryHref as entryHref, v1Home, v1PageAllowed as pageAllowed, v1Roles } from '../workbench-access';
import { adminNavigation, WorkbenchShell } from '../workbench-shell';
import { workbenchAction, workbenchGlobalAdmin, anyWorkbenchAction, workbenchScopesForLegacy } from '../workbench-auth';
import { CostPage } from './costs';
import { AuditSearchPage, DiagnosticsPage } from './diagnostics';
import { auditRoles, canList, hasGrant, hasSessionGrant, managementRoles, platformRoles, roleLabels, sessionKey } from './model';
import type { EnterpriseResources, ProjectOption, ScopedSession, ScopeWorkspace } from './model';
import { OverviewPage } from './overview';
import { overviewScopeFilters } from './overview-links';
import { releaseTargetEnabled } from './release-api';
import { ReleaseInboxPage, ReleaseInboxSummary } from './release-inbox';
import { AuditRevision, GovernedCatalog } from './releases';
import { gatewayEnterprise, useAccessRecovery, useScopedClient } from './scoped-client';
import { WorkflowPage } from './workflows';

const WorkbenchConsole = lazy(() => import('../workbench-console').then(module => ({ default: module.WorkbenchConsole })));

function AccessFallback({ children }: { children?: string }) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  return <>
    <h1 ref={heading} tabIndex={-1}>選擇授權範圍</h1>
    {children ? <Notice message={children} /> : null}
  </>;
}

interface ConsoleProps {
  session: ScopedSession;
  resources: EnterpriseResources;
  connection?: AdminConnection;
  legacyRole?: LoginRole;
  onLogout: () => Promise<void>;
  mode?: string;
  fixtureControls?: React.ReactNode;
}

export function GatewayConsole({ session, connection, legacyRole, onLogout }: {
  session: ScopedSession; connection: AdminConnection; legacyRole?: LoginRole; onLogout: () => Promise<void>;
}) {
  const [resources] = useState(() => gatewayEnterprise(connection, connection.request));
  if (session.workbench && (session.workbench.assignments.length > 0 || workbenchGlobalAdmin(session))) {
    return <Suspense fallback={<Loading text="正在開啟專案工作台…" />}>
      <WorkbenchConsole key={sessionKey(session)} session={{ ...session, workbench: session.workbench }}
        connection={connection} onLogout={onLogout} legacyContent={workbenchLegacyContent} />
    </Suspense>;
  }
  return <EnterpriseConsole key={sessionKey(session)} session={session} resources={resources} connection={connection}
    legacyRole={legacyRole} onLogout={onLogout} />;
}

export function EnterpriseConsole({ session, resources, connection, legacyRole, onLogout, mode, fixtureControls }: ConsoleProps) {
  const route = useRoute();
  const connected = Boolean(connection);
  const pathProject = route.page === 'projects' ? route.id : '';
  const requestedProject = pathProject || route.scope.project_id;
  const readProjects = useCallback((signal: AbortSignal) => resources.projects(signal), [resources, requestedProject]);
  const projects = useAdminRead(readProjects, undefined, session.grants.length > 0);
  const companyLibrary = route.page === 'agent-resources';
  const projectLibrary = route.page === 'projects' && route.detail === 'agent-resources';
  const inLibrary = companyLibrary || projectLibrary;
  const companyOnly = companyLibrary || route.page === 'company-agents' || route.page === 'nodes' ||
    route.page === 'event-subscriptions' || route.page === 'key-leak-report';
  const aggregatePage = route.page === 'overview' || route.page === 'release-inbox';
  const inferProject = !legacyRole && !route.query.has('all') && route.page !== 'projects' && !aggregatePage;
  const project = companyOnly ? undefined : requestedProject || (inferProject && projects.data?.length === 1 ? projects.data[0].id : undefined);
  const workspace = companyOnly ? undefined : route.scope.workspace_id;
  const scope = { project_id: project, workspace_id: workspace };
  const invalidScope = Boolean(route.scope.workspace_id && (!requestedProject || companyOnly) ||
    (pathProject && route.scope.project_id && pathProject !== route.scope.project_id) ||
    (companyLibrary && requestedProject) || (projectLibrary && (!isIdentifier(pathProject) || workspace)) ||
    (project && !canList(session.grants, v1Roles, scope)));
  const invalidPage = route.notFound || !pageAllowed(route.page, session, scope, connected, legacyRole) ||
    projectLibrary && (!connected || !resourceLibraryAccess(session.grants, project)) ||
    route.page === 'tasks' && route.detail === 'agent-configuration' && !canList(session.grants, managementRoles, scope);
  const missingProject = Boolean(project && projects.data && !projects.data.some(item => item.id === project));
  const readWorkspaces = useCallback((signal: AbortSignal) => resources.workspaces(project!, signal), [resources, project, workspace]);
  const workspaces = useAdminRead(readWorkspaces, undefined,
    Boolean(project && !inLibrary && !route.isEntry && !invalidScope && !invalidPage && !missingProject));
  const missingWorkspace = Boolean(workspace && workspaces.data && !workspaces.data.some(item => item.id === workspace));
  const [accessMessage, setAccessMessage] = useState('');
  const recover = useCallback(() => {
    setAccessMessage('目前無法存取這個頁面。請從已授權的 Project 或 Workspace 重新選擇。');
    const fallback = adminHref(legacyRole ? 'projects' : 'scope');
    if (window.location.hash !== fallback) window.location.replace(fallback);
  }, [legacyRole]);
  const projectFault = useAccessRecovery(projects.failure, recover);
  const workspaceFault = useAccessRecovery(workspaces.failure, recover);
  const inaccessible = invalidScope || invalidPage || missingProject || missingWorkspace || projectFault || workspaceFault;
  const entry = v1Home(session, {}, legacyRole);
  useEffect(() => {
    if (route.isEntry) window.location.replace(entry);
    else if (invalidScope || invalidPage || missingProject || missingWorkspace) recover();
  }, [route.isEntry, entry, invalidScope, invalidPage, missingProject, missingWorkspace, recover]);

  const visibleRoles = v1Roles.filter(role => session.grants.some(grant => grant.role === role));
  const needsScope = inaccessible || route.page === 'scope';
  const waitingForProject = !companyOnly && !projects.data && Boolean(project || inferProject);
  const waitingForWorkspace = Boolean(workspace && !workspaces.data);
  const waitingForScope = waitingForProject || waitingForWorkspace;

  function changeScope(next: AdminScope) {
    setAccessMessage('');
    if (inLibrary) {
      window.location.hash = next.project_id || resourceLibraryAccess(session.grants)
        ? agentResourcesHref(next.project_id) : adminHref('projects', { query: { all: '1' } });
      return;
    }
    const current = route.page;
    const nextPage = companyOnly ? 'projects' : current;
    const page = pageAllowed(nextPage, session, next, connected, legacyRole) ? nextPage : 'scope';
    if (page === 'projects' && next.project_id) {
      window.location.hash = current === 'projects' && route.detail === 'agents' && canList(session.grants, managementRoles, next)
        ? projectHref(next.project_id, 'agents', next.workspace_id) : entryHref(page, next, session, connected);
      return;
    }
    if (page === 'overview') {
      window.location.hash = adminHref(page, { query: { ...scopeQuery(next), ...overviewScopeFilters(route.query) } });
      return;
    }
    const view = page === 'costs' && current === page && route.query.get('view') === 'budgets' ? 'budgets' : undefined;
    const period = page === current && (page === 'audit' || page === 'costs')
      ? { from: route.query.get('from') ?? undefined, before: route.query.get('before') ?? undefined } : {};
    window.location.hash = adminHref(page, { query: { ...scopeQuery(next), ...period, view, all: next.project_id ? undefined : '1' } });
  }

  const headerScope: AdminScope = inaccessible ? {} : scope;
  const projectOptions = (projects.data ?? []).filter(item => inLibrary
    ? resourceLibraryAccess(session.grants, item.id)
    : !aggregatePage || canList(session.grants, managementRoles, { project_id: item.id }));
  const workspaceOptions = (workspaces.data ?? []).filter(item =>
    !aggregatePage || canList(session.grants, managementRoles, { project_id: project, workspace_id: item.id }));
  const projectName = projectOptions.find(item => item.id === headerScope.project_id)?.name;
  const workspaceName = workspaceOptions.find(item => item.id === headerScope.workspace_id)?.name;
  const grantScopeKey = JSON.stringify([scope.project_id, scope.workspace_id]);
  return <WorkbenchShell page={needsScope ? 'scope' : route.page} home={v1Home(session, headerScope, legacyRole)}
    canNavigate={page => pageAllowed(page, session, headerScope, connected, legacyRole)}
    href={page => legacyRole && page === 'projects' ? adminHref('projects') : entryHref(page, headerScope, session, connected)}
    workspace={workspaceName} project={projectName}
    location={!needsScope && route.page === 'event-subscriptions' && route.detail === 'deliveries' ? '投遞紀錄'
      : !needsScope && route.page === 'overview' && projectName ? '專案工作台' : undefined}
    roles={visibleRoles.map(role => roleLabels[role]).join('、') || '無有效授權'}
    actor={session.actor?.kind === 'human' ? session.actor.id : undefined} deployment={mode} onLogout={onLogout}
    controls={fixtureControls ? <div className="admin-demo"><strong>示範資料</strong>{fixtureControls}</div> : undefined}
    scopePicker={<ScopePicker scope={headerScope} projects={projectOptions} workspaces={inaccessible ? [] : workspaceOptions}
      workspaceLoading={workspaces.loading} onChange={changeScope} projectWide={inLibrary && !inaccessible}
      companyOption={inLibrary && Boolean(resourceLibraryAccess(session.grants))} />}>
    {projects.error && !projectFault ? <ReadFeedback resource={projects} label="授權 Project" /> : null}
    {workspaces.error && !workspaceFault ? <ReadFeedback resource={workspaces} label="授權 Workspace" /> : null}
    {!needsScope && legacyRole && route.page === 'projects' && !project && accessMessage ? <Notice message={accessMessage} /> : null}
    {route.isEntry ? <Loading text="正在開啟管理台…" /> : null}
    {!route.isEntry && needsScope ? <AccessFallback>{accessMessage || (inaccessible ? '目前無法存取這個頁面。' : undefined)}</AccessFallback> : null}
    {!route.isEntry && needsScope && !inaccessible ? <PanelLinks session={session} scope={scope} connected={connected} legacyRole={legacyRole} /> : null}
    {!needsScope && (waitingForProject && projects.loading || waitingForWorkspace && workspaces.loading)
      ? <Loading text="正在載入授權範圍…" /> : null}
    {!needsScope && !waitingForScope ? <div className="enterprise-page" key={grantScopeKey}>
      {connection ? <ConnectedContent connection={connection} route={route} scope={scope} session={session} onAccessLost={recover}
        projectName={projectName} legacyRole={legacyRole} />
        : <EnterpriseContent resources={resources} route={route} scope={scope} session={session} onAccessLost={recover} />}
    </div> : null}
  </WorkbenchShell>;
}

function PanelLinks({ scope, session, connected, legacyRole }: {
  scope: AdminScope; session: ScopedSession; connected: boolean; legacyRole?: LoginRole;
}) {
  const pages = adminNavigation.flatMap(group => group.pages).filter(([page]) => pageAllowed(page, session, scope, connected, legacyRole));
  const assignments = canList(session.grants, managementRoles, scope) ? scope.project_id : undefined;
  return pages.length ? <Panel title="可用功能" flush><ul className="enterprise-entry-links">
    {pages.map(([page, label]) => <li key={page}><a href={page === 'projects' && assignments
      ? projectHref(assignments, 'agents', scope.workspace_id) : entryHref(page, scope, session, connected)}>
      <NavIcon name={page} />前往{page === 'projects' && assignments ? ' Agent 分配' : label}</a></li>)}
  </ul></Panel> : <EmptyState title={session.grants.length ? '此範圍沒有可用入口' : '目前沒有授權範圍'}
    text={session.grants.length ? '請選擇其他已授權的範圍。' : '請聯絡平台管理者確認權限。'} />;
}

function ScopePicker({ scope, projects, workspaces, workspaceLoading, onChange, projectWide, companyOption }: {
  scope: AdminScope; projects: ProjectOption[]; workspaces: ScopeWorkspace[];
  workspaceLoading: boolean; onChange: (scope: AdminScope) => void;
  projectWide: boolean; companyOption: boolean;
}) {
  const projectId = scope.project_id ?? '';
  const workspaceId = scope.workspace_id ?? '';
  return <div className="enterprise-picker">
    <Field label={projectWide ? '目前範圍' : '目前 Project'}>{control => <select {...control} name="project_id" disabled={!projects.length && !projectId}
      value={projectId} onChange={event => onChange({ project_id: event.target.value || undefined })}>
      <option value="">{companyOption ? '公司' : '全部'}</option>
      {projectId && !projects.some(project => project.id === projectId) ? <option value={projectId}>{projectId}</option> : null}
      {projects.map(project => <option key={project.id} value={project.id}>
        {project.name === project.id ? project.name : `${project.name} · ${project.id}`}
      </option>)}
    </select>}</Field>
    {!projectWide ? <Field label="目前 Workspace">{control => <select {...control} name="workspace_id" disabled={!projectId || workspaceLoading}
      value={workspaceId}
      onChange={event => onChange({ project_id: projectId, workspace_id: event.target.value || undefined })}>
      <option value="">全部</option>
      {workspaceId && !workspaces.some(workspace => workspace.id === workspaceId) ? <option value={workspaceId}>{workspaceId}</option> : null}
      {workspaces.map(workspace => <option key={workspace.id} value={workspace.id}>
        {workspace.name === workspace.id ? workspace.name : `${workspace.name} · ${workspace.id}`}
      </option>)}
    </select>}</Field> : null}
  </div>;
}

interface ContentProps {
  route: AdminRoute;
  scope: AdminScope;
  session: ScopedSession;
  legacyRole?: LoginRole;
  projectName?: string;
  onAccessLost: () => void;
}

function ConnectedContent({ connection, ...props }: ContentProps & { connection: AdminConnection }) {
  const { client, request } = useScopedClient(connection);
  const [resources] = useState(() => gatewayEnterprise(client, request));
  return <EnterpriseContent {...props} client={client} request={request} resources={resources} />;
}

function EnterpriseContent({ client, request, resources, route, scope, session, projectName, legacyRole, onAccessLost, globalAdministrator }: ContentProps & {
  client?: AdminClient; request?: AdminRequest; resources: EnterpriseResources; globalAdministrator?: boolean;
}) {
  const { project_id: project, workspace_id: workspace } = scope;
  const projectScope = { project_id: project };
  const fullProject = globalAdministrator || hasGrant(session.grants, managementRoles, projectScope);
  const platformAdmin = Boolean(globalAdministrator || hasGrant(session.grants, platformRoles, projectScope));
  const library = request ? globalAdministrator ? 'manage' : resourceLibraryAccess(session.grants, project) : undefined;
  const openingLibrary = route.page === 'projects' && route.detail === 'agent-resources';
  const deniedProjectTab = route.page === 'projects' && project && (openingLibrary ? !library :
    !globalAdministrator && !canList(session.grants, managementRoles, scope) || route.detail && route.detail !== 'agents' &&
    (!fullProject || route.detail === 'models' && !platformAdmin));
  const denied = useAccessRecovery(deniedProjectTab ? new AdminError(403) : undefined, onAccessLost);
  if (denied) return null;
  if (route.page === 'key-leak-report' && client) return <KeyLeakReportPage client={client} />;
  if (route.page === 'key-requests' && client) return <KeyRequestsPage client={client} route={route} session={session} />;
  if (route.page === 'key-reviews' && request) return <KeyReviewsPage request={request} session={session} legacy={scope} onAccessLost={onAccessLost} />;
  if (route.page === 'governance-settings' && client) {
    return <GovernanceSettingsPage client={client} editable={canWriteGovernanceSettings(session)} />;
  }
  if (route.page === 'event-subscriptions' && client) {
    return route.detail === 'deliveries' ? <EventDeliveriesPage key={route.id} client={client} id={route.id} />
      : <EventSubscriptionsPage key={route.id} client={client} initialID={route.id} />;
  }
  if (route.page === 'overview') return <OverviewPage resources={resources} route={route} scope={scope} session={session}
    onAccessLost={onAccessLost} />;
  if (route.page === 'release-inbox') return <ReleaseInboxPage read={resources.releaseInbox} route={route} scope={scope}
    onAccessLost={onAccessLost} />;
  if (route.page === 'costs') return resources.costs
    ? <CostPage read={resources.costs} route={route} scope={scope} onAccessLost={onAccessLost} />
    : <EmptyState title="目前無成本資料" />;
  if (route.page === 'tasks') return legacyRole && client
    ? <TasksPage client={client} id={route.id} scope={scope} onAccessLost={onAccessLost} />
    : <DiagnosticsPage resources={resources} route={route} scope={scope} session={session} onAccessLost={onAccessLost} />;
  if (route.page === 'workflows') return resources.workflows
    ? <WorkflowPage reads={resources.workflows} id={route.id} query={route.query} scope={scope} onAccessLost={onAccessLost} />
    : <EmptyState title="目前沒有工作流資料" />;
  if (route.page === 'audit') {
    const canExport = hasGrant(session.grants, auditRoles, scope, 'audit.export');
    if (route.detail === 'export' && route.id && request) return session.grants.some(grant => grant.permissions?.includes('audit.export'))
      ? <AuditExportPage request={request} id={route.id} back={route.query.get('return_to') ?? undefined} />
      : <Notice message="目前身分沒有稽核匯出權限。" />;
    if (route.detail === 'revision' && resources.governance) return <AuditRevision governance={resources.governance}
      target={{ ...scope, agent_id: route.id }} revision={Number(route.query.get('revision'))}
      linked={route.query.has('linked')} session={session} onAccessLost={onAccessLost} />;
    const legacy = client ? <AuditPage client={client} scope={!legacyRole || project ? scope : undefined} onAccessLost={onAccessLost} /> : undefined;
    if (legacyRole) return legacy;
    return resources.audit ? <AuditSearchPage audit={resources.audit} route={route} scope={scope}
      session={session} onAccessLost={onAccessLost} legacy={legacy}
      exportControls={request && canExport ? (filters, keyword) =>
        <AuditExportStart request={request} scope={scope} canonical={false} filters={filters} keyword={keyword} /> : undefined} /> : legacy;
  }
  if (route.page === 'company-agents') return legacyRole && client
    ? <CompanyAgentsPage client={client} selectedId={route.agentId} onAccessLost={onAccessLost} />
    : <CatalogContent resources={resources} client={client} route={route} session={session} onAccessLost={onAccessLost} />;
  if (route.page === 'agent-resources' && request && library) return <AgentResourcesPage request={request} actor={session.actor}
    grants={session.grants} access={library} />;
  if (route.page === 'nodes') return client ? <NodesPage client={client} /> : <EmptyState title="此預覽未提供節點管理" />;
  if (route.page !== 'projects') return null;

  const globalPlatform = Boolean(globalAdministrator || hasGrant(session.grants, platformRoles, {}));
  if (!project && client && (globalPlatform || legacyRole)) return <ProjectsPage client={client} platformAdmin={globalPlatform} />;
  if (!project) return <AuthorizedProjects resources={resources} session={session} connected={Boolean(request)} />;
  if (openingLibrary && library === 'read' && request) return <ProjectResourceLibrary projectId={project}
    projectName={projectName} request={request} access={library} actor={session.actor} grants={session.grants} />;
  if (fullProject && client) return <ProjectPage key={project} client={client} id={project}
    detail={route.detail ?? (workspace ? 'agents' : undefined)} platformAdmin={platformAdmin}
    workspaceId={workspace} enterprise={legacyRole ? undefined : resources} session={session} onAccessLost={onAccessLost}
    resourceLibrary={request && library ? { request, access: library, actor: session.actor } : undefined} />;
  if (!resources.workspaceAgents) return <AuthorizedProjects resources={resources} session={session} connected={Boolean(request)} />;
  return <>
    <ProjectPageHeader title="已分配 Agent" backHref="#projects" />
    <ProjectAgents client={client} enterprise={resources} session={session} projectId={project}
      platformAdmin={platformAdmin} workspaceId={workspace} onAccessLost={onAccessLost} />
  </>;
}

function workbenchLegacyContent({ client, request, resources, session, route, globalAdministrator, onAccessLost }: {
  client: AdminClient; request: AdminRequest; resources: EnterpriseResources; session: ScopedSession;
  route: AdminRoute; globalAdministrator: boolean; onAccessLost: () => void;
}) {
  const scope = { ...route.scope, project_id: route.page === 'projects' ? route.id || route.scope.project_id : route.scope.project_id };
  const workbenchOnlyProject = route.page === 'projects' && !globalAdministrator && !pageAllowed('projects', session, scope, true);
  return workbenchOnlyProject ? <WorkbenchLegacyProject client={client} request={request} resources={resources} session={session}
    route={route} onAccessLost={onAccessLost} /> : <EnterpriseContent client={client} request={request} resources={resources} route={route}
    session={session} scope={scope} globalAdministrator={globalAdministrator} onAccessLost={onAccessLost} />;
}

function WorkbenchLegacyProject({ client, request, resources, session, route, onAccessLost }: {
  client: AdminClient; request: AdminRequest; resources: EnterpriseResources; session: ScopedSession;
  route: AdminRoute; onAccessLost: () => void;
}) {
  const projectId = route.id || route.scope.project_id;
  const selectedWorkspace = route.scope.workspace_id;
  const mapped = workbenchScopesForLegacy(session, { project_id: projectId });
  const workspaceOptions = session.workbench?.workspaces.flatMap(workspace => (workspace.legacy_scopes ?? [])
    .filter(mapping => mapping.legacy_scope.project_id === projectId)
    .map(mapping => ({
      id: mapping.legacy_scope.workspace_id, scope: { workspace_id: workspace.id, project_id: mapping.project_id },
    }))) ?? [];
  const can = (action: string) => workspaceOptions.some(workspace =>
    (!selectedWorkspace || workspace.id === selectedWorkspace) && workbenchAction(session, action, workspace.scope));
  const projectAction = (action: string) => mapped.length > 0 && mapped.every(scope => workbenchAction(session, action, scope));
  const canSettings = projectAction('settings.read');
  const canKeys = can('key.issue');
  const canManageResources = projectAction('harness.write') || projectAction('skill.write');
  const menu = useAdminRead(resources.projects, undefined, !projectId && anyWorkbenchAction(session, 'settings.read'));
  const projects = new Map((menu.data ?? []).map(item => [item.id, item]));
  for (const workspace of session.workbench?.workspaces ?? []) {
    for (const mapping of workspace.legacy_scopes ?? []) {
      const scope = { workspace_id: workspace.id, project_id: mapping.project_id };
      const id = mapping.legacy_scope.project_id;
      if (!projects.has(id) && ['settings.read', 'agent.write', 'harness.write', 'key.issue']
        .some(action => workbenchAction(session, action, scope))) projects.set(id, { id, name: id });
    }
  }
  if (!projectId) return <>
    <PageHeader title="Projects" />
    <Panel title="已授權的既有 Project" flush>
      <ReadFeedback resource={menu} label="Project" />
      {projects.size ? <DataTable caption="已授權的既有 Project">
        <thead><tr><th scope="col">Project</th></tr></thead>
        <tbody>{[...projects.values()].map(project => <tr key={project.id}><th scope="row">
          <ProjectListLink {...project} href={projectHref(project.id)} />
        </th></tr>)}</tbody>
      </DataTable> : !menu.loading && !menu.error ? <EmptyState heading="h3" title="沒有已確認對應的既有 Project" /> : null}
    </Panel>
  </>;
  if (route.detail === 'keys' && canKeys && selectedWorkspace) return <>
    <ProjectPageHeader title="消費端 API Keys" id={projectId} backHref={projectHref(projectId)} />
    <ProjectKeys client={client} project={{ id: projectId }} platformAdmin={false} workspaceId={selectedWorkspace}
      session={session} canWriteBudget={can('budget.write')} canApproveKey={() => can('key.approve')} />
  </>;
  if (route.detail === 'models' && canSettings) return <>
    <ProjectPageHeader title="Project 模型" id={projectId} backHref={projectHref(projectId)} />
    <ProjectModels client={client} projectId={projectId} readOnly />
  </>;
  if (route.detail === 'agent-resources' && canManageResources) return <ProjectResourceLibrary projectId={projectId}
    request={request} access="manage" actor={session.actor} grants={session.grants} />;
  if (route.detail === 'agents' && selectedWorkspace && (can('agent.write') || can('settings.read'))) return <>
    <ProjectPageHeader title="已分配的 Agent" id={projectId} backHref={projectHref(projectId)} />
    <WorkspaceAgentSection client={client} enterprise={resources} session={session} route={route}
      workspace={{ project_id: projectId, id: selectedWorkspace, name: selectedWorkspace }} platformAdmin={false}
      canCustomize={can('agent.write')} checkAssignment={can('release.publish')} projectMode={false} onAccessLost={onAccessLost} />
  </>;
  if ((route.detail === 'workspaces' || route.detail === 'policy') && canSettings) {
    return <ProjectPage client={client} id={projectId} detail={route.detail} platformAdmin={false}
      readOnly={!projectAction('project.write')} onAccessLost={onAccessLost} />;
  }
  if (route.detail || !mapped.length) return <Notice message="目前無法存取這個 Project 設定。" />;
  return <>
    <ProjectPageHeader title={projectId} backHref={adminHref('projects')} />
    <Panel title="Project 設定">
      <div className="ag-actions">
        {canSettings ? <>
          <a href={projectHref(projectId, 'workspaces')}>基本資料</a>
          <a href={projectHref(projectId, 'policy')}>政策與配額</a>
          <a href={projectHref(projectId, 'models')}>模型</a>
        </> : null}
        {canManageResources ? <a href={agentResourcesHref(projectId)}>Harness 與 Skill</a> : null}
      </div>
    </Panel>
    <Panel title="Workspace 與 Agent 分配">
      <ul className="ag-stack">{workspaceOptions.map(workspace => <li key={workspace.id}>
        <p><code>{workspace.id}</code></p>
        <div className="ag-actions">
          {workbenchAction(session, 'agent.write', workspace.scope) || workbenchAction(session, 'settings.read', workspace.scope)
            ? <a href={projectHref(projectId, 'agents', workspace.id)}>Agent 分配</a> : null}
          {workbenchAction(session, 'key.issue', workspace.scope) ? <a href={projectHref(projectId, 'keys', workspace.id)}>消費端 API Keys</a> : null}
        </div>
      </li>)}</ul>
    </Panel>
  </>;
}

function CatalogContent({ resources, client, route, session, onAccessLost }: {
  resources: EnterpriseResources; client?: AdminClient; route: AdminRoute;
  session: ScopedSession; onAccessLost: () => void;
}) {
  const inspect = useCallback((signal: AbortSignal) => resources.releaseEnabled!(undefined, signal), [resources]);
  const checkRelease = useCallback((id: string, signal: AbortSignal) => releaseTargetEnabled(
    resources.governance!, { agent_id: id }, signal), [resources]);
  const mode = useAdminRead(inspect, undefined, Boolean(resources.releaseEnabled));
  const denied = useAccessRecovery(mode.failure, onAccessLost);
  if (denied) return null;
  if (route.id && route.detail === 'evaluation' && resources.governance && !resources.lifecycleFixtures) {
    return <CompanyEvaluation key={route.id} agent={route.id} api={resources.evaluation} governance={resources.governance}
      session={session} />;
  }
  if (resources.releaseEnabled && mode.data === undefined) return <ReadFeedback resource={mode} label="發布治理設定" />;
  const summary = resources.releaseInbox && !route.id && !route.agentId
    ? <ReleaseInboxSummary read={resources.releaseInbox} onAccessLost={onAccessLost} /> : undefined;
  const lifecycleRead = hasSessionGrant(session, platformRoles, {}, 'agent.lifecycle.read');
  if ((mode.data !== false || route.id || lifecycleRead) && resources.governance && resources.companyAgents) {
    return <GovernedCatalog catalog={resources.companyAgents} detail={resources.companyAgent} governance={resources.governance} route={route}
      session={session} lifecycleFixtures={resources.lifecycleFixtures} summary={summary} showTaskHistory={Boolean(resources.taskAgentConfiguration)} onAccessLost={onAccessLost} />;
  }
  return client ? <CompanyAgentsPage client={client} checkRelease={resources.governance ? checkRelease : undefined}
    selectedId={route.agentId} summary={summary} showTaskHistory={Boolean(resources.taskAgentConfiguration)} onAccessLost={onAccessLost}
    evaluation={resources.evaluation ? agent => <CompanyEvaluationEntry agent={agent} session={session} /> : undefined} /> : null;
}

function AuthorizedProjects({ resources, session, connected }: { resources: EnterpriseResources; session: ScopedSession; connected: boolean }) {
  const options = useAdminRead(resources.projects);
  const projects = options.data?.filter(project => pageAllowed('projects', session, { project_id: project.id }, connected));
  const [query, setQuery] = useState('');
  const term = query.trim().toLowerCase();
  const visible = projects?.filter(project => [project.name, project.id].some(value => value.toLowerCase().includes(term)));
  return <>
    <PageHeader title="Projects" description="查看已授權的 Project 與 Workspace。" />
    <ReadFeedback resource={options} label="授權 Project" />
    {projects ? <Panel title="Project 清單" flush actions={<Button compact onClick={options.reload} disabled={options.loading}>重新整理</Button>}>
      {projects.length ? <ListSearch entity="Project" query={query} onChange={setQuery}
        matches={visible?.length ?? 0} total={projects.length} /> : null}
      {visible?.length ? <DataTable caption="已授權的 Project">
        <thead><tr><th scope="col">Project</th><th scope="col">Project ID</th></tr></thead>
        <tbody>{visible.map(project => <tr key={project.id}>
          <th scope="row"><ProjectListLink {...project} href={canList(session.grants, managementRoles, { project_id: project.id })
            ? projectHref(project.id, 'agents') : agentResourcesHref(project.id)} /></th>
          <td><code>{project.id}</code></td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState heading="h3" title={projects.length ? '找不到符合的 Project' : '尚無已授權的 Project'} />}
    </Panel> : null}
  </>;
}
