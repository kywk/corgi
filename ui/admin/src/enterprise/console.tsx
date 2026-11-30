import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, ConsoleShell, EmptyState, Field, Loading, Notice, PageHeader } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, AdminConnection, AdminRole, AdminScope, AdminSession } from '../api';
import { CorgiMark, NavIcon } from '../brand';
import { CompanyAgentsPage } from '../company-agents';
import { ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { NodesPage } from '../nodes';
import { AuditPage } from '../operations';
import { ProjectAgents } from '../project-agents';
import { ProjectPage, ProjectsPage } from '../projects';
import { adminHref, projectHref, scopeQuery, useRoute } from '../routes';
import type { AdminPage, AdminRoute } from '../routes';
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

type MenuPage = Exclude<AdminPage, 'scope'>;
const menu: readonly { label: string; pages: readonly (readonly [MenuPage, string])[] }[] = [
  { label: '治理', pages: [['overview', '公司概況'], ['projects', 'Projects'], ['company-agents', '公司 Agent']] },
  { label: '維運', pages: [['nodes', '執行節點'], ['tasks', 'Agent 任務'], ['workflows', '工作流程']] },
  { label: '查證', pages: [['audit', '稽核紀錄'], ['costs', '成本與預算']] },
] as const;

const roles = Object.keys(roleLabels) as AdminRole[];

function pageAllowed(page: AdminPage, session: ScopedSession, scope: AdminScope) {
  switch (page) {
    case 'scope': return true;
    case 'company-agents':
    case 'nodes': return hasGrant(session.grants, platformRoles, {});
    case 'overview':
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
        if (next.grants?.length) onSession(next);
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
  const projects = useAdminRead(readProjects);
  const isGlobalPage = route.page === 'company-agents' || route.page === 'nodes';
  const project = isGlobalPage ? undefined : requestedProject ||
    (!route.query.has('all') && route.page !== 'projects' && route.page !== 'overview' && projects.data?.length === 1 ? projects.data[0].id : undefined);
  const workspace = isGlobalPage ? undefined : route.scope.workspace_id;
  const scope = { project_id: project, workspace_id: workspace };
  const readWorkspaces = useCallback((signal: AbortSignal) => resources.workspaces(project!, signal), [resources, project, workspace]);
  const workspaces = useAdminRead(readWorkspaces, undefined, Boolean(project && canList(session.grants, roles, { project_id: project })));
  const [accessMessage, setAccessMessage] = useState('');
  const recover = useCallback(() => {
    setAccessMessage('目前無法存取這個頁面。請從已授權的 Project 或 Workspace 重新選擇。');
    window.location.replace(adminHref('scope'));
  }, []);
  const invalidScope = Boolean(route.scope.workspace_id && (!requestedProject || isGlobalPage) ||
    (pathProject && route.scope.project_id && pathProject !== route.scope.project_id) ||
    (!isGlobalPage && !canList(session.grants, roles, scope)));
  const invalidPage = !pageAllowed(route.page, session, scope);
  const scopeFault = useAccessRecovery(workspaces.failure, recover);
  useEffect(() => { if (invalidScope || invalidPage) recover(); }, [invalidScope, invalidPage, recover]);

  const { busy, error, run } = useAdminAction();
  const visibleRoles = roles.filter(role => (isGlobalPage ? hasGrant : canList)(session.grants, [role], scope));
  const loadingScope = !isGlobalPage && !project && !projects.data && projects.loading;
  const needsScope = invalidScope || invalidPage || scopeFault || route.page === 'scope';
  const visibleMenu = menu.map(group => ({
    label: group.label,
    pages: group.pages.filter(([page]) => pageAllowed(page, session, scope)),
  })).filter(group => group.pages.length);
  const title = visibleMenu.flatMap(group => group.pages).find(([page]) => page === route.page)?.[1] ?? '授權範圍';
  useEffect(() => {
    document.title = `${title} · Corgi 管理台`;
    return () => { document.title = 'Corgi 管理台'; };
  }, [title]);

  function changeScope(next: AdminScope) {
    setAccessMessage('');
    const current = route.page;
    const nextPage = current === 'company-agents' || current === 'nodes' ? 'projects' : current;
    const page = pageAllowed(nextPage, session, next) ? nextPage : 'scope';
    if (page === 'overview') {
      window.location.hash = adminHref(page, { query: { ...scopeQuery(next), ...overviewScopeFilters(route.query) } });
      return;
    }
    window.location.hash = next.project_id ? entryHref(page, next, session) : adminHref(page, { query: { all: '1' } });
  }

  const headerScope = invalidScope ? {} : scope;
  const projectOptions = (projects.data ?? []).filter(item =>
    route.page !== 'overview' || canList(session.grants, managementRoles, { project_id: item.id }));
  const workspaceOptions = (workspaces.data ?? []).filter(item =>
    route.page !== 'overview' || canList(session.grants, managementRoles, { project_id: project, workspace_id: item.id }));
  const grantScopeKey = JSON.stringify([scope.project_id, scope.workspace_id]);
  return <ConsoleShell className="enterprise-console"
    brand={<a href={adminHref('scope', { query: scopeQuery(headerScope) })} className="corgi-brand"><CorgiMark /><span>Corgi<small>Agent Gateway</small></span></a>}
    navigation={visibleMenu.map(group => <div key={group.label} className="enterprise-nav-group">
      <span>{group.label}</span>
      {group.pages.map(([page, label]) => <a key={page} href={entryHref(page, headerScope, session)}
        aria-current={route.page === page && !needsScope ? 'page' : undefined}><NavIcon name={page === 'overview' ? 'costs' : page} />{label}</a>)}
    </div>)}>
    <header className="enterprise-header">
      <div className="enterprise-deployment"><span className="ag-hint">目前部署</span>
        <strong>{mode ?? `${window.location.host}${new URL('.', window.location.href).pathname}`}</strong>
      </div>
      <ScopePicker scope={headerScope} projects={projectOptions} workspaces={workspaceOptions}
        workspaceLoading={workspaces.loading} onChange={changeScope} />
      <div className="enterprise-identity">
        <div><strong>{visibleRoles.map(role => roleLabels[role]).join('、') || roleLabels[session.role]}</strong>
          {session.actor?.kind === 'human' ? <code>{session.actor.id}</code> : null}</div>
        <Button compact disabled={busy} onClick={() => { void run(onLogout); }}>{busy ? '登出中…' : '登出'}</Button>
      </div>
      {fixtureControls}
    </header>
    {error ? <Notice message={error} /> : null}
    {projects.error ? <ReadFeedback resource={projects} label="授權 Project" /> : null}
    {workspaces.error && !scopeFault ? <ReadFeedback resource={workspaces} label="授權 Workspace" /> : null}
    {needsScope ? <AccessFallback>{accessMessage || (invalidScope || invalidPage ? '目前無法存取這個頁面。' : undefined)}</AccessFallback> : null}
    {needsScope && !(invalidScope || invalidPage || scopeFault) ? <PanelLinks session={session} scope={scope} /> : null}
    {!needsScope && loadingScope ? <Loading text="正在載入授權範圍…" /> : null}
    {!needsScope && !loadingScope ? <div className="enterprise-page" key={grantScopeKey}>
      {connection ? <ConnectedContent connection={connection} route={route} scope={scope} session={session} onAccessLost={recover} />
        : <EnterpriseContent resources={resources} route={route} scope={scope} session={session} onAccessLost={recover} />}
    </div> : null}
  </ConsoleShell>;
}

function PanelLinks({ scope, session }: { scope: AdminScope; session: ScopedSession }) {
  const pages = menu.flatMap(group => group.pages).filter(([page]) => pageAllowed(page, session, scope));
  return pages.length ? <ul className="enterprise-entry-links">
    {pages.map(([page, label]) => <li key={page}><a href={entryHref(page, scope, session)}>前往{label}</a></li>)}
  </ul> : <EmptyState title="此範圍沒有可用入口" text="請選擇其他已授權的範圍。" />;
}

function ScopePicker({ scope, projects, workspaces, workspaceLoading, onChange }: {
  scope: AdminScope; projects: ProjectOption[]; workspaces: ScopeWorkspace[];
  workspaceLoading: boolean; onChange: (scope: AdminScope) => void;
}) {
  const projectId = scope.project_id ?? '';
  const workspaceId = scope.workspace_id ?? '';
  return <div className="enterprise-picker">
    <Field label="目前 Project">{control => <select {...control} name="project_id"
      value={projects.some(project => project.id === projectId) ? projectId : ''} onChange={event => onChange({ project_id: event.target.value || undefined })}>
      <option value="">全部 Project</option>
      {projects.map(project => <option key={project.id} value={project.id}>
        {project.name === project.id ? project.name : `${project.name} · ${project.id}`}
      </option>)}
    </select>}</Field>
    <Field label="目前 Workspace">{control => <select {...control} name="workspace_id" disabled={!projectId || workspaceLoading}
      value={workspaces.some(workspace => workspace.id === workspaceId) ? workspaceId : ''}
      onChange={event => onChange({ project_id: projectId, workspace_id: event.target.value || undefined })}>
      <option value="">{workspaceLoading ? '正在載入…' : '全部 Workspace'}</option>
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
  if ((mode.data !== false || route.id) && resources.governance && resources.companyAgents) {
    return <GovernedCatalog catalog={resources.companyAgents} governance={resources.governance} route={route}
      session={session} onAccessLost={onAccessLost} />;
  }
  return client ? <CompanyAgentsPage client={client} checkRelease={resources.governance ? checkRelease : undefined} /> : null;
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
