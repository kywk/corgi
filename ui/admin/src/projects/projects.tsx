import { Subprojects } from './subprojects';
import { CreateProject } from './project-setup-create';
import { ClientWizard } from './client-wizard';
import { ProjectSetup } from './project-setup';
import { ProjectListLink } from './project-list-link';
import { ProjectStatusLabel, ProjectStatusPanel } from './project-status';
import { ListSearch } from '../list-search';
import { lazy, Suspense, useCallback, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, AdminScope, AdminSession, Policy, Project } from '../api';
import { AgentResourcesPage } from '../agent-resources/agent-resource-route';
import { AdminForm, field, idHint, IdentifierList, identifier, ids, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from '../components';
import { CostPage } from '../enterprise/costs';
import { DiagnosticsPage } from '../enterprise/diagnostics';
import type { EnterpriseResources } from '../enterprise/model';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { ConsumerGrants, useConsumerGrants } from '../consumer-grants';
import { matchesProject } from '../keys/grants';
import { useUnsavedChanges } from '../unsaved-changes';
import { slugField } from './project-setup-api';
import { ProjectNodeAvailability } from '../nodes';
import { ProjectAgents } from './project-agents';
import { adminHref, projectHref, scopedHref } from '../routes';
import type { AdminRoute } from '../routes';
import { SectionNav } from '../section-nav';
import { canReadRehearsals, canReadSubprojects, resourceLibraryAccess } from '../workbench/workbench-access';
import { canReadKeys, managementAction, workbenchAction } from '../workbench/workbench-auth';
import { WorkbenchPublicationSection } from '../workbench/workbench-publication';
import { WorkbenchRehearsalPage } from '../workbench/workbench-rehearsal';
import { DetailHeader } from '../workbench/workbench-shell';

const number = new Intl.NumberFormat('zh-TW');

function ProjectQuota({ project }: { project: Project }) {
  const used = project.model_requests_used;
  const reserved = project.model_requests_reserved;
  const budget = project.policy.model_request_budget;
  const description = `已使用 ${number.format(used)} 次、已預留 ${number.format(reserved)} 次，額度 ${number.format(budget)} 次`;
  return <div className="project-quota">
    <span>{number.format(used)}／{number.format(budget)} 次</span>
    {budget > 0 ? <meter min={0} max={budget} value={Math.min(used + reserved, budget)}
      aria-label={`${project.name} 模型請求額度`} aria-valuetext={description} /> : null}
    {reserved > 0 ? <small>另預留 {number.format(reserved)} 次</small> : null}
  </div>;
}

export function ProjectsPage({ client, session, scope }: {
  client: AdminClient; session: AdminSession; scope: AdminScope;
}) {
  const canWriteWorkspace = workbenchAction(session, 'workspace.write');
  const readWorkspaces = useCallback((signal: AbortSignal) => client.workspaces(signal), [client]);
  const workspaces = useAdminRead(readWorkspaces);
  const workspaceId = scope.workspace_id || '';
  const canWriteProject = Boolean(workspaceId && managementAction(session, 'project.write', { workspace_id: workspaceId }));
  const readProjects = useCallback((signal: AbortSignal) => client.projects(workspaceId, signal), [client, workspaceId]);
  const projectsRead = useAdminRead(readProjects, undefined, Boolean(workspaceId));

  const [creating, setCreating] = useState<'workspace' | 'project'>();
  const creatingProject = creating === 'project';
  const creatingWorkspace = creating === 'workspace';
  const [query, setQuery] = useState('');
  const searchInput = useRef<HTMLInputElement>(null);

  const projects = projectsRead.data ?? [];
  const term = query.trim().toLowerCase();
  const directory = (workspaces.data ?? session.workspaces.map(item => ({
    id: item.id, name: item.id, status: 'active' as const, created_at: '',
  }))).map(ws => ({ ...ws, projectIds: session.workspaces.find(item => item.id === ws.id)?.project_ids ?? [] }));
  const matches = directory.filter(ws => [ws.id, ws.name, ...ws.projectIds].some(value => value.toLowerCase().includes(term)));
  const visible = projects.filter(project =>
    matchesProject(project, term));
  // The read-only directory omits policy and usage fields.
  const metrics = canWriteProject ? {
    enabled: projects.filter(project => project.status === 'active' && project.policy.max_concurrency > 0).length,
    used: projects.reduce((sum, project) => sum + project.model_requests_used, 0),
  } : null;

  return <>
    <PageHeader title={workspaceId ? `Projects · ${workspaceId}` : 'Projects 與 Workspaces'}
      description={workspaceId ? '選擇 Project，管理 Agent、Key、政策與發布。' : '選擇 Workspace，或直接開啟 Project。'}
      actions={<div className="ag-actions">
        {canReadKeys(session, scope) && <a className="button" href={scopedHref('api-keys', scope)}>管理 API Key</a>}
        {canWriteProject ? <Button disabled={creatingWorkspace || creatingProject} variant="primary" onClick={() => setCreating('project')}
          aria-expanded={creatingProject}>新增 Project</Button> : null}
        {canWriteWorkspace ? <Button disabled={creatingProject} variant={canWriteProject ? 'secondary' : 'primary'} onClick={() => setCreating(creatingWorkspace ? undefined : 'workspace')}
          aria-expanded={creatingWorkspace}>新增 Workspace</Button> : null}
      </div>} />
    {creatingWorkspace && canWriteWorkspace ? <Panel title="新增 Workspace">
      <AdminForm title="Workspace 基本資料" focusOnMount submit="建立 Workspace" onCancel={() => setCreating(undefined)} onSave={async data => {
        const ws = await client.createWorkspace({ id: field(data, 'id'), name: field(data, 'name').trim() });
        setCreating(undefined);
        window.location.hash = adminHref('projects', { query: { workspace_id: ws.id } });
      }}>
        <TextField label="Workspace ID" name="id" required hint={idHint} {...identifier}
          onInvalid={event => event.currentTarget.setCustomValidity(event.currentTarget.validity.patternMismatch ? idHint : '')}
          onInput={event => event.currentTarget.setCustomValidity('')} />
        <TextField label="名稱" name="name" required />
      </AdminForm>
    </Panel> : null}
    {creatingProject && canWriteProject ? <CreateProject key={workspaceId} client={client} workspace={workspaceId}
      onCancel={() => setCreating(undefined)} /> : null}

    {!workspaceId ? <>
      <ReadFeedback resource={workspaces} label="Workspaces" />
      <Panel title="選擇 Workspace" flush actions={<Button compact disabled={workspaces.loading} onClick={workspaces.reload}>重新整理</Button>}>
        {directory.length ? <>
          <div className="project-toolbar">
            <label className="project-search">
              <span className="ag-sr-only">搜尋 Workspace 或 Project ID</span>
              <input type="search" placeholder="搜尋 Workspace 或 Project ID" ref={searchInput} value={query}
                onChange={event => setQuery(event.currentTarget.value)} />
            </label>
            <span className="project-results" role="status">{term ? '符合' : '共'} {matches.length} 個 Workspace</span>
          </div>
          {matches.length ? <DataTable caption="已授權的 Workspaces" className="workspace-directory">
            <thead><tr><th scope="col">Workspace</th><th scope="col">狀態</th><th scope="col">Projects</th></tr></thead>
            <tbody>{matches.map(ws => <tr key={ws.id}>
              <th scope="row">
                <a href={adminHref('projects', { query: { workspace_id: ws.id } })}>{ws.name}</a>
                {ws.name !== ws.id ? <code className="admin-subline">{ws.id}</code> : null}
              </th>
              <td><StatusBadge tone={ws.status === 'active' ? 'success' : 'neutral'}>{ws.status === 'active' ? '使用中' : '已封存'}</StatusBadge></td>
              <td>{ws.projectIds.length ? <div className="ag-actions">
                {ws.projectIds.map(pid => <a key={pid} href={projectHref({ workspace_id: ws.id, project_id: pid })}><code>{pid}</code></a>)}
              </div> : <span className="project-results">無可用的 Project</span>}</td>
            </tr>)}</tbody>
          </DataTable> : <EmptyState heading="h3" title="找不到符合的 Workspace 或 Project" text="請試試其他名稱或 ID。"
            action={<Button compact onClick={() => { setQuery(''); searchInput.current?.focus(); }}>清除搜尋</Button>} />}
        </> : <EmptyState heading="h3" title="目前沒有可用的 Workspace" text="請聯絡平台超級管理者建立 Workspace 或指派權限。" />}
      </Panel>
    </> : <>
      <ReadFeedback resource={projectsRead} label="Projects" />
      {projectsRead.data ? <>
        {projects.length ? <dl className="project-summary" aria-label="Project 總覽">
          <div><dt>Project 總數</dt><dd>{number.format(projects.length)}</dd></div>
          {metrics && <>
            <div><dt>已開放派工</dt><dd>{number.format(metrics.enabled)}</dd></div>
            <div><dt>已使用模型請求</dt><dd>{number.format(metrics.used)} <small>次</small></dd></div>
          </>}
        </dl> : null}
        <Panel title="Project 清單" flush actions={<Button compact disabled={projectsRead.loading} onClick={projectsRead.reload}>重新整理</Button>}>
          {projects.length ? <>
            <ListSearch entity="Project" query={query} onChange={setQuery} inputRef={searchInput}
              matches={visible.length} total={projects.length} />
            {visible.length ? <DataTable caption="Project 清單" className="project-table">
              <thead><tr><th scope="col">Project</th><th scope="col">狀態</th>{metrics && <>
                <th scope="col">政策版本</th><th scope="col">派工上限</th><th scope="col">模型請求</th>
              </>}</tr></thead>
              <tbody>{visible.map(project => <tr key={project.id}>
                <td><ProjectListLink {...project} href={projectHref({ workspace_id: workspaceId, project_id: project.id })} />{project.slug && <span className="admin-subline">{project.slug}</span>}</td>
                <td>{project.status ? <ProjectStatusLabel status={project.status} /> : '—'}</td>
                {metrics && <>
                  <td data-label="政策版本">v{project.policy_version}</td>
                  <td data-label="派工上限">{project.policy.max_concurrency ? `${number.format(project.policy.max_concurrency)} 席` : <StatusBadge>暫停派工</StatusBadge>}</td>
                  <td data-label="模型請求"><ProjectQuota project={project} /></td>
                </>}
              </tr>)}</tbody>
            </DataTable> : <EmptyState title="找不到符合的 Project" text="請試試其他名稱或 ID。" heading="h3"
              action={<Button compact onClick={() => { setQuery(''); searchInput.current?.focus(); }}>清除搜尋</Button>} />}
          </> : <EmptyState title="此 Workspace 尚無 Project" text={canWriteProject ? '新增 Project 後即可設定 Key、Agent、發布與政策。' : '請向管理者確認 Project 授權。'} heading="h3" />}
        </Panel>
      </> : null}
    </>}
  </>;
}

const WorkflowDesigner = lazy(() => import('../workflow-designer/workflow-designer').then(m => ({ default: m.WorkflowDesigner })));

const projectTabs = [
  ['', '概覽與發布', 'workbench'],
  ['setup', '啟用設定', 'workbench'],
  ['designer', '流程設計器', 'workflows'],
  ['agents', 'Agent 分配', 'company-agents'],
  ['agent-resources', 'Harness 與 Skill', 'agent-resources'],
  ['subprojects', '子專案', 'projects'],
  ['policy', '政策與設定', 'shield'],
  ['costs', '成本與預算', 'costs'],
  ['tasks', '任務與診斷', 'tasks'],
  ['rehearsal', '調度演練', 'workbench'],
] as const;

export function ProjectPage({ client, resources, route, scope, session, onAccessLost }: {
  client: AdminClient; resources: EnterpriseResources; route: AdminRoute;
  scope: Required<AdminScope>; session: AdminSession; onAccessLost: () => void;
}) {
  const { workspace_id: workspaceId, project_id: projectId } = scope;
  const publisher = managementAction(session, 'release.publish', scope);
  const canReadProject = workbenchAction(session, 'settings.read', scope) || workbenchAction(session, 'project.write', scope);
  const canWriteProject = managementAction(session, 'project.write', scope);
  const canWriteLimits = workbenchAction(session, 'platform.policy.write', scope) || workbenchAction(session, 'roles.assign', scope);
  const canKeys = canReadKeys(session, scope);
  const canOAuth = managementAction(session, 'key.issue', { workspace_id: workspaceId });
  const consumers = useConsumerGrants(client.request, scope, canOAuth && route.detail === 'policy');
  const canAgents = workbenchAction(session, 'agent.write', scope) || workbenchAction(session, 'release.publish', scope) ||
    canReadProject || workbenchAction(session, 'roles.assign', scope);
  const resourceAccess = resourceLibraryAccess(session, scope);
  const canCosts = Boolean(resources.costs && (workbenchAction(session, 'cost.read', scope) || workbenchAction(session, 'budget.write', scope)));
  const canTasks = workbenchAction(session, 'settings.read', scope) || workbenchAction(session, 'statistics.read', scope);
  const canStats = workbenchAction(session, 'statistics.read', scope);
  const canRehearse = canReadRehearsals(session, scope);
  const canPublish = workbenchAction(session, 'release.publish', scope) || workbenchAction(session, 'agent.write', scope) || canReadProject;

  const setupOpen = !route.detail && route.query.get('setup') === '1';
  const resource = useAdminRead(useCallback(signal => client.project(workspaceId, projectId, signal), [client, workspaceId, projectId, setupOpen]),
    undefined, canReadProject);
  const denied = useAccessRecovery(canReadProject ? resource.failure : undefined, onAccessLost);
  const project = resource.data;
  const archived = (canReadProject && !project) || project?.status === 'archived';

  const detail = setupOpen ? 'setup' : route.detail === 'evaluation' ? '' : route.detail;
  const tabs = projectTabs.filter(([tab]) => {
    switch (tab) {
      case '': return canPublish;
      case 'designer': return !archived && session.actor.kind === 'human' && workbenchAction(session, 'agent.write', scope);
      case 'setup': return !archived && workbenchAction(session, 'settings.read', scope);
      case 'agents': return canAgents && !archived;
      case 'agent-resources': return Boolean(resourceAccess) && !archived;
      case 'subprojects': return canReadSubprojects(session, scope);
      case 'policy': return canReadProject;
      case 'costs': return canCosts;
      case 'tasks': return canTasks;
      case 'rehearsal': return canRehearse && project?.status !== 'archived';
    }
  });
  const active = tabs.find(([tab]) => tab === detail)?.[0] ?? tabs[0]?.[0];
  if (denied) return null;

  return <>
    <DetailHeader title={project?.name ?? projectId} id={`${workspaceId} / ${projectId}`}
      backHref={adminHref('projects', { query: { workspace_id: workspaceId } })} backLabel="返回 Project 清單" idLabel="Workspace 與 Project ID" />
    {canKeys && <div><a className="button" href={scopedHref('api-keys', scope)}>專案的 API Key</a></div>}
    {canReadProject ? <ReadFeedback resource={resource} label="Project" /> : null}
    {project?.status || (publisher && !canReadProject) ? <ProjectStatusPanel key={projectId}
      project={project ?? { id: projectId, workspace_id: workspaceId, name: projectId }} status={project?.status} client={client} editable={canWriteProject} publish={publisher} reloading={resource.loading}
      onSaved={resource.replace} onReload={resource.reload} /> : null}
    {tabs.length && active !== undefined ? <>
      <SectionNav label="Project 功能分頁" items={tabs.map(([tab, label, icon]) => ({
        label, icon, href: tab === 'setup' ? projectHref(scope, undefined, { setup: '1' }) : projectHref(scope, tab || undefined), current: active === tab,
      }))} />
      {active === 'designer' ? <Suspense fallback={<p role="status">正在載入流程設計器…</p>}>
        <WorkflowDesigner key={JSON.stringify(scope)} request={client.request} scope={scope} session={session} />
      </Suspense> : null}
      {active === 'setup' && project && !resource.error && <ClientWizard key={JSON.stringify(scope)}
        client={client} session={session} project={project} />}
      {active === 'setup' && project && !resource.error ? <ProjectSetup key={`${workspaceId}/${projectId}`}
        client={client} session={session} project={project} resume={route.query.get('resume')}
        reloadProject={resource.reload} reloading={resource.loading} /> : null}
      {active === '' && !archived ? <WorkbenchPublicationSection request={client.request} route={route} scope={scope} session={session}
        canReadTasks={canTasks} canReadStatistics={canStats} /> : null}
      {active === 'agents' ? <ProjectAgents client={client} scope={scope} enterprise={resources}
        session={session} onAccessLost={onAccessLost} /> : null}
      {active === 'agent-resources' && resourceAccess ? <AgentResourcesPage request={client.request}
        scope={scope} access={resourceAccess} session={session} /> : null}
      {active === 'subprojects' && project && !resource.error && <Subprojects key={JSON.stringify(scope)}
        request={client.request} scope={scope} session={session} archived={archived} onAccessLost={onAccessLost} />}
      {active === 'policy' && project ? <div className="ag-stack">
        {canOAuth && <ConsumerGrants request={client.request} scope={scope} resource={consumers} archived={archived} canReadPublication={canPublish} />}
        {canWriteProject && !archived ? <ProjectSettings client={client} project={project} onSaved={resource.replace} reload={resource.reload} />
          : <Panel title="Project 資訊">
            <dl className="workbench-facts">
              <div><dt>Workspace</dt><dd><code>{project.workspace_id}</code></dd></div>
              <div><dt>名稱</dt><dd>{project.name}</dd></div>
              <div><dt>背景</dt><dd className="resource-preserve">{project.background}</dd></div>
            </dl>
          </Panel>}
        <ProjectPolicy client={client} project={project} onSaved={resource.replace} onReload={resource.reload}
          reloading={resource.loading} canWriteLimits={canWriteLimits} readOnly={!canWriteProject || Boolean(archived)} />
      </div> : null}
      {active === 'costs' && resources.costs ? <CostPage embedded read={resources.costs} route={route} scope={scope}
        onAccessLost={onAccessLost} canOpenTask={canTasks}
        budgetRequest={!archived && workbenchAction(session, 'budget.write', scope) ? client.request : undefined} /> : null}
      {active === 'tasks' ? <div className="ag-stack">
        <DiagnosticsPage embedded resources={resources} route={route} scope={scope} session={session}
          onAccessLost={onAccessLost} canCompare={canAgents} canReadCosts={canCosts} />
        <ProjectNodeAvailability embedded request={client.request} scope={scope} />
        <p><a href={scopedHref('workflows', scope)}>查看工作流程執行</a></p>
      </div> : null}
      {active === 'rehearsal' && !archived ? <WorkbenchRehearsalPage embedded key={`${workspaceId}/${projectId}`}
        request={client.request} scope={scope} query={route.query} /> : null}
    </> : <Notice message="目前身分在此 Project 沒有可用的管理功能。" />}
  </>;
}

function ProjectSettings({ client, project, onSaved, reload }: {
  client: AdminClient; project: Project; onSaved: (project: Project) => void; reload: () => void;
}) {
  const [conflict, setConflict] = useState(false);
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const [projectMessage, setProjectMessage] = useState('');
  return <Panel title="Project 資訊">
    <AdminForm title="編輯基本資料" submit="儲存基本資料" success={projectMessage}
      onSave={async data => {
        const slug = field(data, 'slug');
        if (project.slug && slug !== project.slug && !window.confirm('變更後舊 Slug 立即失效，請同步更新 SDK 設定。確定儲存？')) return;
        setProjectMessage('');
        try {
          const saved = await client.updateProject(project.workspace_id, project.id, {
            slug: slug || null, name: field(data, 'name').trim(), background: field(data, 'background'),
          });
          onSaved(saved);
          setConflict(false);
        } catch (error) {
          if (error instanceof AdminError && error.status === 409) {
            reload();
            setConflict(true);
          }
          throw error;
        }
        setDirty(false);
        setProjectMessage('已儲存基本資料。');
      }}>
      {conflict && <p role="alert">版本衝突。請核對目前名稱 {project.name}、Slug {project.slug || '未設定'} 和背景 {project.background} 後再送出。</p>}
      <TextField label="Project ID" readOnly value={project.id} />
      <TextField label="Slug" name="slug" {...slugField} defaultValue={project.slug ?? ''} onChange={() => setDirty(true)} />
      <TextField label="名稱" name="name" defaultValue={project.name} onChange={() => setDirty(true)} required />
      <TextAreaField label="背景" name="background" defaultValue={project.background} onChange={() => setDirty(true)} rows={5} />
    </AdminForm>
  </Panel>;
}

const policyFields = [
  ['capabilities', '能力'],
  ['tools', '工具'],
  ['resource_pools', '資源池 ID'],
  ['model_ids', '模型 ID'],
] as const;

function readPolicy(data: FormData, prefix: string): Policy {
  return {
    capabilities: ids(data, `${prefix}capabilities`),
    tools: ids(data, `${prefix}tools`),
    resource_pools: ids(data, `${prefix}resource_pools`),
    model_ids: ids(data, `${prefix}model_ids`),
    max_concurrency: Number(field(data, `${prefix}max_concurrency`)),
    model_request_budget: Number(field(data, `${prefix}model_request_budget`)),
  };
}

function PolicyFields({ title, value, prefix, disabled, rateLimit }: {
  title: string; value: Policy; prefix: string; disabled?: boolean; rateLimit?: number;
}) {
  return <fieldset className="admin-policy-side ag-stack" disabled={disabled}>
    <legend>{title}</legend>
    <details><summary>進階允許清單（未設定即不允許）</summary>
      <p className="ag-hint">每行填一個識別碼，也可用逗號分隔。</p>
      {policyFields.map(([key, label]) => <TextAreaField key={key} label={`${title} · ${label}`} name={`${prefix}${key}`} rows={2}
        spellCheck={false} autoCapitalize="none" defaultValue={value[key]?.join('\n')} />)}
    </details>
    <div className="admin-numeric">
      <TextField label={`${title} · 併行上限`} name={`${prefix}max_concurrency`} type="number" min={0} step={1} required defaultValue={value.max_concurrency} />
      <TextField label={`${title} · 模型請求額度`} name={`${prefix}model_request_budget`} type="number" min={0} step={1} required defaultValue={value.model_request_budget} />
      {rateLimit === undefined ? null : <TextField label="平台上限 · 每秒請求數" name="limit_rate_limit_rps" type="number"
        min={0} step={1} max={Number.MAX_SAFE_INTEGER} required defaultValue={rateLimit} hint="0 表示不限。此值限制各 Key 可設定的每秒請求數。" />}
    </div>
  </fieldset>;
}

function ProjectPolicy({ client, project, onSaved, onReload, reloading, canWriteLimits, readOnly }: {
  client: AdminClient; project: Project; onSaved: (project: Project) => void; onReload: () => void; reloading: boolean;
  canWriteLimits: boolean; readOnly: boolean;
}) {
  const [success, setSuccess] = useState('');
  const [saving, setSaving] = useState(false);
  return <Panel title="政策與配額" actions={<Button compact disabled={reloading || saving} onClick={() => { setSuccess(''); onReload(); }}>載入目前政策</Button>}>
    <div className="admin-policy-info">
      <dl><div><dt>政策版本</dt><dd>{project.policy_version}</dd></div>
        <div><dt>已使用／已保留請求</dt><dd>{project.model_requests_used}／{project.model_requests_reserved}</dd></div></dl>
      <p className="ag-hint">啟用政策須在平台上限內。未設定時預設為 0，併行上限 0 暫停派工，模型請求額度 0 表示無可用次數。載入目前政策會重新讀取已儲存的版本。</p>
    </div>
    {reloading ? <p role="status">正在載入目前政策…</p> : readOnly ? <div className="admin-policy-grid">
      {([['平台上限', project.limits], ['啟用政策', project.policy]] as const).map(([title, value]) => <section key={title}>
        <h3>{title}</h3>
        <dl className="workbench-facts">
          <div><dt>併行上限</dt><dd>{value.max_concurrency}</dd></div>
          <div><dt>模型請求額度</dt><dd>{value.model_request_budget}</dd></div>
          {title === '平台上限' ? <div><dt>每秒請求數上限</dt><dd>{project.limits.rate_limit_rps || '不限'}</dd></div> : null}
          {policyFields.map(([key, label]) => <div key={key}><dt>{label}</dt><dd><IdentifierList values={value[key] ?? []} /></dd></div>)}
        </dl>
      </section>)}
    </div> :
      <AdminForm key={project.policy_version} title="編輯任務政策" submit="儲存政策" success={success} className="admin-form-wide"
        onConflictReload={onReload}
        onSave={async data => {
          setSuccess('');
          setSaving(true);
          try {
            const saved = await client.savePolicy(project.workspace_id, project.id, {
              expected_version: project.policy_version,
              limits: canWriteLimits ? { ...readPolicy(data, 'limit_'), rate_limit_rps: Number(field(data, 'limit_rate_limit_rps')) } : undefined,
              policy: readPolicy(data, 'policy_'),
            });
            onSaved(saved);
            setSuccess(`已儲存政策版本 ${saved.policy_version}。`);
          } finally {
            setSaving(false);
          }
        }}>
        <div className="admin-policy-grid">
          <PolicyFields title="平台上限" prefix="limit_" value={project.limits} disabled={!canWriteLimits} rateLimit={project.limits.rate_limit_rps ?? 0} />
          <PolicyFields title="啟用政策" prefix="policy_" value={project.policy} />
        </div>
      </AdminForm>}
  </Panel>;
}
