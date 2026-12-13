import { useCallback, useEffect, useMemo, useRef } from 'react';
import type { FormEvent, ReactNode, RefObject } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader, StatusBadge, TaskStatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminScope, AdminSession, GatewayTask } from '../api';
import { DateTime, field, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { DetailHeader } from '../workbench/workbench-shell';
import { taskReasons, taskStatusLabels } from '../operations';
import { AttemptWorker } from '../outbound-sessions/outbound-sessions-view';
import { adminHref, projectHref, scopeQuery } from '../routes';
import type { AdminRoute } from '../routes';
import { isRudyModelReason, RudyEntry, useRudyPageContext } from '../rudy/rudy-context';
import { workbenchAction } from '../workbench/workbench-auth';
import { lifecycleFieldLabels } from './agent-lifecycle';
import type { DiagnosticAttempt, DiagnosticEvent, EnterpriseResources, TaskDiagnostics, TaskReadiness } from './model';
import { agentFilter, agentFilterQuery, OverviewDrilldownHeader, overviewReturn, utcBoundary } from './overview-links';
import { useAccessRecovery } from './scoped-client';
import { PolicyLoadReceipt, PolicyStepEvidence } from '../agent-resource-policy/runtime';
import { ResourceEntry, TaskAgentConfigurationPage } from './task-agent-configuration';
import { count, money } from './costs';
import type { AuditExportFilters } from '../workbench/workbench-api';

const pageSize = 50;
const pollMs = 3000;
const outcomeLabels: Record<string, string> = { ok: '完成', blocked: '受阻', denied: '遭拒', failed: '失敗', unknown: '未知' };
const actionLabels: Record<string, string> = {
  'task.create': '送出任務', 'task.queue': '排隊原因更新', 'task.stop': '停止任務',
  'attempt.claim': '領取任務', 'attempt.finish': '執行結束', 'policy.evaluate': '政策判定',
  'tool.grant': '工具授權', 'tool.consume': '工具使用', 'model.request': '送出模型請求',
  'model.result': '模型結果', 'model.reserve': '保留模型額度', 'model.settle': '結算模型用量',
  'revision.approve': '核准版本', 'revision.reject': '駁回版本', 'revision.publish': '發布版本',
  'revision.rollback': '回復版本', 'auth.login': '管理登入',
  'revision.draft.create': '建立草稿', 'revision.draft.update': '更新草稿',
};
const reasonLabels: Record<string, string> = {
  ...taskReasons, accepted: '已受理', claimed: '已領取', succeeded: '已成功',
  policy_allowed: '政策已放行', policy_denied: '政策拒絕操作', reserved: '已保留額度',
  failed: '執行失敗', approved: '已核准', rejected: '已駁回', published: '已發布', restored: '已回復',
};

type Query = Record<string, string | undefined>;

const metadataInput = { maxLength: 128, autoCapitalize: 'none', spellCheck: false } as const;
const metadataPattern = /^[\p{L}\p{N}._:\- ]{1,128}$/u;
function metadata(value: string | null) {
  const text = value?.trim();
  return text && metadataPattern.test(text) && !/^(gw_|sk-|bearer\s)/i.test(text) ? text : undefined;
}

function applyMetadataInput(input: HTMLInputElement) {
  const value = input.value.trim();
  input.setCustomValidity(!value || metadata(value) ? '' : '請填入事件名稱、識別碼或代碼。');
}

const metadataField = { ...metadataInput, onInput: (event: FormEvent<HTMLInputElement>) => applyMetadataInput(event.currentTarget) };
const scopedQuery = (scope: AdminScope) => ({ ...scopeQuery(scope), all: scope.workspace_id ? undefined : '1' });
const reasonLabel = (reason?: string | null) => reason && (reasonLabels[reason] ?? reason);
const executionLabels = { production: '正式執行', rehearsal: '調度演練', evaluation: '版本試跑' };

function taskTarget(task: GatewayTask) {
  if (task.target) return `${task.target.type === 'group' ? 'Group' : 'Agent'} · ${task.target.id}`;
  return task.agent_id || task.capability;
}

function formatDuration(duration: number) {
  if (duration < 1000) return '< 1 秒';
  const seconds = Math.floor(duration / 1000);
  return seconds < 60 ? `${seconds} 秒` : `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒`;
}

function KeyValues({ fields }: { fields: [string, ReactNode][] }) {
  return <dl className="enterprise-values">{fields.map(([label, value]) => value == null || value === '' ? null
    : <div key={label}><dt>{label}</dt><dd>{typeof value === 'string' ? <code>{value}</code> : value}</dd></div>)}</dl>;
}

function Outcome({ value }: { value: string }) {
  return <StatusBadge tone={value === 'ok' ? 'success' : value === 'denied' || value === 'failed' ? 'danger' : value === 'blocked' ? 'active' : 'neutral'}>
    {outcomeLabels[value] ?? value}
  </StatusBadge>;
}

function LiveRead({ resource, label }: {
  resource: { loading: boolean; data?: unknown; error?: string; updatedAt?: string; reload: () => void };
  label: string;
}) {
  return <>
    <ReadFeedback resource={resource} label={label} />
    {resource.error && resource.updatedAt ? <p className="ag-hint">
      顯示最近一次成功取得的資料。更新時間 <DateTime value={resource.updatedAt} />
    </p> : null}
  </>;
}

function CursorLinks({ cursor, next, loading, failure, href, count }: {
  cursor?: string; next?: string; loading: boolean; failure?: unknown;
  href: (cursor?: string) => string; count?: number;
}) {
  const previous = useRef(new Map<string, string | undefined>());
  const expired = failure instanceof AdminError && failure.status === 410;
  const back = cursor && previous.current.has(cursor) ? previous.current.get(cursor) : undefined;
  return <div className="ag-panel-body admin-pagination">
    {count != null ? <p className="ag-hint" role="status">本頁 {count} 筆</p> : null}
    <div className="ag-actions">
      {cursor && (expired || !loading) ? <a href={href(back)}>{back ? '上一頁' : '回到第一頁'}</a> : null}
      {next && !loading && !failure ? <a href={href(next)} onClick={() => previous.current.set(next, cursor)}>下一頁</a> : null}
    </div>
  </div>;
}

function taskQuery(query: URLSearchParams) {
  const status = query.get('status');
  const execution = query.get('execution_kind');
  const target = query.get('target_type');
  return {
    q: metadata(query.get('q')),
    status: status && Object.hasOwn(taskStatusLabels, status) ? status as GatewayTask['status'] : undefined,
    reason_code: metadata(query.get('reason_code')),
    ...agentFilterQuery(agentFilter(query)),
    from: query.get('from') || undefined,
    before: query.get('before') || undefined,
    view: query.get('view') === 'statistics' ? 'statistics' as const : undefined,
    target_id: metadata(query.get('target_id')),
    target_type: target === 'agent' || target === 'group' ? target : undefined,
    effective_agent_id: metadata(query.get('effective_agent_id')),
    execution_kind: execution && Object.hasOwn(executionLabels, execution) ? execution : undefined,
    return_to: overviewReturn(query),
  };
}

export function DiagnosticsPage({ resources, route, scope, session, onAccessLost, canCompare = false, canReadCosts = false, embedded = false }: {
  resources: EnterpriseResources; route: AdminRoute; scope: AdminScope; session: AdminSession;
  onAccessLost: () => void; canCompare?: boolean; canReadCosts?: boolean; embedded?: boolean;
}) {
  const focusTask = useRef<string | null>(null);
  useEffect(() => {
    if (route.id && !embedded) focusTask.current = route.id;
  }, [route.id, embedded]);
  const filters = taskQuery(route.query);
  const targetPage: AdminRoute['page'] = embedded && scope.project_id ? 'projects' : 'tasks';
  const taskLinkHref = (id: string, query: Query, detail?: string) => embedded && scope.project_id
    ? adminHref('tasks', { id, detail, query: { ...scopeQuery(scope), ...query } })
    : adminHref('tasks', { id, detail, query });
  const listHref = embedded && scope.project_id
    ? projectHref({ workspace_id: scope.workspace_id!, project_id: scope.project_id }, 'tasks', filters)
    : adminHref('tasks', { query: { ...scopedQuery(scope), ...filters, cursor: route.query.get('cursor') ?? undefined } });
  const shared = { ...scopedQuery(scope), ...filters };
  const cursor = route.query.get('cursor') ?? undefined;
  const traceCursor = route.query.get('trace_cursor') ?? undefined;
  if (!embedded && route.id && route.detail === 'agent-configuration') return <TaskAgentConfigurationPage key={route.id} id={route.id} scope={scope}
    readConfiguration={resources.taskAgentConfiguration} onAccessLost={onAccessLost}
    taskHref={adminHref('tasks', { id: route.id, query: { ...shared, cursor, trace_cursor: traceCursor } })} />;
  if (!embedded && route.id) return <TaskDetail key={route.id} id={route.id} scope={scope} canCompare={canCompare} canReadCosts={canReadCosts}
    resources={resources} onAccessLost={onAccessLost} session={session} listHref={listHref} query={shared}
    cursor={traceCursor} listCursor={cursor} />;
  return <TaskList key={JSON.stringify(filters)} scope={scope} resources={resources}
    filters={filters} cursor={cursor} focusTask={focusTask} onAccessLost={onAccessLost}
    embedded={embedded} targetPage={targetPage} taskLinkHref={taskLinkHref} />;
}

function TaskList({ scope, resources, filters, cursor, focusTask, onAccessLost, embedded, targetPage, taskLinkHref }: {
  scope: AdminScope; resources: EnterpriseResources; filters: ReturnType<typeof taskQuery>;
  cursor?: string; focusTask: RefObject<string | null>; onAccessLost: () => void;
  embedded: boolean; targetPage: AdminRoute['page']; taskLinkHref: (id: string, query: Query) => string;
}) {
  const { project_id: project, workspace_id: workspace } = scope;
  const { q, status, reason_code: reason, agent_id: agent, unassigned, from, before, view, return_to: returnTo,
    target_id: targetId, target_type: targetType, execution_kind: executionKind, effective_agent_id: effectiveAgentId } = filters;
  const agentId = unassigned ? '' : agent;
  const read = useCallback((signal: AbortSignal) => resources.tasks({
    workspace, project: workspace ? project : undefined, status: status ?? '', query: q ?? '', reason, agentId, from, before, view, cursor, limit: pageSize,
    targetId, targetType, executionKind, effectiveAgentId,
  }, signal), [resources, workspace, project, status, q, reason, agentId, from, before, view, cursor,
    targetId, targetType, executionKind, effectiveAgentId]);
  const result = useAdminRead(read, pollMs);
  const returnLink = useRef<HTMLAnchorElement>(null);
  useEffect(() => {
    const link = returnLink.current;
    if (!link || !focusTask.current) return;
    const frame = requestAnimationFrame(() => {
      link.focus();
      focusTask.current = null;
    });
    return () => cancelAnimationFrame(frame);
  }, [result.data, focusTask]);
  const denied = useAccessRecovery(result.failure, onAccessLost);
  const shared = embedded ? filters : { ...scopedQuery(scope), ...filters };
  const routeOpts = (nextQuery: Query) => embedded && scope.project_id
    ? { id: scope.project_id, detail: 'tasks', query: { workspace_id: workspace, ...nextQuery } }
    : { query: nextQuery };
  const operations = Boolean(workspace || targetId || targetType || executionKind || effectiveAgentId ||
    result.data?.tasks.some(task => task.execution_kind !== undefined));
  function apply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    window.location.hash = adminHref(targetPage, routeOpts({
      ...shared, q: metadata(field(values, 'q')), status: field(values, 'status'), reason_code: field(values, 'reason_code'),
      target_type: field(values, 'target_type'), target_id: field(values, 'target_id'),
      effective_agent_id: field(values, 'effective_agent_id'), execution_kind: field(values, 'execution_kind'),
    }));
  }
  if (denied) return null;
  return <>
    {!embedded ? <OverviewDrilldownHeader returnTo={returnTo} title="Agent 任務" description="依原因找到正在等待或執行失敗的任務。" /> : null}
    {agentId && view !== 'statistics' ? <p className="ag-hint">Agent <code>{agentId}</code> · <a href={adminHref(targetPage, routeOpts({
      ...shared, agent_id: undefined,
    }))}>清除 Agent 篩選</a></p> : null}
    {view === 'statistics' ? <p className="ag-hint">
      依 UTC 建立時間篩選{from ? `，自 ${utcBoundary(from)}（含）` : ''}{before ? ` 至 ${utcBoundary(before)}（不含）` : ''}
      {agentId !== undefined ? <> · Agent <code>{agentId || '未指定'}</code></> : null}
    </p> : null}
    <Panel title="任務清單" flush actions={<Button compact disabled={result.loading} onClick={result.reload}>重新整理任務</Button>}>
      <search className="ag-panel-body"><form aria-label="任務篩選" className="ag-stack" method="get" action="#tasks" onSubmit={apply}>
        <div className="admin-filter-bar enterprise-filters">
        <TextField label="搜尋任務" type="search" name="q" defaultValue={q} placeholder="任務 ID、能力或 Workspace" {...metadataField} />
        <Field label="任務狀態">{control => <select {...control} name="status" defaultValue={status ?? ''}>
          <option value="">所有狀態</option>
          {Object.entries(taskStatusLabels).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select>}</Field>
        <Field label="任務原因">{control => <select {...control} name="reason_code" defaultValue={reason ?? ''}>
          <option value="">所有原因</option>
          {Object.entries(taskReasons).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select>}</Field>
        <Button type="submit" variant="primary">套用篩選</Button>
        </div>
        {operations ? <details className="admin-details" open={targetId || targetType || executionKind || effectiveAgentId ? true : undefined}>
          <summary>目標與執行類型</summary>
          <div className="admin-filter-bar enterprise-filters">
            <Field label="目標類型">{control => <select {...control} name="target_type" defaultValue={targetType ?? ''}>
              <option value="">全部</option><option value="agent">Agent</option><option value="group">Group</option>
            </select>}</Field>
            <TextField label="目標 ID" name="target_id" defaultValue={targetId} {...metadataField} />
            <TextField label="實際 Agent ID" name="effective_agent_id" defaultValue={effectiveAgentId} {...metadataField} />
            <Field label="執行類型">{control => <select {...control} name="execution_kind" defaultValue={executionKind ?? ''}>
              <option value="">全部</option>
              {Object.entries(executionLabels).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
            </select>}</Field>
          </div>
        </details> : null}
      </form></search>
      <LiveRead resource={result} label="任務" />
      {result.data?.tasks.length ? <DataTable caption="Agent 任務清單" className="enterprise-task-list">
        <thead><tr><th scope="col">任務目標</th><th scope="col">狀態／原因</th><th scope="col">實際 Agent／模型</th>
          <th scope="col">Project／Workspace</th><th scope="col">最後更新</th><th scope="col">耗時／已回報 Token</th></tr></thead>
        <tbody>{result.data.tasks.map(task => {
          const execution = task.execution_summary;
          const model = [execution?.provider_id, execution?.model_id].filter(Boolean).join('／');
          const input = execution?.input_tokens ?? null;
          const output = execution?.output_tokens ?? null;
          const usage = input === null && output === null ? '—' : `輸入 ${count(input)}／輸出 ${count(output)}`;
          return <tr key={task.task_id}>
            <th scope="row"><a className="admin-row-link" href={taskLinkHref(task.task_id, { ...shared, cursor })}
              ref={focusTask.current === task.task_id ? returnLink : undefined}>{taskTarget(task)}</a><code className="admin-subline">{task.task_id}</code></th>
            <td><TaskStatusBadge status={task.status} />
              {task.reason_code ? <span className="admin-subline">{reasonLabel(task.reason_code)}</span> : null}</td>
            <td><code>{task.effective_agent_id ?? '—'}</code><code className="admin-subline">{model || '—'}</code>
              {task.execution_kind ? <small className="admin-subline">{executionLabels[task.execution_kind]}</small> : null}</td>
            <td><code>{task.project_id}</code>
              <code className="admin-subline">{task.workspace_id}</code></td>
            <td><DateTime value={task.updated_at} /></td>
            <td className="enterprise-task-metrics">
              {execution?.duration_ms == null ? '—' : `${execution.duration_ms.toLocaleString('zh-TW')} ms`}
              <small className="admin-subline">{usage}</small>
            </td>
          </tr>;
        })}</tbody>
      </DataTable> : result.data ? <EmptyState title={Object.values(filters).some(Boolean) ? '沒有符合條件的任務' : '此範圍尚無任務'}
        text={Object.values(filters).some(Boolean) ? '調整篩選條件或選擇其他已授權範圍。' : '宿主送出任務後，進度會在此更新。'}
        heading="h3" action={Object.values(filters).some(Boolean) ? <a href={adminHref(targetPage, routeOpts(embedded ? {} : scopedQuery(scope)))}>清除篩選</a> : null} /> : null}
      <CursorLinks cursor={cursor} next={result.data?.next_cursor} loading={result.loading} failure={result.failure}
        count={result.data?.tasks.length} href={next => adminHref(targetPage, routeOpts({ ...shared, cursor: next }))} />
    </Panel>
  </>;
}

function TaskDetail({ id, scope, resources, session, onAccessLost, listHref, query, cursor, listCursor, canCompare, canReadCosts }: {
  id: string; scope: AdminScope; resources: EnterpriseResources; session: AdminSession; canCompare: boolean; canReadCosts: boolean;
  onAccessLost: () => void; listHref: string; query: Query; cursor?: string; listCursor?: string;
}) {
  const { project_id: project, workspace_id: workspace } = scope;
  const read = useCallback(async (signal: AbortSignal) => {
    const queryScope = { workspace_id: workspace, project_id: workspace ? project : undefined };
    const result = resources.diagnostics
      ? await resources.diagnostics(id, queryScope, cursor, signal)
      : { task: await resources.task(id, signal, queryScope), config: {}, events: [], attempts: [], partial: true };
    if ((workspace && result.task.workspace_id !== workspace) || (project && result.task.project_id !== project)) {
      throw new AdminError(404, 'not_found');
    }
    return result;
  }, [resources, id, workspace, project, cursor]);
  const result = useAdminRead(read, pollMs);
  const denied = useAccessRecovery(result.failure, onAccessLost);
  const diagnostics = result.data;
  const task = diagnostics?.task;
  const queue = diagnostics?.queue;
  const reason = queue?.reason_code ?? task?.reason_code;
  const taskWorkspace = task?.workspace_id ?? workspace;
  const taskProject = task?.project_id ?? project;
  const taskId = task?.task_id;
  const rudySource = useMemo(() => !denied && taskId ? {
    scope: { workspace_id: taskWorkspace, project_id: taskProject }, taskId,
    reasonCode: reason || undefined,
  } : undefined, [denied, taskId, taskWorkspace, taskProject, reason]);
  useRudyPageContext(rudySource);
  if (denied) return null;
  const comparisonHref = (task?.effective_agent_id || task?.agent_id) && resources.taskAgentConfiguration &&
    (canCompare || task && (workbenchAction(session, 'settings.read', task) || workbenchAction(session, 'agent.write', task)))
    ? adminHref('tasks', { id, detail: 'agent-configuration', query: { ...query, cursor: listCursor, trace_cursor: cursor } }) : undefined;
  return <>
    <DetailHeader focusHeading title="任務明細" id={id} idLabel="任務 ID" backHref={listHref} backLabel="返回任務清單" />
    <LiveRead resource={result} label="任務診斷" />
    {task && diagnostics ? <>
      <Panel title={taskTarget(task)} actions={<div className="ag-actions"><TaskStatusBadge status={task.status} />
        <Button compact disabled={result.loading} onClick={result.reload}>重新整理診斷</Button></div>}>
        <div className="ag-stack">
          {reason ? <div className="enterprise-task-reason">
            <strong>{reasonLabel(reason)}</strong> <code>{reason}</code>
            {isRudyModelReason(reason) ? <RudyEntry source={rudySource} /> : null}
          </div> : null}
          <KeyValues fields={[
            ['任務 ID', task.task_id], ['Project', task.project_id],
            ['Workspace', task.workspace_id],
            ['實際 Agent', task.effective_agent_id], ['執行類型', task.execution_kind && executionLabels[task.execution_kind]],
            ['發布版本', task.publication_revision],
            ['等待時間', queue?.duration_ms != null ? formatDuration(queue.duration_ms) : null],
            ['開始等待', queue?.waiting_since ? <DateTime value={queue.waiting_since} /> : null],
            ['最近觀測', <DateTime value={queue?.observed_at ?? task.updated_at} />],
          ]} />
          {queue?.readiness ? <Readiness readiness={queue.readiness} /> : null}
          <div className="ag-actions">
            {comparisonHref ? <a className="button secondary" href={comparisonHref}>比對目前配置與任務快照</a> : null}
            {task.workflow_run_id ? <a href={adminHref('workflows', { id: task.workflow_run_id, query: scopeQuery(scope) })}>
              查看工作流程{task.workflow_step ? `（步驟 ${task.workflow_step}）` : ''}
            </a> : null}
            {workbenchAction(session, 'settings.read', task) || workbenchAction(session, 'project.write', task)
              ? <a href={projectHref({ workspace_id: task.workspace_id, project_id: task.project_id }, 'policy')}>查看 Project 政策</a> : null}
          </div>
        </div>
      </Panel>
      <div className="enterprise-diagnostics">
        <Timeline diagnostics={diagnostics} scope={scope} canReadCosts={canReadCosts} />
        <Panel title="執行版本診斷">
          <KeyValues fields={[
            ['政策版本', diagnostics.config.policy_version ?? task.policy_version],
            ['即時判定政策版本', diagnostics.config.decision_policy_version],
            ['Agent 版本', diagnostics.config.agent_revision ?? task.agent_revision],
            ['分配版本', diagnostics.config.assignment_revision ?? task.assignment_revision],
            ['Provider', diagnostics.config.provider_id], ['Model', diagnostics.config.provider_model_id],
            ['資源政策快照摘要', diagnostics.config.policy_snapshot_digest], ['模型路由', diagnostics.config.model_route], ['模型設定版本', diagnostics.config.model_version],
            ['成功任務費', diagnostics.task_fee ? money(diagnostics.task_fee.amount_minor, diagnostics.task_fee.currency) : null],
            ['任務費歸屬 Attempt', diagnostics.task_fee?.attempt_id],
          ]} />
        </Panel>
      </div>
    </> : null}
    <CursorLinks cursor={cursor} next={diagnostics?.next_cursor} loading={result.loading} failure={result.failure}
      href={next => adminHref('tasks', { id, query: { ...query, cursor: listCursor, trace_cursor: next } })} />
  </>;
}

function Readiness({ readiness }: { readiness: TaskReadiness }) {
  return <div className="enterprise-readiness">
    <strong>節點就緒狀態</strong>
    <KeyValues fields={[
      ['原因', reasonLabel(readiness.reason_code)], ['節點', readiness.node_id], ['節點狀態', readiness.node_status],
      ['最後報到', readiness.last_heartbeat_at ? <DateTime value={readiness.last_heartbeat_at} /> : null],
    ]} />
  </div>;
}

function Timeline({ diagnostics, scope, canReadCosts }: { diagnostics: TaskDiagnostics; scope: AdminScope; canReadCosts: boolean }) {
  const byAttempt = new Map<string | undefined, DiagnosticEvent[]>();
  const attempts = new Map(diagnostics.attempts.map(attempt => [attempt.attempt_id, attempt]));
  for (const event of diagnostics.events) {
    const events = byAttempt.get(event.attempt_id) ?? [];
    events.push(event);
    byAttempt.set(event.attempt_id, events);
  }
  const ids = new Set([...attempts.keys(), diagnostics.task.attempt?.attempt_id, ...byAttempt.keys()]);
  ids.delete(undefined);
  const beforeClaim = byAttempt.get(undefined) ?? [];
  return <Panel title="任務時間線">
    <div className="ag-stack">
      {diagnostics.partial || !diagnostics.events.length ? <p className="ag-hint">
        {diagnostics.events.length ? '部分診斷事件未回報。' : '這筆任務尚無診斷事件。可用的任務及 Attempt 資料列在下方。'}
      </p> : null}
      {beforeClaim.length ? <section><h3>任務與排隊事件</h3><EventList events={beforeClaim} /></section> : null}
      {[...ids].map(id => id ? <section className="enterprise-attempt" key={id}>
        <h3>Attempt <code>{id}</code></h3>
        {attempts.get(id)?.provider_id && isRudyModelReason(attempts.get(id)?.reason_code) ? <RudyEntry source={{
          scope: { workspace_id: diagnostics.task.workspace_id, project_id: diagnostics.task.project_id },
          taskId: diagnostics.task.task_id, attemptId: id, reasonCode: attempts.get(id)?.reason_code ?? undefined,
        }} /> : null}
        <AttemptSummary attempt={attempts.get(id)} current={diagnostics.task.attempt?.attempt_id === id ? diagnostics.task.attempt : undefined}
          costHref={canReadCosts && diagnostics.task.workspace_id ? requestId => adminHref('costs', { query: {
            ...scopeQuery(scope), workspace_id: diagnostics.task.workspace_id, project_id: diagnostics.task.project_id,
            task_id: diagnostics.task.task_id, attempt_id: id, request_id: requestId,
            execution_kind: diagnostics.task.execution_kind, from: diagnostics.task.created_at.slice(0, 10),
          } }) : undefined} />
        {byAttempt.get(id)?.length ? <EventList events={byAttempt.get(id)!} />
          : <p className="ag-hint">此 Attempt 尚無已回報的追蹤事件。</p>}
      </section> : null)}
    </div>
  </Panel>;
}

function AttemptSummary({ attempt, current, costHref }: {
  attempt?: DiagnosticAttempt; current?: GatewayTask['attempt']; costHref?: (requestId: string) => string;
}) {
  const receipts = attempt?.model_receipts ?? [];
  return <>
    <KeyValues fields={[
      ['節點', attempt?.node_id ?? current?.node_id], ['租約版本', attempt?.lease_version ?? current?.lease_version],
      ['領取時間', attempt?.claimed_at ? <DateTime value={attempt.claimed_at} /> : null],
      ['收回時間', attempt?.reclaimed_at ? <DateTime value={attempt.reclaimed_at} /> : null],
      ['模型設定版本', attempt?.model_version],
      ['實際 Agent', attempt?.effective_agent_id], ['Provider', attempt?.provider_id], ['Model', attempt?.model_id],
      ['結果', attempt?.outcome ? <Outcome value={attempt.outcome} /> : null], ['原因', reasonLabel(attempt?.reason_code)],
      ['對帳', attempt?.pending_reconciliation ? <StatusBadge tone="active">待對帳</StatusBadge> : null],
    ]} />
    <AttemptWorker attempt={attempt ?? current} />
    {attempt?.snapshot ? <details className="admin-details">
      <summary>查看當次執行快照</summary>
      <KeyValues fields={[
        ['政策版本', attempt.snapshot.policy_version], ['公司 Agent 版本', attempt.snapshot.agent_revision],
        ['分配版本', attempt.snapshot.assignment_revision], ['發布版本', attempt.snapshot.publication_revision],
        ['資源清冊 SHA-256', attempt.snapshot.agent_resources?.manifest_sha256],
      ]} />
      {attempt.snapshot.agent_resources?.entries?.length ? <ul className="enterprise-events">
        {attempt.snapshot.agent_resources.entries.map((entry, index) => <li key={index}><ResourceEntry entry={entry} /></li>)}
      </ul> : null}
    </details> : null}
    {attempt?.agent_resource_policy_delivery ? <details className="admin-details">
      <summary>查看政策下發診斷</summary>
      <p>Gateway 下發 <DateTime value={attempt.agent_resource_policy_delivery.dispatched_at} utc /></p>
      <PolicyLoadReceipt loaded={attempt.agent_resource_policy_delivery.loaded_event} />
      <PolicyStepEvidence delivery={attempt.agent_resource_policy_delivery} />
    </details> : null}
    {attempt?.readiness ? <Readiness readiness={attempt.readiness} /> : null}
    {attempt ? <details className="admin-details">
      <summary>模型收據與用量</summary>
      {receipts.length ? <ul>{receipts.map(receipt => <li key={receipt.request_id}>
        {costHref ? <a href={costHref(receipt.request_id)}><code>{receipt.request_id}</code></a> : <code>{receipt.request_id}</code>}
        {' · '}{receipt.status} · {receipt.input_tokens == null || receipt.output_tokens == null
          ? '部分用量未回報' : `輸入 ${receipt.input_tokens}／輸出 ${receipt.output_tokens} token`}
      </li>)}</ul> : <p className="ag-hint">尚未收到模型用量資料。</p>}
    </details> : null}
  </>;
}

function EventList({ events }: { events: DiagnosticEvent[] }) {
  if (!events.length) return null;
  return <ol className="enterprise-events">{[...events].sort((left, right) => left.at.localeCompare(right.at) ||
    left.event_id.localeCompare(right.event_id)).map(event => <li key={event.event_id}>
    <div className="enterprise-event-title"><strong>{actionLabels[event.action] ?? event.action}</strong><Outcome value={event.outcome} />
      <DateTime value={event.at} /></div>
    {event.reason_code ? <p>{reasonLabel(event.reason_code)} <code>{event.reason_code}</code></p> : null}
    {event.node_id || event.tool_id || event.request_id || event.model_id || event.model_version != null || event.decision_policy_version != null ?
      <details className="admin-details">
        <summary>查看執行屬性</summary>
        <KeyValues fields={[
          ['節點', event.node_id], ['工具', event.tool_id], ['請求／收據 ID', event.request_id], ['模型', event.model_id],
          ['模型路由', event.model_route], ['模型設定版本', event.model_version], ['即時政策版本', event.decision_policy_version],
          ['耗時', event.duration_ms != null ? formatDuration(event.duration_ms) : null],
        ]} />
      </details> : null}
  </li>)}</ol>;
}

function dateParam(value: string | null) {
  if (!value || !/^\d{4}-\d{2}-\d{2}T[\d:.]+Z$/.test(value)) return undefined;
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp) ? new Date(timestamp).toISOString() : undefined;
}

function inputDate(value?: string) {
  if (!value) return '';
  const date = new Date(value);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

function submittedDate(value: string) {
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp) ? new Date(timestamp).toISOString() : undefined;
}

function auditQuery(query: URLSearchParams) {
  return {
    q: metadata(query.get('q')), action: metadata(query.get('action')), outcome: metadata(query.get('outcome')),
    reason_code: metadata(query.get('reason_code')), task_id: metadata(query.get('task_id')), attempt_id: metadata(query.get('attempt_id')),
    from: dateParam(query.get('from')), before: dateParam(query.get('before')),
  };
}

export function AuditSearchPage({ audit, route, scope, session, onAccessLost, exportControls }: {
  audit: NonNullable<EnterpriseResources['audit']>; route: AdminRoute; scope: AdminScope;
  session: AdminSession; onAccessLost: () => void;
  exportControls?: (filters: AuditExportFilters, keyword?: string) => ReactNode;
}) {
  const filters = auditQuery(route.query);
  return <AuditSearch key={JSON.stringify(filters)} audit={audit} scope={scope} session={session} onAccessLost={onAccessLost}
    filters={filters} cursor={route.query.get('cursor') ?? undefined} exportControls={exportControls} />;
}

function AuditSearch({ audit, scope, session, filters, cursor, onAccessLost, exportControls }: {
  audit: NonNullable<EnterpriseResources['audit']>; scope: AdminScope; session: AdminSession;
  filters: ReturnType<typeof auditQuery>; cursor?: string; onAccessLost: () => void;
  exportControls?: (filters: AuditExportFilters, keyword?: string) => ReactNode;
}) {
  const { project_id: project, workspace_id: workspace } = scope;
  const { q, action, outcome, reason_code: reason, task_id: task, attempt_id: attempt, from, before } = filters;
  const read = useCallback((signal: AbortSignal) => audit({
    workspace_id: workspace, project_id: workspace ? project : undefined,
    query: q ?? '', action, outcome, reason, task, attempt, from, before, cursor, limit: pageSize,
  }, signal), [audit, workspace, project, q, action, outcome, reason, task, attempt, from, before, cursor]);
  const result = useAdminRead(read);
  const denied = useAccessRecovery(result.failure, onAccessLost);
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    const start = submittedDate(field(values, 'from'));
    const end = submittedDate(field(values, 'before'));
    const endInput = event.currentTarget.elements.namedItem('before') as HTMLInputElement;
    endInput.setCustomValidity(start && end && start >= end ? '結束時間須晚於開始時間。' : '');
    if (!endInput.reportValidity()) return;
    window.location.hash = adminHref('audit', { query: {
      ...scopedQuery(scope), q: metadata(field(values, 'q')), action: metadata(field(values, 'action')),
      outcome: field(values, 'outcome'), reason_code: metadata(field(values, 'reason_code')), task_id: metadata(field(values, 'task_id')),
      attempt_id: metadata(field(values, 'attempt_id')), from: start, before: end,
    } });
  }
  if (denied) return null;
  const events = result.data?.events;
  return <>
    <PageHeader title="稽核紀錄" description="在授權範圍內搜尋 Gateway 事件。" />
    <Panel title="事件清單" flush actions={<Button compact disabled={result.loading} onClick={result.reload}>重新整理稽核</Button>}>
      <search className="ag-panel-body"><form aria-label="稽核搜尋" action="#audit" method="get" onSubmit={submit}>
        <div className="admin-filter-bar enterprise-filters">
          <TextField label="搜尋事件" type="search" name="q" defaultValue={q} hint="輸入行為人、資源識別碼或事件代碼。" {...metadataField} />
          <Field label="事件結果">{control => <select {...control} name="outcome" defaultValue={outcome ?? ''}>
            <option value="">所有結果</option>
            {Object.entries(outcomeLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>}</Field>
          <Button type="submit" variant="primary">搜尋</Button>
          <a href={adminHref('audit', { query: scopedQuery(scope) })}>清除條件</a>
        </div>
        <details className="admin-details" open={Boolean(action || reason || task || attempt || from || before) || undefined}>
          <summary>更多篩選條件</summary>
          <div className="admin-filter-bar enterprise-filters">
            <TextField label="事件動作" name="action" defaultValue={action} placeholder="revision.publish" {...metadataField} />
            <TextField label="原因代碼" name="reason_code" defaultValue={reason} {...metadataField} />
            <TextField label="任務 ID" name="task_id" defaultValue={task} {...metadataField} />
            <TextField label="Attempt ID" name="attempt_id" defaultValue={attempt} {...metadataField} />
            <TextField label="開始時間（含）" name="from" type="datetime-local" defaultValue={inputDate(from)}
              onChange={event => (event.target.form?.elements.namedItem('before') as HTMLInputElement).setCustomValidity('')} />
            <TextField label="結束時間（不含）" name="before" type="datetime-local" defaultValue={inputDate(before)}
              onChange={event => event.target.setCustomValidity('')} />
          </div>
        </details>
      </form></search>
      <LiveRead resource={result} label="稽核紀錄" />
      {events?.length ? <DataTable caption="伺服器稽核事件" className="enterprise-audit-table">
        <thead><tr><th scope="col">事件時間</th><th scope="col">操作／結果</th><th scope="col">作用域</th><th scope="col">關聯資料</th></tr></thead>
        <tbody>{events.map(event => <tr key={event.event_id}>
          <th scope="row"><DateTime value={event.at} /><code className="admin-subline">{event.event_id}</code></th>
          <td>{actionLabels[event.action] ?? event.action}<span className="admin-subline"><Outcome value={event.outcome} /></span>
            {event.reason_code ? <code className="admin-subline">{event.reason_code}</code> : null}</td>
          <td><code>{event.scope.project_id ?? (event.scope.workspace_id ? 'Workspace' : '全域')}</code>
            {event.scope.workspace_id ? <code className="admin-subline">{event.scope.workspace_id}</code> : null}</td>
          <td><AuditReferences event={event} session={session} /></td>
        </tr>)}</tbody>
      </DataTable> : events ? <EmptyState title={Object.values(filters).some(Boolean) ? '沒有符合條件的稽核事件' : '此範圍尚無稽核事件'}
        text="可調整條件或選擇其他已授權範圍。" heading="h3" /> : null}
      <CursorLinks cursor={cursor} next={result.data?.next_cursor} loading={result.loading} failure={result.failure} count={events?.length}
        href={next => adminHref('audit', { query: { ...scopedQuery(scope), ...filters, cursor: next } })} />
    </Panel>
    {result.data && !result.error ? exportControls?.({ action, outcome, reason_code: reason, task_id: task, attempt_id: attempt, from, before }, q) : null}
  </>;
}

function AuditReferences({ event, session }: { event: DiagnosticEvent; session: AdminSession }) {
  const lifecycle = event.lifecycle_change;
  const canReadTasks = event.scope.workspace_id
    ? workbenchAction(session, 'settings.read', event.scope) || workbenchAction(session, 'statistics.read', event.scope)
    : workbenchAction(session, 'settings.read');
  const taskLink = event.task_id && canReadTasks
    ? <a href={adminHref('tasks', { id: event.task_id, query: scopeQuery(event.scope) })}>{event.task_id}</a> : event.task_id;
  function revisionLink(revision?: number, linked = false) {
    const canAudit = event.scope.workspace_id
      ? workbenchAction(session, 'audit.read', event.scope) || workbenchAction(session, 'settings.read', event.scope)
      : workbenchAction(session, 'audit.read') || workbenchAction(session, 'agent.write');
    if (revision == null || !event.agent_id || (event.scope.project_id && !event.scope.workspace_id) || !canAudit) return revision;
    return <a href={adminHref('audit', { id: event.agent_id, detail: 'revision', query: {
      ...scopedQuery(event.scope), revision: String(revision), linked: linked ? '1' : undefined,
    } })}>版本 {revision}</a>;
  }
  return <details className="admin-details">
    <summary>查看關聯資料</summary>
    <KeyValues fields={[
      ['行為人', event.actor?.id], ['任務', taskLink], ['Attempt', event.attempt_id], ['節點', event.node_id], ['工具', event.tool_id],
      ['Agent', event.agent_id], ['發布版本', revisionLink(event.revision)],
      ['Agent 版本', revisionLink(event.agent_revision, Boolean(event.scope.project_id))], ['分配版本', revisionLink(event.assignment_revision)],
      ['資源', event.resource_id], ['憑證', event.credential_id], ['前一版本', event.previous_revision],
      ['草稿', event.draft_id], ['草稿版本', event.draft_version], ['變更原因', event.change_reason_code],
      ['基準版本', lifecycle?.base_revision], ['授權範圍', lifecycle ? lifecycle.scope.project_id ?? '公司目錄' : undefined],
    ]} />
    {lifecycle?.changes.map(({ field, before, after }) => <div key={field}>
      <strong>{lifecycleFieldLabels[field] ?? field}</strong>
      <dl className="enterprise-values">
        <div><dt>原值</dt><dd className="agent-lifecycle-purpose">{typeof before === 'string' ? before : '未設定'}</dd></div>
        <div><dt>新值</dt><dd className="agent-lifecycle-purpose">{typeof after === 'string' ? after : '未設定'}</dd></div>
      </dl>
    </div>)}
  </details>;
}
