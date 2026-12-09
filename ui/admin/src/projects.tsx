import { ProjectListLink } from './project-list-link';
import { ProjectStatusLabel, ProjectStatusPanel } from './project-status';
import { ListSearch } from './list-search';
import { useCallback, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { AdminActor, AdminClient, AdminGrant, AdminRequest, Policy, Project, Workspace } from './api';
import { AgentResourcesPage } from './agent-resource-route';
import type { ResourceAccess } from './agent-resources-api';
import { DetailHeader } from './workbench-shell';
import { SectionNav } from './section-nav';
import { AdminForm, field, idHint, IdentifierList, identifier, ids, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from './components';
import { ProjectKeys } from './keys';
import { ProjectModels } from './models';
import { ProjectAgents } from './project-agents';
import { agentResourcesHref, projectHref } from './routes';
import type { EnterpriseResources, ScopedSession } from './enterprise/model';
import { hasGrant, platformRoles } from './enterprise/model';
import { useAccessRecovery } from './enterprise/scoped-client';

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

export function ProjectsPage({ client, platformAdmin }: { client: AdminClient; platformAdmin: boolean }) {
  const resource = useAdminRead(client.projects);
  const [creating, setCreating] = useState(false);
  const [query, setQuery] = useState('');
  const searchInput = useRef<HTMLInputElement>(null);
  const projects = resource.data ?? [];
  const term = query.trim().toLowerCase();
  const visible = projects.filter(project =>
    project.name.toLowerCase().includes(term) || project.id.toLowerCase().includes(term));
  const enabled = projects.filter(project => project.policy.max_concurrency > 0).length;
  const totalUsed = projects.reduce((sum, project) => sum + project.model_requests_used, 0);
  return <>
    <PageHeader title="Projects" description="管理各產品的 Workspace、任務政策與服務憑證。"
      actions={platformAdmin ? <Button variant="primary" onClick={() => setCreating(!creating)} aria-expanded={creating}>新增 Project</Button> : undefined} />
    {creating ? <Panel title="新增 Project">
      <AdminForm title="Project 基本資料" submit="建立 Project" onCancel={() => setCreating(false)} onSave={async data => {
        const project = await client.createProject({ id: field(data, 'id'), name: field(data, 'name').trim(), background: field(data, 'background') });
        window.location.hash = projectHref(project.id);
      }}>
        <TextField label="Project ID" name="id" required hint={idHint} {...identifier} />
        <TextField label="名稱" name="name" required />
        <TextAreaField label="背景" name="background" rows={4} hint="提供給 Agent 的工作背景。授權範圍另由任務政策設定。" />
      </AdminForm>
    </Panel> : null}
    <ReadFeedback resource={resource} label="Projects" />
    {resource.data ? <>
      <dl className="project-summary" aria-label="Project 總覽">
        <div><dt>Project 總數</dt><dd>{number.format(projects.length)}</dd></div>
        <div><dt>已開放派工</dt><dd>{number.format(enabled)}</dd></div>
        <div><dt>已使用模型請求</dt><dd>{number.format(totalUsed)} <small>次</small></dd></div>
      </dl>
      <Panel title="Project 清單" flush actions={<Button compact disabled={resource.loading} onClick={resource.reload}>重新整理</Button>}>
        {projects.length ? <>
          <ListSearch entity="Project" query={query} onChange={setQuery} inputRef={searchInput}
            matches={visible.length} total={projects.length} />
          {visible.length ? <DataTable caption="Project 清單" className="project-table">
            <thead><tr><th scope="col">Project</th><th scope="col">狀態</th><th scope="col">政策版本</th><th scope="col">派工上限</th><th scope="col">模型請求</th></tr></thead>
            <tbody>{visible.map(project => <tr key={project.id}>
              <td><ProjectListLink {...project} href={projectHref(project.id)} /></td>
              <td>{project.status ? <ProjectStatusLabel status={project.status} /> : '—'}</td>
              <td>v{project.policy_version}</td>
              <td>{project.policy.max_concurrency ? `${number.format(project.policy.max_concurrency)} 席` : <StatusBadge>暫停派工</StatusBadge>}</td>
              <td><ProjectQuota project={project} /></td>
            </tr>)}</tbody>
          </DataTable> : <EmptyState title="找不到符合的 Project" text="請試試其他名稱或 ID。" heading="h3"
            action={<Button compact onClick={() => { setQuery(''); searchInput.current?.focus(); }}>清除搜尋</Button>} />}
        </> : <EmptyState title="尚無 Project" text={platformAdmin ? '新增 Project 後即可綁定 Workspace 並設定任務政策。' : '請向平台管理者確認 Project 授權。'} heading="h3" />}
      </Panel>
    </> : null}
  </>;
}

const projectTabs = [
  ['workspaces', '基本資料與 Workspace', 'projects'],
  ['agents', 'Agent 分配', 'company-agents'],
  ['agent-resources', 'Harness 與 Skill', 'agent-resources'],
  ['policy', '政策與配額', 'shield'],
  ['keys', 'API Keys', 'key'],
  ['models', '模型', 'model'],
] as const;

export function ProjectPageHeader({ title, id, backHref }: { title: string; id?: string; backHref: string }) {
  return <DetailHeader title={title} id={id} backHref={backHref} backLabel="返回 Project 清單" idLabel="Project ID" />;
}

export function ProjectPage({ client, id, detail, platformAdmin, workspaceId, enterprise, session, onAccessLost, resourceLibrary,
  readOnly = false }: {
  client: AdminClient; id: string; detail?: string; platformAdmin: boolean; workspaceId?: string;
  enterprise?: EnterpriseResources; session?: ScopedSession; onAccessLost?: () => void;
  resourceLibrary?: { request: AdminRequest; access: ResourceAccess; actor?: AdminActor };
  readOnly?: boolean;
}) {
  const resource = useAdminRead(useCallback(signal => client.project(id, signal), [client, id]));
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  const project = resource.data;
  const archived = project?.status === 'archived';
  const canChangeStatus = !readOnly && (session ? hasGrant(session.grants, platformRoles, { project_id: id }) : platformAdmin);
  const tabs = projectTabs.filter(([tab]) => (platformAdmin || tab !== 'models') && (resourceLibrary || tab !== 'agent-resources') &&
    (!readOnly || tab === 'policy' || tab === 'workspaces') && (!archived || tab !== 'agents' && tab !== 'agent-resources'));
  const active = tabs.find(([tab]) => tab === detail)?.[0] ?? (workspaceId && !readOnly && !archived ? 'agents' : 'workspaces');
  if (denied && onAccessLost) return null;
  return <>
    <ProjectPageHeader title={project?.name ?? id} id={enterprise ? undefined : id} backHref={enterprise ? '#projects?all=1' : '#projects'} />
    <ReadFeedback resource={resource} label="Project" />
    {project?.status ? <ProjectStatusPanel project={project} status={project.status} client={client} editable={canChangeStatus}
      onSaved={resource.replace} onReload={resource.reload} /> : null}
    {project || active === 'agent-resources' ? <>
      <SectionNav label="Project 設定分頁" items={tabs.map(([tab, label, icon]) => ({
        label, icon, href: projectHref(id, tab, tab === 'agents' ? workspaceId : undefined), current: active === tab,
      }))} />
      {active === 'agent-resources' && resourceLibrary ? <AgentResourcesPage {...resourceLibrary} projectId={id} grants={session?.grants} /> : null}
      {active === 'workspaces' && project ? readOnly || archived ? <Panel title="Project 資訊">
        <dl className="workbench-facts"><div><dt>名稱</dt><dd>{project.name}</dd></div>
          <div><dt>背景</dt><dd className="resource-preserve">{project.background}</dd></div></dl>
      </Panel> : <ProjectSettings client={client} project={project} onSaved={resource.replace} platformAdmin={platformAdmin} /> : null}
      {active === 'agents' ? <ProjectAgents client={client} projectId={id} platformAdmin={platformAdmin}
        workspaceId={workspaceId} enterprise={enterprise} session={session} onAccessLost={onAccessLost} /> : null}
      {active === 'policy' && project ? <ProjectPolicy client={client} project={project} onSaved={resource.replace} onReload={resource.reload}
        reloading={resource.loading} platformAdmin={platformAdmin} readOnly={readOnly || archived} /> : null}
      {active === 'keys' && project ? <ProjectKeys key={archived ? 'archived' : 'editable'} client={client} project={project} platformAdmin={platformAdmin && !workspaceId}
        workspaceId={workspaceId} session={session} /> : null}
      {active === 'models' ? <ProjectModels client={client} projectId={id} providerCatalog={Boolean(session?.workbench)} readOnly={archived} /> : null}
    </> : null}
  </>;
}

export function ProjectResourceLibrary({ projectId, projectName, ...library }: {
  projectId: string; projectName?: string; request: AdminRequest; access: ResourceAccess; actor?: AdminActor; grants: AdminGrant[];
}) {
  return <>
    <ProjectPageHeader title={projectName ?? projectId} id={projectId} backHref="#projects?all=1" />
    <SectionNav label="Project 設定分頁" items={[{
      label: 'Harness 與 Skill', icon: 'agent-resources', href: agentResourcesHref(projectId), current: true,
    }]} />
    <AgentResourcesPage {...library} projectId={projectId} />
  </>;
}

function ProjectSettings({ client, project, onSaved, platformAdmin }: {
  client: AdminClient; project: Project; onSaved: (project: Project) => void; platformAdmin: boolean;
}) {
  const resource = useAdminRead(useCallback(signal => client.workspaces(project.id, signal), [client, project.id]));
  const [editing, setEditing] = useState<Workspace | 'new'>();
  const [message, setMessage] = useState('');
  const [projectMessage, setProjectMessage] = useState('');
  return <div className="admin-split">
    <Panel title="Workspace" flush actions={<Button compact variant="primary" disabled={Boolean(editing || resource.loading || resource.error || (!platformAdmin && !project.limits.workspace_ids.length))}
      onClick={() => { setEditing('new'); setMessage(''); }}>綁定 Workspace</Button>}>
      {editing ? <div className="ag-panel-body admin-inline-editor">
        <WorkspaceForm key={editing === 'new' ? 'new' : editing.id} workspace={editing === 'new' ? undefined : editing}
          onCancel={() => setEditing(undefined)} onSave={async (id, values) => {
            const createOnly = editing === 'new';
            const saved = await client.saveWorkspace(project.id, id, values, createOnly);
            const workspaces = resource.data ?? [];
            resource.replace(createOnly ? [...workspaces, saved] : workspaces.map(item => item.id === saved.id ? saved : item));
            setEditing(undefined);
            setMessage(`已儲存 Workspace「${saved.name}」。`);
          }} />
      </div> : null}
      {message ? <p className="admin-table-feedback admin-success" role="status">{message}</p> : null}
      {resource.error || (resource.loading && !resource.data) ? <div className="ag-panel-body"><ReadFeedback resource={resource} label="Workspace" /></div> : null}
      {resource.data?.length ? <DataTable caption="綁定的 Workspace" className="workspace-table">
        <thead><tr><th scope="col">Workspace</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
        <tbody>{resource.data.map(workspace => <tr key={workspace.id}>
          <td><strong>{workspace.name}</strong></td>
          <td><StatusBadge tone={workspace.enabled ? 'success' : 'neutral'}>{workspace.enabled ? '已啟用' : '已停用'}</StatusBadge></td>
          <td>{platformAdmin || project.limits.workspace_ids.includes(workspace.id) ? <Button compact disabled={Boolean(editing || resource.error)} aria-label={`編輯 Workspace ${workspace.id}`} onClick={() => { setEditing(workspace); setMessage(''); }}>編輯</Button> : null}</td>
        </tr>)}</tbody>
      </DataTable> : resource.data && !editing ? <EmptyState title="尚未綁定 Workspace" text="綁定後可在任務政策中啟用該 Workspace。" heading="h3" /> : null}
    </Panel>
    <Panel title="Project 資訊">
      <AdminForm title="編輯基本資料" submit="儲存基本資料" success={projectMessage}
        onSave={async data => {
          setProjectMessage('');
          onSaved(await client.updateProject(project.id, { name: field(data, 'name').trim(), background: field(data, 'background') }));
          setProjectMessage('已儲存基本資料。');
        }}>
        <TextField label="名稱" name="name" defaultValue={project.name} required />
        <TextAreaField label="背景" name="background" defaultValue={project.background} rows={5} />
      </AdminForm>
    </Panel>
  </div>;
}

function WorkspaceForm({ workspace, onCancel, onSave }: {
  workspace?: Workspace;
  onCancel: () => void;
  onSave: (id: string, values: Pick<Workspace, 'name' | 'enabled'>) => Promise<void>;
}) {
  return <AdminForm title={workspace ? `編輯 ${workspace.id}` : '綁定新 Workspace'} submit="儲存 Workspace" onCancel={onCancel}
    onSave={data => onSave(workspace?.id ?? field(data, 'id'), {
      name: field(data, 'name').trim(), enabled: data.has('enabled'),
    })}>
    {workspace ? null : <TextField label="Workspace ID" name="id" required hint={idHint} {...identifier} />}
    <TextField label="名稱" name="name" required defaultValue={workspace?.name} />
    <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={workspace?.enabled ?? true} />啟用 Workspace</label>
  </AdminForm>;
}

const policyFields = [
  ['workspace_ids', 'Workspace ID'],
  ['capabilities', '能力'],
  ['tools', '工具'],
  ['resource_pools', '資源池 ID'],
  ['model_ids', '模型 ID'],
] as const;

function readPolicy(data: FormData, prefix: string): Policy {
  return {
    workspace_ids: ids(data, `${prefix}workspace_ids`),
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
    <p className="ag-hint">每行填一個識別碼，也可用逗號分隔。</p>
    {policyFields.map(([key, label]) => <TextAreaField key={key} label={`${title} · ${label}`} name={`${prefix}${key}`} rows={2}
      spellCheck={false} autoCapitalize="none" defaultValue={value[key]?.join('\n')} />)}
    <div className="admin-numeric">
      <TextField label={`${title} · 併行上限`} name={`${prefix}max_concurrency`} type="number" min={0} step={1} required defaultValue={value.max_concurrency} />
      <TextField label={`${title} · 模型請求額度`} name={`${prefix}model_request_budget`} type="number" min={0} step={1} required defaultValue={value.model_request_budget} />
      {rateLimit === undefined ? null : <TextField label="平台上限 · 每秒請求數" name="limit_rate_limit_rps" type="number"
        min={0} step={1} max={Number.MAX_SAFE_INTEGER} required defaultValue={rateLimit} hint="0 表示不限。此值限制各 Key 可設定的每秒請求數。" />}
    </div>
  </fieldset>;
}

function ProjectPolicy({ client, project, onSaved, onReload, reloading, platformAdmin, readOnly }: {
  client: AdminClient; project: Project; onSaved: (project: Project) => void; onReload: () => void; reloading: boolean;
  platformAdmin: boolean; readOnly: boolean;
}) {
  const [success, setSuccess] = useState('');
  const [saving, setSaving] = useState(false);
  return <Panel title="政策與配額" actions={<Button compact disabled={reloading || saving} onClick={() => { setSuccess(''); onReload(); }}>載入目前政策</Button>}>
    <div className="admin-policy-info">
      <dl><div><dt>政策版本</dt><dd>{project.policy_version}</dd></div>
        <div><dt>已使用／已保留請求</dt><dd>{project.model_requests_used}／{project.model_requests_reserved}</dd></div></dl>
      <p className="ag-hint">啟用政策須在平台上限內。併行上限為 0 時暫停派工。載入目前政策會重新讀取已儲存的版本。</p>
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
            const saved = await client.savePolicy(project.id, {
              expected_version: project.policy_version,
              limits: platformAdmin ? { ...readPolicy(data, 'limit_'), rate_limit_rps: Number(field(data, 'limit_rate_limit_rps')) } : undefined,
              policy: readPolicy(data, 'policy_'),
            });
            onSaved(saved);
            setSuccess(`已儲存政策版本 ${saved.policy_version}。`);
          } finally {
            setSaving(false);
          }
        }}>
        <div className="admin-policy-grid">
          <PolicyFields title="平台上限" prefix="limit_" value={project.limits} disabled={!platformAdmin} rateLimit={project.limits.rate_limit_rps ?? 0} />
          <PolicyFields title="啟用政策" prefix="policy_" value={project.policy} />
        </div>
      </AdminForm>}
  </Panel>;
}
