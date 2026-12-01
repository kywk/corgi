import { ProjectListLink } from '../project-list-link';
import { ListSearch } from '../list-search';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Loading, Notice, PageHeader } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, AdminConnection, AdminRequest, AdminRole, AdminScope, AdminSession } from '../api';
import { AgentResourcesPage } from '../agent-resource-route';
import { canBrowseProjectResources, resourceLibraryAccess } from '../agent-resources-api';
import { NavIcon } from '../brand';
import { CompanyAgentsPage } from '../company-agents';
import { CompanyEvaluation, CompanyEvaluationEntry } from './agent-evaluation';
import { isIdentifier, Panel, ReadFeedback, useAdminRead } from '../components';
import { NodesPage } from '../nodes';
import { AuditPage } from '../operations';
import { ProjectAgents } from '../project-agents';
import { ProjectPage, ProjectPageHeader, ProjectResourceLibrary, ProjectsPage } from '../projects';
import { adminHref, agentResourcesHref, projectHref, scopeQuery, useRoute } from '../routes';
import type { AdminPage, AdminRoute } from '../routes';
import { adminNavigation, WorkbenchShell } from '../workbench-shell';
import { CostPage } from './costs';
import { AuditSearchPage, DiagnosticsPage } from './diagnostics';
import { auditRoles, canList, hasGrant, managementRoles, platformRoles, roleLabels, sessionKey, taskRoles } from './model';
import type { EnterpriseResources, ProjectOption, ScopedSession, ScopeWorkspace } from './model';
import { OverviewPage } from './overview';
import { overviewScopeFilters } from './overview-links';
import { releaseTargetEnabled } from './release-api';
import { ReleaseInboxPage, ReleaseInboxSummary } from './release-inbox';
import { AuditRevision, GovernedCatalog } from './releases';
import { gatewayEnterprise, useAccessRecovery, useScopedClient } from './scoped-client';
import { WorkflowPage } from './workflows';

const roles = Object.keys(roleLabels) as AdminRole[];

function pageAllowed(page: AdminPage, session: ScopedSession, scope: AdminScope, connected: boolean) {
  switch (page) {
    case 'scope': return true;
    case 'overview':
    case 'release-inbox': return canList(session.grants, managementRoles, scope);
    case 'company-agents':
    case 'nodes': return hasGrant(session.grants, platformRoles, {});
    case 'agent-resources': return connected && Boolean(resourceLibraryAccess(session.grants));
    case 'projects':
      return canList(session.grants, managementRoles, scope) || connected && !scope.workspace_id &&
        (scope.project_id ? Boolean(resourceLibraryAccess(session.grants, scope.project_id)) : canBrowseProjectResources(session.grants));
    case 'costs': return canList(session.grants, managementRoles, scope);
    case 'tasks':
    case 'workflows': return canList(session.grants, taskRoles, scope);
    case 'audit': return canList(session.grants, auditRoles, scope);
  }
}

function entryHref(page: AdminPage, scope: AdminScope, session: ScopedSession, connected: boolean) {
  if (page === 'company-agents' || page === 'agent-resources' || page === 'nodes') return adminHref(page);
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

function defaultEntry(session: ScopedSession) {
  if (hasGrant(session.grants, platformRoles, {})) return adminHref('overview');
  const managed = entryScopes(session, managementRoles);
  if (managed.length) {
    const [scope] = managed;
    return managed.length === 1 && scope.project_id
      ? projectHref(scope.project_id, 'agents', scope.workspace_id) : adminHref('scope');
  }
  for (const [role, page] of [['operator', 'tasks'], ['auditor', 'audit']] as const) {
    const scopes = entryScopes(session, [role]);
    if (scopes.length) {
      const scope = scopes.length === 1 ? scopes[0] : {};
      return adminHref(page, { query: { ...scopeQuery(scope), all: scope.project_id ? undefined : '1' } });
    }
  }
  return adminHref('scope');
}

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
  onLogout: () => Promise<void>;
  mode?: string;
  fixtureControls?: React.ReactNode;
}

export function GatewayConsole({ session, connection, onSession, onDenied, onLogout }: {
  session: ScopedSession; connection: AdminConnection; onSession: (session: AdminSession) => void;
  onDenied: () => void; onLogout: () => void;
}) {
  const [resources] = useState(() => gatewayEnterprise(connection, connection.request));
  const refresh = useCallback(async (signal: AbortSignal) => {
    try {
      const next = await connection.session(signal);
      if (!signal.aborted) {
        if (next.grants) onSession(next);
        else onDenied();
      }
      return next;
    } catch (cause) {
      if (!signal.aborted && cause instanceof AdminError && [401, 403].includes(cause.status)) onDenied();
      throw cause;
    }
  }, [connection, onSession, onDenied]);
  useAdminRead(refresh, 5000);
  return <EnterpriseConsole key={sessionKey(session)} session={session} resources={resources} connection={connection}
    onLogout={async () => { await connection.logout(); onLogout(); }} />;
}

export function EnterpriseConsole({ session, resources, connection, onLogout, mode, fixtureControls }: ConsoleProps) {
  const route = useRoute();
  const connected = Boolean(connection);
  const pathProject = route.page === 'projects' ? route.id : '';
  const requestedProject = pathProject || route.scope.project_id;
  const readProjects = useCallback((signal: AbortSignal) => resources.projects(signal), [resources, requestedProject]);
  const projects = useAdminRead(readProjects, undefined, session.grants.length > 0);
  const companyLibrary = route.page === 'agent-resources';
  const projectLibrary = route.page === 'projects' && route.detail === 'agent-resources';
  const inLibrary = companyLibrary || projectLibrary;
  const companyOnly = companyLibrary || route.page === 'company-agents' || route.page === 'nodes';
  const aggregatePage = route.page === 'overview' || route.page === 'release-inbox';
  const project = companyOnly ? undefined : requestedProject ||
    (!route.query.has('all') && route.page !== 'projects' && !aggregatePage && projects.data?.length === 1 ? projects.data[0].id : undefined);
  const workspace = companyOnly ? undefined : route.scope.workspace_id;
  const scope = { project_id: project, workspace_id: workspace };
  const invalidScope = Boolean(route.scope.workspace_id && (!requestedProject || companyOnly) ||
    (pathProject && route.scope.project_id && pathProject !== route.scope.project_id) ||
    (companyLibrary && requestedProject) || (projectLibrary && (!isIdentifier(pathProject) || workspace)) ||
    (project && !canList(session.grants, roles, scope)));
  const invalidPage = !pageAllowed(route.page, session, scope, connected) ||
    projectLibrary && (!connected || !resourceLibraryAccess(session.grants, project)) ||
    route.page === 'tasks' && route.detail === 'agent-configuration' && !canList(session.grants, managementRoles, scope);
  const readWorkspaces = useCallback((signal: AbortSignal) => resources.workspaces(project!, signal), [resources, project, workspace]);
  const workspaces = useAdminRead(readWorkspaces, undefined, Boolean(project && !inLibrary && !route.isEntry && !invalidScope && !invalidPage));
  const missingWorkspace = Boolean(workspace && workspaces.data && !workspaces.data.some(item => item.id === workspace));
  const [accessMessage, setAccessMessage] = useState('');
  const recover = useCallback(() => {
    setAccessMessage('目前無法存取這個頁面。請從已授權的 Project 或 Workspace 重新選擇。');
    if (window.location.hash !== adminHref('scope')) window.location.replace(adminHref('scope'));
  }, []);
  const projectFault = useAccessRecovery(projects.failure, recover);
  const workspaceFault = useAccessRecovery(workspaces.failure, recover);
  const inaccessible = invalidScope || invalidPage || missingWorkspace || projectFault || workspaceFault;
  const home = defaultEntry(session);
  useEffect(() => {
    if (route.isEntry) window.location.replace(home);
    else if (invalidScope || invalidPage || missingWorkspace) recover();
  }, [route.isEntry, home, invalidScope, invalidPage, missingWorkspace, recover]);

  const visibleRoles = roles.filter(role => session.grants.some(grant => grant.role === role));
  const needsScope = inaccessible || route.page === 'scope';
  const loadingScope = Boolean(workspace && !workspaces.data ||
    (!companyOnly && !aggregatePage && !project && !route.query.has('all') && projects.loading));

  function changeScope(next: AdminScope) {
    setAccessMessage('');
    if (inLibrary) {
      window.location.hash = next.project_id || resourceLibraryAccess(session.grants)
        ? agentResourcesHref(next.project_id) : adminHref('projects', { query: { all: '1' } });
      return;
    }
    const current = route.page;
    const nextPage = companyOnly ? 'projects' : current;
    const page = pageAllowed(nextPage, session, next, connected) ? nextPage : 'scope';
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

  const headerScope = inaccessible ? {} : scope;
  const projectOptions = (projects.data ?? []).filter(item => inLibrary
    ? resourceLibraryAccess(session.grants, item.id)
    : !aggregatePage || canList(session.grants, managementRoles, { project_id: item.id }));
  const workspaceOptions = (workspaces.data ?? []).filter(item =>
    !aggregatePage || canList(session.grants, managementRoles, { project_id: project, workspace_id: item.id }));
  const grantScopeKey = JSON.stringify([scope.project_id, scope.workspace_id]);
  return <WorkbenchShell page={needsScope ? 'scope' : route.page} home={home} canNavigate={page => pageAllowed(page, session, {}, connected)}
    href={page => pageAllowed(page, session, headerScope, connected)
      ? entryHref(page, headerScope, session, connected) : adminHref(page, { query: { all: '1' } })}
    roles={visibleRoles.map(role => roleLabels[role]).join('、') || '無有效授權'}
    actor={session.actor?.kind === 'human' ? session.actor.id : undefined} deployment={mode} onLogout={onLogout}
    controls={fixtureControls ? <div className="admin-demo"><strong>示範資料</strong>{fixtureControls}</div> : undefined}
    scope={<ScopePicker scope={headerScope} projects={projectOptions} workspaces={inaccessible ? [] : workspaceOptions}
      workspaceLoading={workspaces.loading} onChange={changeScope} projectWide={inLibrary && !inaccessible}
      companyOption={inLibrary && Boolean(resourceLibraryAccess(session.grants))} />}>
    {projects.error && !projectFault ? <ReadFeedback resource={projects} label="授權 Project" /> : null}
    {workspaces.error && !workspaceFault ? <ReadFeedback resource={workspaces} label="授權 Workspace" /> : null}
    {route.isEntry ? <Loading text="正在開啟管理台…" /> : null}
    {!route.isEntry && needsScope ? <AccessFallback>{accessMessage || (inaccessible ? '目前無法存取這個頁面。' : undefined)}</AccessFallback> : null}
    {!route.isEntry && needsScope && !inaccessible ? <PanelLinks session={session} scope={scope} connected={connected} /> : null}
    {!needsScope && loadingScope && !workspaces.error ? <Loading text="正在載入授權範圍…" /> : null}
    {!needsScope && !loadingScope ? <div className="enterprise-page" key={grantScopeKey}>
      {connection ? <ConnectedContent connection={connection} route={route} scope={scope} session={session} onAccessLost={recover}
        projectName={projects.data?.find(item => item.id === project)?.name} />
        : <EnterpriseContent resources={resources} route={route} scope={scope} session={session} onAccessLost={recover} />}
    </div> : null}
  </WorkbenchShell>;
}

function PanelLinks({ scope, session, connected }: { scope: AdminScope; session: ScopedSession; connected: boolean }) {
  const pages = adminNavigation.flatMap(group => group.pages).filter(([page]) => pageAllowed(page, session, scope, connected));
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
  projectName?: string;
  onAccessLost: () => void;
}

function ConnectedContent({ connection, ...props }: ContentProps & { connection: AdminConnection }) {
  const { client, request } = useScopedClient(connection);
  const [resources] = useState(() => gatewayEnterprise(client, request));
  return <EnterpriseContent {...props} client={client} request={request} resources={resources} />;
}

function EnterpriseContent({ client, request, resources, route, scope, session, projectName, onAccessLost }: ContentProps & {
  client?: AdminClient; request?: AdminRequest; resources: EnterpriseResources;
}) {
  const { project_id: project, workspace_id: workspace } = scope;
  const projectScope = { project_id: project };
  const fullProject = hasGrant(session.grants, managementRoles, projectScope);
  const platformAdmin = hasGrant(session.grants, platformRoles, projectScope);
  const library = request ? resourceLibraryAccess(session.grants, project) : undefined;
  const openingLibrary = route.page === 'projects' && route.detail === 'agent-resources';
  const deniedProjectTab = route.page === 'projects' && project && (openingLibrary ? !library :
    !canList(session.grants, managementRoles, scope) || route.detail && route.detail !== 'agents' &&
    (!fullProject || route.detail === 'models' && !platformAdmin));
  const denied = useAccessRecovery(deniedProjectTab ? new AdminError(403) : undefined, onAccessLost);
  if (denied) return null;
  if (route.page === 'overview') return <OverviewPage resources={resources} route={route} scope={scope} session={session}
    onAccessLost={onAccessLost} />;
  if (route.page === 'release-inbox') return <ReleaseInboxPage read={resources.releaseInbox} route={route} scope={scope}
    onAccessLost={onAccessLost} />;
  if (route.page === 'costs') return resources.costs
    ? <CostPage read={resources.costs} route={route} scope={scope} onAccessLost={onAccessLost} />
    : <EmptyState title="目前無成本資料" />;
  if (route.page === 'tasks') return <DiagnosticsPage resources={resources} route={route} scope={scope}
    session={session} onAccessLost={onAccessLost} />;
  if (route.page === 'workflows') return resources.workflows
    ? <WorkflowPage reads={resources.workflows} id={route.id} scope={scope} onAccessLost={onAccessLost} />
    : <EmptyState title="目前沒有工作流資料" />;
  if (route.page === 'audit') {
    if (route.detail === 'revision' && resources.governance) return <AuditRevision governance={resources.governance}
      target={{ ...scope, agent_id: route.id }} revision={Number(route.query.get('revision'))}
      linked={route.query.has('linked')} session={session} onAccessLost={onAccessLost} />;
    const legacy = client ? <AuditPage client={client} scope={scope} onAccessLost={onAccessLost} /> : undefined;
    return resources.audit ? <AuditSearchPage audit={resources.audit} route={route} scope={scope}
      session={session} onAccessLost={onAccessLost} legacy={legacy} /> : legacy;
  }
  if (route.page === 'company-agents') return <CatalogContent resources={resources} client={client}
    route={route} session={session} onAccessLost={onAccessLost} />;
  if (route.page === 'agent-resources' && request && library) return <AgentResourcesPage request={request} actor={session.actor}
    grants={session.grants} access={library} />;
  if (route.page === 'nodes') return client ? <NodesPage client={client} /> : <EmptyState title="此預覽未提供節點管理" />;
  if (route.page !== 'projects') return null;

  const globalPlatform = hasGrant(session.grants, platformRoles, {});
  if (!project && client && globalPlatform) return <ProjectsPage client={client} platformAdmin />;
  if (!project) return <AuthorizedProjects resources={resources} session={session} connected={Boolean(request)} />;
  if (openingLibrary && library === 'read' && request) return <ProjectResourceLibrary projectId={project}
    projectName={projectName} request={request} access={library} actor={session.actor} grants={session.grants} />;
  if (fullProject && client) return <ProjectPage key={project} client={client} id={project}
    detail={route.detail ?? (workspace ? 'agents' : undefined)} platformAdmin={platformAdmin}
    workspaceId={workspace} enterprise={resources} session={session} onAccessLost={onAccessLost}
    resourceLibrary={request && library ? { request, access: library, actor: session.actor } : undefined} />;
  if (!resources.workspaceAgents) return <AuthorizedProjects resources={resources} session={session} connected={Boolean(request)} />;
  return <>
    <ProjectPageHeader title="已分配 Agent" backHref="#projects" />
    <ProjectAgents client={client} enterprise={resources} session={session} projectId={project}
      platformAdmin={platformAdmin} workspaceId={workspace} onAccessLost={onAccessLost} />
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
  const lifecycleRead = hasGrant(session.grants, platformRoles, {}, 'agent.lifecycle.read');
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
