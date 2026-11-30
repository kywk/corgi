import { Activity, useCallback, useEffect, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Loading, Notice, PageHeader } from '@agent-gateway/ui';
import { AgentSelectionLink, AgentWorkbench, CompanyAgentStatus, CompanyAgentSummary } from '../agent-workbench';
import { AdminError } from '../api';
import type { AdminClient, AdminConnection, AdminRole, AdminScope, AdminSession } from '../api';
import { CompanyAgentsPage } from '../company-agents';
import { AdminForm, field, identifier, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { NodesPage } from '../nodes';
import { AuditPage } from '../operations';
import { ProjectAgents } from '../project-agents';
import { ProjectPage, ProjectsPage } from '../projects';
import { adminHref, agentSelectionHref, projectHref, scopeQuery, useRoute } from '../routes';
import type { AdminPage, AdminRoute } from '../routes';
import { adminNavigation, WorkbenchShell } from '../workbench-shell';
import { CostPage } from './costs';
import { AuditSearchPage, DiagnosticsPage } from './diagnostics';
import { auditRoles, canList, hasGrant, managementRoles, platformRoles, roleLabels, sessionKey, taskRoles } from './model';
import type { EnterpriseResources, ProjectOption, ScopedSession, ScopeWorkspace } from './model';
import { OverviewPage } from './overview';
import { overviewScopeFilters } from './overview-links';
import { releaseTargetEnabled } from './release-api';
import { AuditRevision, GovernedCatalog } from './releases';
import { gatewayEnterprise, useAccessRecovery, useScopedClient } from './scoped-client';
import { WorkflowPage } from './workflows';

const roles = Object.keys(roleLabels) as AdminRole[];

function pageAllowed(page: AdminPage, session: ScopedSession, scope: AdminScope) {
  switch (page) {
    case 'scope': return true;
    case 'overview': return canList(session.grants, managementRoles, scope);
    case 'company-agents':
    case 'nodes': return hasGrant(session.grants, platformRoles, {});
    case 'projects':
    case 'costs': return canList(session.grants, managementRoles, scope);
    case 'tasks':
    case 'workflows': return canList(session.grants, taskRoles, scope);
    case 'audit': return canList(session.grants, auditRoles, scope);
  }
}

function entryHref(page: AdminPage, scope: AdminScope, session: ScopedSession) {
  if (page === 'company-agents' || page === 'nodes') return adminHref(page);
  if (page === 'projects' && scope.project_id) {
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
  const pathProject = route.page === 'projects' ? route.id : '';
  const requestedProject = pathProject || route.scope.project_id;
  const readProjects = useCallback((signal: AbortSignal) => resources.projects(signal), [resources, requestedProject]);
  const projects = useAdminRead(readProjects, undefined, session.grants.length > 0);
  const companyOnly = route.page === 'company-agents' || route.page === 'nodes';
  const project = companyOnly ? undefined : requestedProject ||
    (!route.query.has('all') && route.page !== 'projects' && route.page !== 'overview' && projects.data?.length === 1 ? projects.data[0].id : undefined);
  const workspace = companyOnly ? undefined : route.scope.workspace_id;
  const scope = { project_id: project, workspace_id: workspace };
  const invalidScope = Boolean(route.scope.workspace_id && (!requestedProject || companyOnly) ||
    (pathProject && route.scope.project_id && pathProject !== route.scope.project_id) ||
    (project && !canList(session.grants, roles, scope)));
  const invalidPage = !pageAllowed(route.page, session, scope);
  const readWorkspaces = useCallback((signal: AbortSignal) => resources.workspaces(project!, signal), [resources, project, workspace]);
  const workspaces = useAdminRead(readWorkspaces, undefined, Boolean(project && !route.isEntry && !invalidScope && !invalidPage));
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
    (!companyOnly && route.page !== 'overview' && !project && !route.query.has('all') && projects.loading));

  function changeScope(next: AdminScope) {
    setAccessMessage('');
    const current = route.page;
    const nextPage = companyOnly ? 'projects' : current;
    const page = pageAllowed(nextPage, session, next) ? nextPage : 'scope';
    if (page === 'projects' && next.project_id) {
      window.location.hash = current === 'projects' && route.detail === 'agents'
        ? projectHref(next.project_id, 'agents', next.workspace_id) : entryHref(page, next, session);
      return;
    }
    if (page === 'overview') {
      window.location.hash = adminHref(page, { query: { ...scopeQuery(next), ...overviewScopeFilters(route.query) } });
      return;
    }
    const period = page === current && (page === 'audit' || page === 'costs')
      ? { from: route.query.get('from') ?? undefined, before: route.query.get('before') ?? undefined } : {};
    window.location.hash = adminHref(page, { query: { ...scopeQuery(next), ...period, all: next.project_id ? undefined : '1' } });
  }

  const headerScope = inaccessible ? {} : scope;
  const projectOptions = (projects.data ?? []).filter(item =>
    route.page !== 'overview' || canList(session.grants, managementRoles, { project_id: item.id }));
  const workspaceOptions = (workspaces.data ?? []).filter(item =>
    route.page !== 'overview' || canList(session.grants, managementRoles, { project_id: project, workspace_id: item.id }));
  const grantScopeKey = JSON.stringify([scope.project_id, scope.workspace_id]);
  return <WorkbenchShell page={needsScope ? 'scope' : route.page} home={home} canNavigate={page => pageAllowed(page, session, {})}
    href={page => pageAllowed(page, session, headerScope) ? entryHref(page, headerScope, session) : adminHref(page, { query: { all: '1' } })}
    roles={visibleRoles.map(role => roleLabels[role]).join('、') || '無有效授權'}
    actor={session.actor?.kind === 'human' ? session.actor.id : undefined} deployment={mode} onLogout={onLogout}
    controls={fixtureControls ? <div className="admin-demo"><strong>示範資料</strong>{fixtureControls}</div> : undefined}
    scope={<ScopePicker scope={headerScope} projects={projectOptions} workspaces={inaccessible ? [] : workspaceOptions}
      workspaceLoading={workspaces.loading} onChange={changeScope} />}>
    {projects.error && !projectFault ? <ReadFeedback resource={projects} label="授權 Project" /> : null}
    {workspaces.error && !workspaceFault ? <ReadFeedback resource={workspaces} label="授權 Workspace" /> : null}
    {route.isEntry ? <Loading text="正在開啟管理台…" /> : null}
    {!route.isEntry && needsScope ? <AccessFallback>{accessMessage || (inaccessible ? '目前無法存取這個頁面。' : undefined)}</AccessFallback> : null}
    {!route.isEntry && needsScope && !inaccessible ? <PanelLinks session={session} scope={scope} /> : null}
    {!needsScope && loadingScope && !workspaces.error ? <Loading text="正在載入授權範圍…" /> : null}
    {!needsScope && !loadingScope ? <div className="enterprise-page" key={grantScopeKey}>
      {connection ? <ConnectedContent connection={connection} route={route} scope={scope} session={session} onAccessLost={recover} />
        : <EnterpriseContent resources={resources} route={route} scope={scope} session={session} onAccessLost={recover} />}
    </div> : null}
  </WorkbenchShell>;
}

function PanelLinks({ scope, session }: { scope: AdminScope; session: ScopedSession }) {
  const pages = adminNavigation.flatMap(group => group.pages).filter(([page]) => pageAllowed(page, session, scope));
  return pages.length ? <ul className="enterprise-entry-links">
    {pages.map(([page, label]) => <li key={page}><a href={page === 'projects' && scope.project_id
      ? projectHref(scope.project_id, 'agents', scope.workspace_id) : entryHref(page, scope, session)}>
      前往{page === 'projects' && scope.project_id ? ' Agent 分配' : label}</a></li>)}
  </ul> : <EmptyState title={session.grants.length ? '此範圍沒有可用入口' : '目前沒有授權範圍'}
    text={session.grants.length ? '請選擇其他已授權的範圍。' : '請聯絡平台管理者確認權限。'} />;
}

function ScopePicker({ scope, projects, workspaces, workspaceLoading, onChange }: {
  scope: AdminScope; projects: ProjectOption[]; workspaces: ScopeWorkspace[];
  workspaceLoading: boolean; onChange: (scope: AdminScope) => void;
}) {
  const projectId = scope.project_id ?? '';
  const workspaceId = scope.workspace_id ?? '';
  return <div className="enterprise-picker">
    <Field label="目前 Project">{control => <select {...control} name="project_id" disabled={!projects.length && !projectId}
      value={projectId} onChange={event => onChange({ project_id: event.target.value || undefined })}>
      <option value="">全部</option>
      {projectId && !projects.some(project => project.id === projectId) ? <option value={projectId}>{projectId}</option> : null}
      {projects.map(project => <option key={project.id} value={project.id}>
        {project.name === project.id ? project.name : `${project.name} · ${project.id}`}
      </option>)}
    </select>}</Field>
    <Field label="目前 Workspace">{control => <select {...control} name="workspace_id" disabled={!projectId || workspaceLoading}
      value={workspaceId}
      onChange={event => onChange({ project_id: projectId, workspace_id: event.target.value || undefined })}>
      <option value="">全部</option>
      {workspaceId && !workspaces.some(workspace => workspace.id === workspaceId) ? <option value={workspaceId}>{workspaceId}</option> : null}
      {workspaces.map(workspace => <option key={workspace.id} value={workspace.id}>
        {workspace.name === workspace.id ? workspace.name : `${workspace.name} · ${workspace.id}`}
      </option>)}
    </select>}</Field>
  </div>;
}

interface ContentProps {
  route: AdminRoute;
  scope: AdminScope;
  session: ScopedSession;
  onAccessLost: () => void;
}

function ConnectedContent({ connection, ...props }: ContentProps & { connection: AdminConnection }) {
  const { client, request } = useScopedClient(connection);
  const [resources] = useState(() => gatewayEnterprise(client, request));
  return <EnterpriseContent {...props} client={client} resources={resources} />;
}

function EnterpriseContent({ client, resources, route, scope, session, onAccessLost }: ContentProps & {
  client?: AdminClient; resources: EnterpriseResources;
}) {
  const { project_id: project, workspace_id: workspace } = scope;
  const projectScope = { project_id: project };
  const fullProject = hasGrant(session.grants, managementRoles, projectScope);
  const platformAdmin = hasGrant(session.grants, platformRoles, projectScope);
  const deniedProjectTab = route.page === 'projects' && project && route.detail && route.detail !== 'agents' &&
    (!fullProject || (route.detail === 'models' && !platformAdmin));
  const denied = useAccessRecovery(deniedProjectTab ? new AdminError(403) : undefined, onAccessLost);
  if (denied) return null;
  if (route.page === 'overview') return <OverviewPage resources={resources} route={route} scope={scope} session={session}
    onAccessLost={onAccessLost} />;
  if (route.page === 'costs') return resources.costs
    ? <CostPage read={resources.costs} route={route} scope={scope} onAccessLost={onAccessLost} />
    : <EmptyState title="目前無成本資料" />;
  if (route.page === 'tasks') return <DiagnosticsPage resources={resources} route={route} scope={scope}
    policyAccess={projectId => hasGrant(session.grants, managementRoles, { project_id: projectId })} onAccessLost={onAccessLost} />;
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
  if (route.page === 'nodes') return client ? <NodesPage client={client} /> : <EmptyState title="此預覽未提供節點管理" />;
  if (route.page !== 'projects') return null;

  const globalPlatform = hasGrant(session.grants, platformRoles, {});
  if (!project && client && globalPlatform) return <ProjectsPage client={client} platformAdmin />;
  if (!project) return <AuthorizedProjects resources={resources} session={session} />;
  if (fullProject && client) return <ProjectPage key={project} client={client} id={project}
    detail={route.detail ?? (workspace ? 'agents' : undefined)} platformAdmin={platformAdmin}
    workspaceId={workspace} enterprise={resources} session={session} onAccessLost={onAccessLost} />;
  if (!resources.workspaceAgents) return <AuthorizedProjects resources={resources} session={session} />;
  return <>
    <a className="admin-back" href="#projects">返回 Project 清單</a>
    <PageHeader title="已分配 Agent" />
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
  if (resources.releaseEnabled && mode.data === undefined) return <ReadFeedback resource={mode} label="發布治理設定" />;
  const releaseView = Boolean(route.id || (route.query.has('create') && session.actor?.kind === 'human'));
  if ((mode.data !== false || route.id) && resources.governance && resources.companyAgents) {
    return <>
      <Activity mode={releaseView ? 'hidden' : 'visible'}>
        <CatalogWorkbench catalog={resources.companyAgents} selectedId={route.agentId}
          named={session.actor?.kind === 'human'} onAccessLost={onAccessLost} />
      </Activity>
      {releaseView ? <GovernedCatalog catalog={resources.companyAgents} governance={resources.governance} route={route}
        session={session} lifecycleFixtures={resources.lifecycleFixtures} onAccessLost={onAccessLost} /> : null}
    </>;
  }
  return client ? <CompanyAgentsPage client={client} checkRelease={resources.governance ? checkRelease : undefined}
    selectedId={route.agentId} onAccessLost={onAccessLost} /> : null;
}

function CatalogWorkbench({ catalog, selectedId, named, onAccessLost }: {
  catalog: NonNullable<EnterpriseResources['companyAgents']>; selectedId?: string; named: boolean; onAccessLost: () => void;
}) {
  const agents = useAdminRead(catalog);
  const denied = useAccessRecovery(agents.failure, onAccessLost);
  const [keyword, setKeyword] = useState('');
  const [status, setStatus] = useState('');
  const [descending, setDescending] = useState(false);
  const search = useRef<HTMLInputElement>(null);
  const term = keyword.trim().toLowerCase();
  const matches = agents.data?.filter(agent => (!status || agent.enabled === (status === 'enabled')) &&
    [agent.id, agent.name].some(value => value.toLowerCase().includes(term)))
    .sort((left, right) => (descending ? -1 : 1) * left.name.localeCompare(right.name, 'zh-TW'));
  const selected = agents.data?.find(agent => agent.id === selectedId);
  const releaseHref = (id: string) => adminHref('company-agents', { id });
  if (denied) return null;

  return <>
    <PageHeader title="公司 Agent" actions={named ? <a className="button primary" href={adminHref('company-agents', { query: { create: '1' } })}>建立 Agent 草稿</a> : undefined} />
    <AgentWorkbench selectedId={selectedId} backHref={agentSelectionHref()} detailTitle={selected?.name}
      detail={selected ? <CompanyAgentSummary agent={selected} action={<a className="button secondary" href={releaseHref(selected.id)}>查看版本與草稿</a>} />
        : agents.data ? <p>目前找不到這個 Agent。</p> : <ReadFeedback resource={agents} label="公司 Agent" />}
      list={<Panel title="公司 Agent 目錄" flush>
        <div className="ag-panel-body admin-filter-bar">
          <Field label="搜尋目錄 Agent">{control => <input {...control} ref={search} name="catalog_search" type="search"
            value={keyword} onChange={event => setKeyword(event.target.value)} />}</Field>
          <Field label="狀態">{control => <select {...control} value={status} onChange={event => setStatus(event.target.value)}>
            <option value="">全部狀態</option><option value="enabled">已啟用</option><option value="disabled">已停用</option>
          </select>}</Field>
        </div>
        {!agents.data || agents.error ? <div className="ag-panel-body"><ReadFeedback resource={agents} label="公司 Agent" /></div> : null}
        {matches?.length ? <DataTable caption="公司 Agent 目錄" className="agent-catalog-table">
          <thead><tr><th scope="col" aria-sort={descending ? 'descending' : 'ascending'}>
            <button type="button" className="agent-sort" onClick={() => setDescending(value => !value)}>Agent 名稱</button>
          </th><th scope="col">狀態</th><th scope="col" className="agent-version">生效版本</th><th scope="col" className="agent-extra">能力</th></tr></thead>
          <tbody>{matches.map(agent => <tr key={agent.id} className={agent.id === selectedId ? 'admin-row-selected' : undefined}>
            <th scope="row"><AgentSelectionLink id={agent.id} selectedId={selectedId}>{agent.name}</AgentSelectionLink><code className="admin-subline">{agent.id}</code></th>
            <td><CompanyAgentStatus enabled={agent.enabled} /></td>
            <td className="agent-version">{agent.revision == null ? '—' : `v${agent.revision}`}</td>
            <td className="agent-extra"><code>{agent.capability}</code></td>
          </tr>)}</tbody>
        </DataTable> : agents.data ? <EmptyState title={agents.data.length ? '找不到符合條件的 Agent' : '尚無已發布的公司 Agent'} heading="h3"
          action={agents.data.length ? <Button compact onClick={() => { setStatus(''); setKeyword(''); search.current?.focus(); }}>清除篩選</Button> : undefined} /> : null}
        <details className="catalog-lookup"><summary>以 Agent ID 開啟版本與草稿</summary>
          <AdminForm title="查詢版本與草稿" submit="開啟" onSave={async values => { window.location.hash = releaseHref(field(values, 'agent_id')); }}>
            <TextField label="查詢 Agent ID" name="agent_id" required {...identifier} />
          </AdminForm>
        </details>
      </Panel>} />
  </>;
}

function AuthorizedProjects({ resources, session }: { resources: EnterpriseResources; session: ScopedSession }) {
  const options = useAdminRead(resources.projects);
  const projects = options.data?.filter(project => canList(session.grants, managementRoles, { project_id: project.id }));
  return <>
    <PageHeader title="Projects" />
    <ReadFeedback resource={options} label="授權 Project" />
    {projects?.length ? <ul className="enterprise-entry-links">
      {projects.map(project => <li key={project.id}><a href={projectHref(project.id, 'agents')}>{project.name}</a><code>{project.id}</code></li>)}
    </ul> : projects ? <EmptyState title="尚無已授權的 Project" /> : null}
  </>;
}
