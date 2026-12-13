import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, PageHeader, StatusBadge, TaskStatusBadge } from '@agent-gateway/ui';
import type { BadgeTone } from '@agent-gateway/ui';
import { AdminError, type AdminScope } from '../api';
import { DateTime, field, identifier, isIdentifier, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from '../components';
import { DetailHeader } from '../workbench/workbench-shell';
import { adminHref, scopeQuery } from '../routes';
import type { WorkflowClient, WorkflowRunView } from './model';
import { reviewBlock, reviewFailure } from './workflow-review';
import { useAccessRecovery } from './scoped-client';
import './workflows.css';

const statusLabels = {
  ready: '待派工',
  summarizing: '摘要處理中',
  waiting_input: '等待原使用者補件',
  waiting_approval: '等待主管核准',
  approved: '已核准',
  drafting: '草稿處理中',
  succeeded: '已完成',
  failed: '失敗',
  cancelled: '已取消',
  expired: '已逾期',
} satisfies Record<WorkflowRunView['status'], string>;

const approvalLabels = { not_ready: '尚未開放', waiting: '等待主管核准', approved: '已核准', expired: '已逾期', closed: '已關閉' };
const reconciliationLabels = {
  not_dispatched: '草稿尚未領件',
  pending_host: '待宿主對帳',
  unknown: '宿主尚未確認',
  applied: '宿主確認已寫入',
  not_applied: '宿主確認未寫入',
};
const reasonLabels: Record<string, string> = {
  cancelled: '已取消', policy_revoked: '權限已撤銷', lease_expired: '子任務租約已逾期',
  workflow_expired: '核准與派工期限已過', workflow_version_changed: '生效設定版本已更新',
  execution_failed: '子任務執行失敗', workflow_draft_input: '草稿步驟要求補件', workflow_summary_missing: '摘要缺少結果參照',
};
const stepLabels = { 1: '整理文件摘要', 2: '產出交接草稿' };
const pilotStatus = '固定兩步試點 · 正式宿主待簽認';
const taskHref = (scope: AdminScope, id: string) => adminHref('tasks', { id, query: scopeQuery(scope) });

function RunStatus({ status }: { status: WorkflowRunView['status'] }) {
  const tone: BadgeTone = status === 'succeeded' ? 'success'
    : status === 'failed' || status === 'expired' ? 'danger'
    : status === 'ready' || status === 'cancelled' ? 'neutral' : 'active';
  return <StatusBadge tone={tone}>{statusLabels[status]}</StatusBadge>;
}

type Props = { reads: WorkflowClient; scope: AdminScope; onAccessLost: () => void; cursor?: string; taskId?: string };

export function WorkflowPage({ id, query, ...props }: Props & { id: string; query?: URLSearchParams }) {
  const task = query?.get('task_id') ?? '';
  const taskId = isIdentifier(task) ? task : undefined;
  const cursor = query?.get('cursor') || undefined;
  return id ? <WorkflowDetail key={id} id={id} {...props} cursor={cursor} taskId={taskId} />
    : <WorkflowList {...props} cursor={cursor} taskId={taskId} />;
}

function WorkflowList({ reads, scope, onAccessLost, cursor, taskId }: Props) {
  const { project_id, workspace_id } = scope;
  const read = useCallback((signal: AbortSignal) => reads.list({ workspace_id, project_id: workspace_id ? project_id : undefined },
    signal, { cursor, taskId }), [reads, workspace_id, project_id, cursor, taskId]);
  const resource = useAdminRead(read);
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  if (denied) return null;
  return <>
    <PageHeader title="工作流程" description={pilotStatus} />
    <Panel title="執行清單" flush actions={<Button compact onClick={resource.reload} disabled={resource.loading}>重新整理</Button>}>
      <search className="ag-panel-body"><form className="admin-filter-bar enterprise-filters"
        key={taskId ?? ''} onSubmit={event => {
          event.preventDefault();
          window.location.hash = adminHref('workflows', { query: { ...scopeQuery(scope), task_id: field(new FormData(event.currentTarget), 'task_id') } });
        }}>
        <TextField label="關聯任務 ID" name="task_id" defaultValue={taskId} {...identifier} />
        <Button type="submit">搜尋</Button>
        {taskId ? <a href={adminHref('workflows', { query: scopeQuery(scope) })}>清除條件</a> : null}
      </form></search>
      <ReadFeedback resource={resource} label="工作流程" />
      {resource.data?.runs.length ? <DataTable caption="工作流程執行清單" className="workflow-run-table">
        <thead><tr><th scope="col">流程與執行 ID</th><th scope="col">授權範圍</th><th scope="col">執行狀態</th>
          <th scope="col">草稿對帳</th><th scope="col">更新時間</th></tr></thead>
        <tbody>{resource.data.runs.map(run => <tr key={run.run_id}>
          <th scope="row"><a href={adminHref('workflows', { id: run.run_id, query: {
            ...scopeQuery(scope.workspace_id ? scope : run.scope), cursor, task_id: taskId,
          } })}>
            {run.workflow_id} · v{run.workflow_version}<code className="workflow-id">{run.run_id}</code>
          </a></th>
          <td><code>{run.scope.project_id}</code> / <code>{run.scope.workspace_id}</code></td>
          <td><RunStatus status={run.status} /></td>
          <td>{reconciliationLabels[run.reconciliation]}</td>
          <td><DateTime value={run.updated_at} /></td>
        </tr>)}</tbody>
      </DataTable> : resource.data ? <EmptyState title="此範圍尚無工作流執行" heading="h3" /> : null}
      {cursor || resource.data?.next_cursor ? <div className="ag-panel-body ag-actions">
        {cursor ? <a href={adminHref('workflows', { query: { ...scopeQuery(scope), task_id: taskId } })}>回到第一頁</a> : null}
        {resource.data?.next_cursor && !resource.loading && !resource.error ? <a href={adminHref('workflows', {
          query: { ...scopeQuery(scope), task_id: taskId, cursor: resource.data.next_cursor },
        })}>下一頁</a> : null}
      </div> : null}
    </Panel>
  </>;
}

function WorkflowDetail({ id, reads, scope, onAccessLost, taskId, cursor }: Props & { id: string }) {
  const { project_id, workspace_id } = scope;
  const read = useCallback((signal: AbortSignal) => reads.detail(id, { workspace_id, project_id: workspace_id ? project_id : undefined }, signal),
    [reads, id, workspace_id, project_id]);
  const resource = useAdminRead(read);
  const approval = useAdminAction();
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  const missing = approval.failure instanceof AdminError && approval.failure.status === 404;
  const denied = useAccessRecovery(missing ? approval.failure : resource.failure, onAccessLost);
  if (denied) return null;
  const run = resource.data;
  function approve(current: WorkflowRunView) {
    return approval.run(async () => {
      const controller = new AbortController();
      active.current = controller;
      const updated = await reads.approve(current, controller.signal);
      if (!controller.signal.aborted) resource.replace(updated);
    });
  }
  return <>
    <DetailHeader focusHeading title="工作流程執行" id={id} idLabel="執行 ID" backLabel="返回工作流程"
      backHref={adminHref('workflows', { query: { ...scopeQuery(scope), task_id: taskId, cursor } })} />
    <ReadFeedback resource={resource} label="工作流明細" />
    {run ? <>
      <Panel title="執行狀態" actions={<div className="ag-actions"><RunStatus status={run.status} />
        <Button compact onClick={() => { approval.reset(); resource.reload(); }} disabled={resource.loading || approval.busy}>重新整理</Button></div>}>
        {run.reason_code ? <p>{reasonLabels[run.reason_code] ?? run.reason_code}</p> : null}
        <dl className="enterprise-values">
          <div><dt>試點狀態</dt><dd>{pilotStatus}</dd></div>
          <div><dt>流程版本</dt><dd><code>{run.workflow_id}</code> · v{run.workflow_version}</dd></div>
          <div><dt>授權範圍</dt><dd><code>{run.scope.project_id}</code> / <code>{run.scope.workspace_id}</code></dd></div>
          <div><dt>父任務</dt><dd><a href={taskHref(run.scope, run.parent_task_id)}><code>{run.parent_task_id}</code></a></dd></div>
          <div><dt>政策版本</dt><dd>v{run.policy_version}</dd></div>
          <div><dt>核准</dt><dd>{approvalLabels[run.approval.status]}{run.approval.version ? ` · v${run.approval.version}` : ''}</dd></div>
          <div><dt>核准與派工期限</dt><dd><DateTime value={run.approval.deadline} /></dd></div>
          {run.approval.approved_at ? <div><dt>核准時間</dt><dd><DateTime value={run.approval.approved_at} /></dd></div> : null}
          <div><dt>草稿對帳</dt><dd>{reconciliationLabels[run.reconciliation]}</dd></div>
          <div><dt>更新時間</dt><dd><DateTime value={run.updated_at} /></dd></div>
        </dl>
      </Panel>
      <Panel title="執行圖">
        <WorkflowGraph run={run} />
        {approval.failure ? <p role="alert">{reviewFailure(approval.failure)}</p> :
          run.status === 'waiting_approval' && !resource.loading && !resource.error ?
            <WorkflowReview run={run} reads={reads} pending={approval.busy} approve={() => approve(run)} /> : null}
      </Panel>
      <Panel title="委派步驟" flush>
        <DataTable caption="工作流委派步驟" className="workflow-step-table">
          <thead><tr><th scope="col">步驟</th><th scope="col">任務狀態</th><th scope="col">生效 Agent</th><th scope="col">子任務</th></tr></thead>
          <tbody>{run.steps.map(step => <tr key={step.step}>
            <th scope="row">{stepLabels[step.step]}</th>
            <td>{step.status === 'undispatched' ? '尚未派工' : <TaskStatusBadge status={step.status} />}</td>
            <td><code>{step.agent_id}</code> · v{step.agent_revision}<br />分配 v{step.assignment_revision}</td>
            <td>{step.task_id ? <a href={taskHref(run.scope, step.task_id)}><code>{step.task_id}</code></a> : '—'}
              {step.attempt_id ? <code className="workflow-id">{step.attempt_id}</code> : null}</td>
          </tr>)}</tbody>
        </DataTable>
      </Panel>
    </> : null}
  </>;
}

export function WorkflowGraph({ run }: { run: WorkflowRunView }) {
  const [summary, draft] = run.steps;
  function stepNode(step: typeof summary) {
    const current = step.step === 1 ? ['ready', 'summarizing', 'waiting_input'].includes(run.status)
      : ['approved', 'drafting'].includes(run.status);
    return <li aria-current={current ? 'step' : undefined}>
      <strong>{step.step} · {stepLabels[step.step]}</strong>
      {step.status === 'undispatched' ? '尚未派工' : <TaskStatusBadge status={step.status} />}
      {step.task_id ? <a href={taskHref(run.scope, step.task_id)}><code>{step.task_id}</code></a> : null}
      {step.step === 1 && run.status === 'waiting_input' ?
        <span>請原使用者透過宿主補件，沿用此摘要任務。</span> : null}
      {step.step === 2 && run.status === 'approved' ? <span>等待宿主派工，核准不會自動執行。</span> : null}
    </li>;
  }
  return <ol className="workflow-graph" aria-label="固定兩步執行順序">
    {stepNode(summary)}
    <li aria-current={run.status === 'waiting_approval' ? 'step' : undefined}>
      <strong>主管審核</strong>
      <span>{approvalLabels[run.approval.status]}</span>
      {run.approval.version ? <span>核准版本 v{run.approval.version}</span> : null}
    </li>
    {stepNode(draft)}
  </ol>;
}

function WorkflowReview({ run, reads, pending, approve }: {
  run: WorkflowRunView; reads: WorkflowClient; pending: boolean; approve: () => void;
}) {
  const check = useCallback((signal: AbortSignal) => reads.canApprove(run.scope, signal), [reads, run.scope]);
  const [now, setNow] = useState(Date.now);
  const blocked = reviewBlock(run, now);
  useEffect(() => {
    if (blocked) return;
    const remaining = Date.parse(run.approval.deadline) - Date.now();
    const timer = setTimeout(() => setNow(Date.now()), Math.min(remaining, 2_147_483_647));
    return () => clearTimeout(timer);
  }, [run.approval.deadline, blocked, now]);
  const access = useAdminRead(check, undefined, !blocked);
  if (blocked) return <p role="status">{blocked}</p>;
  if (access.loading || access.error) return <ReadFeedback resource={access} label="核准權限" />;
  if (!access.data) return <p>目前身分僅可檢視此流程，請由指定主管核准。</p>;
  return <div className="workflow-review">
    <p>請先在宿主核對摘要。僅指定主管可核准，原使用者不得自行核准。核准後仍須由宿主派工。</p>
    <Button variant="primary" disabled={pending} onClick={approve}>{pending ? '核准中…' : '核准摘要'}</Button>
  </div>;
}
