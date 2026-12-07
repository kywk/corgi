import { useCallback, useEffect, useState } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader, TaskProgress, TaskStatusBadge } from '@agent-gateway/ui';
import type { AgentResourceDelivery } from './agent-resource-metadata';
import { AdminError, readAgentConfig } from './api';
import type { AdminClient, AdminConnection, AdminScope, GatewayTask, Project } from './api';
import { DateTime, Panel, ReadFeedback, TextField, useAdminRead } from './components';
import { DetailHeader } from './workbench-shell';
import { useAccessRecovery } from './enterprise/scoped-client';
import { AgentResourceDeliveries, TaskAgentConfigurationPage } from './enterprise/task-agent-configuration';
import type { TaskAgentConfigurationResponse } from './enterprise/task-agent-configuration';
import { AttemptWorker } from './outbound-sessions-view';
import { adminHref, projectHref, scopeQuery, useRoute } from './routes';

export const taskReasons: Record<string, string> = {
  no_eligible_node: '等候符合 Project 授權和能力需求的節點。',
  capacity_exhausted: '可用節點的席位皆已用完。',
  project_concurrency_exhausted: 'Project 已達併行上限。',
  model_not_ready: '等待模型憑證與節點就緒。',
  model_budget_exhausted: 'Project 模型請求額度已用完。',
  model_cost_route_unavailable: '等待符合 Project 成本預算的受管模型路由。',
  agent_resources_not_ready: '等候可載入此任務 Agent 資源的節點。',
  resource_policy_host_not_ready: '等候具備此資源政策所需能力的核准節點。',
  resource_policy_load_required: '等待宿主完成固定內容載入回報。',
  resource_policy_emergency_disabled: '資源政策已緊急封鎖，任務操作或結果交付受阻。',
  resource_policy_step_failed: 'Gateway 未能驗證必要步驟。',
  resource_policy_result_mismatch: '結果與必要步驟的有效驗證不符。',
  resource_revoked: '任務引用的 Agent 資源版本已撤銷。',
  cancelled: '任務已取消。',
  policy_revoked: '此任務的執行授權已撤銷。',
  lease_expired: '執行租約已逾時。',
  execution_failed: '節點回報執行失敗。',
  input_required: '等候宿主提供補充輸入。',
  workflow_managed: '請到工作流程檢視此父任務的進度。',
};

function describeReason(task: GatewayTask) {
  return task.reason_code ? taskReasons[task.reason_code] ?? task.reason_code : undefined;
}

export const taskStatusLabels: Record<GatewayTask['status'], string> = {
  queued: '排隊中', running: '執行中', waiting_input: '等待補充', cancelling: '取消中',
  succeeded: '已完成', failed: '失敗', cancelled: '已取消',
};

function matchesQuery(query: string, values: (string | number | undefined)[]) {
  const keyword = query.trim().toLowerCase();
  return !keyword || values.some(value => value != null && String(value).toLowerCase().includes(keyword));
}

function ProjectFilter({ projects, value, onChange }: {
  projects: Project[]; value: string; onChange: (project: string) => void;
}) {
  return <Field label="篩選 Project">{control => <select {...control} name="project_id" value={value}
    onChange={event => onChange(event.currentTarget.value)}>
    <option value="">所有 Projects</option>
    {projects.map(project => <option key={project.id} value={project.id}>{project.name === project.id ? project.name : `${project.name} · ${project.id}`}</option>)}
  </select>}</Field>;
}

const taskPageSize = 50;
const taskRefreshMs = 3000;

type TaskWithResourceDelivery = GatewayTask & { agent_resource_delivery?: AgentResourceDelivery };

export function TasksPage({ client, id, scope, onAccessLost }: {
  client: Pick<AdminConnection, 'request'> & AdminClient; id: string; scope: AdminScope; onAccessLost: () => void;
}) {
  const { detail: view } = useRoute();
  const { project_id: scopedProject, workspace_id: workspace } = scope;
  const showConfiguration = Boolean(id && view === 'agent-configuration');
  const [projectFilter, setProject] = useState('');
  const project = scopedProject ?? projectFilter;
  const [status, setStatus] = useState<GatewayTask['status'] | ''>('');
  const [query, setQuery] = useState('');
  const [search, setSearch] = useState('');
  const [cursors, setCursors] = useState<string[]>([]);
  const keyword = query.trim().toLowerCase();
  const cursor = cursors[cursors.length - 1];
  useEffect(() => {
    if (keyword === search) return;
    const timer = setTimeout(() => {
      setSearch(keyword);
      setCursors([]);
    }, 250);
    return () => clearTimeout(timer);
  }, [keyword, search]);

  const projects = useAdminRead(client.projects, undefined, !id && !scopedProject);
  const readPage = useCallback((signal: AbortSignal) => client.tasks({ project, workspace, status, query: search, cursor, limit: taskPageSize }, signal),
    [client, project, workspace, status, search, cursor]);
  const resource = useAdminRead(readPage, taskRefreshMs, !id);
  const readTask = useCallback(async (signal: AbortSignal): Promise<TaskWithResourceDelivery | null> => {
    try {
      return await client.task(id, signal, { project_id: scopedProject, workspace_id: workspace });
    } catch (error) {
      if (error instanceof AdminError && error.status === 404) return null;
      throw error;
    }
  }, [client, id, scopedProject, workspace]);
  const detail = useAdminRead(readTask, taskRefreshMs, Boolean(id) && !showConfiguration);
  const readConfiguration = useCallback((taskId: string, scope: AdminScope, signal: AbortSignal) => {
    const params = new URLSearchParams();
    if (scope.project_id) params.set('project_id', scope.project_id);
    if (scope.workspace_id) params.set('workspace_id', scope.workspace_id);
    return client.request<TaskAgentConfigurationResponse>(
      `/tasks/${encodeURIComponent(taskId)}/agent-configuration${params.size ? `?${params}` : ''}`, { signal }, readAgentConfig);
  }, [client]);
  const denied = useAccessRecovery(resource.failure ?? detail.failure, onAccessLost);
  const queryScope = scopeQuery(scope);
  if (denied) return null;
  if (showConfiguration) return <TaskAgentConfigurationPage key={id} id={id} scope={scope} readConfiguration={readConfiguration}
    taskHref={adminHref('tasks', { id, query: queryScope })} onAccessLost={onAccessLost} />;

  const selected = detail.data;
  const tasks = resource.data?.tasks;
  const nextCursor = resource.data?.next_cursor;
  const canChangePage = !resource.loading && keyword === search;
  const hasFilter = Boolean(project || status || search);

  if (id) return <>
    <DetailHeader focusHeading title="任務明細" id={id} idLabel="任務 ID" backHref={adminHref('tasks', { query: queryScope })} backLabel="返回任務清單" />
    {selected !== null ? <ReadFeedback resource={detail} label="任務進度" /> : null}
    {selected ? <TaskProgress task={{
      id: selected.task_id, status: selected.status, reason: describeReason(selected),
      attempt: selected.attempt?.attempt_id, updatedAt: selected.updated_at,
    }} actions={<>
      {selected.agent_id ? <a href={adminHref('tasks', { id, detail: 'agent-configuration', query: scopeQuery(selected) })}>比對目前配置與任務快照</a> : null}
      <a href={projectHref(selected.project_id, 'policy')}>查看 Project 政策</a><Button compact disabled={detail.loading} onClick={detail.reload}>重新整理任務</Button>
    </>} /> : null}
    {selected?.attempt ? <AttemptWorker attempt={selected.attempt} /> : null}
    {selected?.agent_resource_delivery ? <AgentResourceDeliveries title="最近一次 Agent 資源下發" deliveries={[selected.agent_resource_delivery]} /> : null}
    {selected === null ? <EmptyState title="找不到這筆任務" text="確認任務 ID 或目前的 Project 存取權限。"
      action={<Button compact onClick={detail.reload}>重新整理任務</Button>} /> : null}
  </>;

  return <>
    <PageHeader title="Agent 任務" description="查看任務進度、等待原因及派工紀錄。" />
    <Panel title="任務清單" flush actions={<Button compact disabled={resource.loading} onClick={resource.reload}>重新整理任務</Button>}>
      <div className="ag-panel-body admin-filter-bar">{scopedProject ? null : <ProjectFilter projects={projects.data ?? []} value={project} onChange={value => {
        setProject(value);
        setCursors([]);
      }} />}
        <Field label="任務狀態">{control => <select {...control} value={status} onChange={event => {
          setStatus(event.currentTarget.value as GatewayTask['status'] | '');
          setCursors([]);
        }}>
          <option value="">所有狀態</option>
          {Object.entries(taskStatusLabels).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select>}</Field>
        <TextField label="搜尋任務" type="search" placeholder="任務 ID、能力或 Workspace" value={query}
          onChange={event => setQuery(event.currentTarget.value)} />
      </div>
      {projects.error ? <ReadFeedback resource={projects} label="Project 篩選選項" /> : null}
      {resource.error || (resource.loading && !tasks) ? <div className="ag-panel-body"><ReadFeedback resource={resource} label="任務" /></div> : null}
      {tasks?.length ? <DataTable caption="Agent 任務清單" className="admin-task-list">
        <thead><tr><th scope="col">任務</th><th scope="col">狀態</th><th scope="col">Project／Workspace</th><th scope="col">最後更新</th></tr></thead>
        <tbody>{tasks.map(task => <tr key={task.task_id} className={id === task.task_id ? 'admin-row-selected' : undefined}>
          <th scope="row"><a className="admin-row-link" href={adminHref('tasks', { id: task.task_id, query: queryScope })}>{task.capability}</a>
            <code className="admin-subline">{task.task_id}</code></th>
          <td><TaskStatusBadge status={task.status} />{task.reason_code ? <span className="admin-subline ag-hint">{describeReason(task)}</span> : null}</td>
          <td><code>{task.project_id}</code><code className="admin-subline">{task.workspace_id}</code></td>
          <td><DateTime value={task.updated_at} /></td>
        </tr>)}</tbody>
      </DataTable> : tasks ? <EmptyState title={hasFilter ? '沒有符合條件的任務' : '尚無任務'}
        text={hasFilter ? '調整 Project、任務狀態或搜尋文字。' : '宿主服務送出任務後，進度會在此更新。'} heading="h3" /> : null}
      <div className="ag-panel-body admin-pagination">
        <p className="ag-hint" role="status">第 {cursors.length + 1} 頁{tasks ? ` · 本頁 ${tasks.length} 筆` : ''}</p>
        <div className="ag-actions">
          <Button compact disabled={!cursors.length || !canChangePage} onClick={() => setCursors(previous => previous.slice(0, -1))}>上一頁</Button>
          <Button compact disabled={!nextCursor || !canChangePage}
            onClick={() => { if (nextCursor) setCursors(previous => [...previous, nextCursor]); }}>下一頁</Button>
        </div>
      </div>
    </Panel>
  </>;
}

const auditPageSize = 50;

export function AuditPage({ client, scope, onAccessLost }: { client: AdminClient; scope?: AdminScope; onAccessLost?: () => void }) {
  const projects = useAdminRead(client.projects, undefined, !scope);
  const [project, setProject] = useState('');
  const [cursors, setCursors] = useState([0]);
  const cursor = cursors[cursors.length - 1];
  const projectId = scope?.project_id ?? project;
  const workspaceId = scope?.workspace_id;
  const resource = useAdminRead(useCallback(signal => client.audit(projectId, cursor, auditPageSize, signal, workspaceId),
    [client, projectId, cursor, workspaceId]));
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  const [query, setQuery] = useState('');
  const events = resource.data;
  const visible = events?.filter(event => matchesQuery(query, [
    event.id, event.action, event.outcome, event.project_id, event.workspace_id,
    event.task_id, event.attempt_id, event.node_id, event.user_id, event.tool_id,
  ]));
  if (denied && onAccessLost) return null;
  return <>
    <PageHeader title="稽核紀錄" description="查詢 Gateway 操作、授權判定與執行結果代碼。" />
    <Panel title="事件清單" flush actions={<Button compact disabled={resource.loading} onClick={resource.reload}>重新整理稽核</Button>}>
      <div className="ag-panel-body admin-filter-bar">{scope ? null : <ProjectFilter projects={projects.data ?? []} value={project} onChange={value => { setProject(value); setCursors([0]); }} />}
        <TextField label="搜尋本頁事件" type="search" placeholder="操作、結果或識別碼" value={query}
          onChange={event => setQuery(event.currentTarget.value)} />
      </div>
      {projects.error ? <ReadFeedback resource={projects} label="Project 篩選選項" /> : null}
      <ReadFeedback resource={resource} label="稽核紀錄" />
      {events && visible ? <>
        {visible.length ? <DataTable caption="Gateway 稽核事件">
          <thead><tr><th scope="col">事件時間</th><th scope="col">操作／結果</th><th scope="col">Project／Workspace</th><th scope="col">關聯資料</th></tr></thead>
          <tbody>{visible.map(event => <tr key={event.id}>
            <th scope="row"><DateTime value={event.at} /><code className="admin-subline">#{event.id}</code></th>
            <td><code>{event.action}</code><code className="admin-subline">{event.outcome}</code></td>
            <td><code>{event.project_id ?? '—'}</code>{event.workspace_id ? <code className="admin-subline">{event.workspace_id}</code> : null}</td>
            <td>{event.user_id || event.task_id || event.attempt_id || event.node_id || event.tool_id || event.policy_version != null ? <details className="admin-details">
              <summary>查看識別碼</summary>
              <dl>{([
                ['使用者', event.user_id], ['任務', event.task_id], ['Attempt', event.attempt_id],
                ['節點', event.node_id], ['工具', event.tool_id], ['政策版本', event.policy_version],
              ] as const).map(([name, value]) => value != null ? <div key={name}><dt>{name}</dt><dd>{name === '任務' ?
                <a href={adminHref('tasks', { id: String(value), query: scopeQuery(scope ?? {}) })}><code>{value}</code></a> : <code>{value}</code>}</dd></div> : null)}</dl>
            </details> : <span className="ag-hint">—</span>}</td>
          </tr>)}</tbody>
        </DataTable> : <EmptyState title={query.trim() ? '本頁沒有符合條件的事件' : '此頁沒有稽核事件'} heading="h3" />}
        <div className="ag-panel-body admin-pagination">
          <p className="ag-hint" role="status">第 {cursors.length} 頁 · {query.trim() ? `符合 ${visible.length}／${events.length} 筆` : `${events.length} 筆`}</p>
          <div className="ag-actions">
            <Button compact disabled={cursors.length === 1 || resource.loading} onClick={() => setCursors(cursors.slice(0, -1))}>上一頁</Button>
            <Button compact disabled={events.length < auditPageSize || resource.loading}
              onClick={() => setCursors([...cursors, events[events.length - 1].id])}>下一頁</Button>
          </div>
        </div>
      </> : null}
    </Panel>
  </>;
}
