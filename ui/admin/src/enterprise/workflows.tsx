import { useCallback } from 'react';
import { Button, DataTable, EmptyState, PageHeader, StatusBadge, TaskStatusBadge } from '@agent-gateway/ui';
import type { BadgeTone } from '@agent-gateway/ui';
import type { AdminScope } from '../api';
import { DateTime, Panel, ReadFeedback, useAdminRead } from '../components';
import { DetailHeader } from '../workbench-shell';
import { adminHref, scopeQuery } from '../routes';
import type { WorkflowReads, WorkflowRunView } from './model';
import { useAccessRecovery } from './scoped-client';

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

type Props = { reads: WorkflowReads; scope: AdminScope; onAccessLost: () => void };

export function WorkflowPage({ id, ...props }: Props & { id: string }) {
  return id ? <WorkflowDetail id={id} {...props} /> : <WorkflowList {...props} />;
}

function WorkflowList({ reads, scope: { project_id, workspace_id }, onAccessLost }: Props) {
  const read = useCallback((signal: AbortSignal) => reads.list({ project_id, workspace_id }, signal),
    [reads, project_id, workspace_id]);
  const resource = useAdminRead(read);
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  if (denied) return null;
  return <>
    <PageHeader title="工作流程" description={pilotStatus} />
    <Panel title="最近 50 筆執行" flush actions={<Button compact onClick={resource.reload} disabled={resource.loading}>重新整理</Button>}>
      <ReadFeedback resource={resource} label="工作流程" />
      {resource.data?.length ? <DataTable caption="工作流程執行清單" className="workflow-run-table">
        <thead><tr><th scope="col">流程與執行 ID</th><th scope="col">授權範圍</th><th scope="col">執行狀態</th>
          <th scope="col">草稿對帳</th><th scope="col">更新時間</th></tr></thead>
        <tbody>{resource.data.map(run => <tr key={run.run_id}>
          <th scope="row"><a href={adminHref('workflows', { id: run.run_id, query: scopeQuery(run.scope) })}>
            {run.workflow_id} · v{run.workflow_version}<code className="workflow-id">{run.run_id}</code>
          </a></th>
          <td><code>{run.scope.project_id}</code> / <code>{run.scope.workspace_id}</code></td>
          <td><RunStatus status={run.status} /></td>
          <td>{reconciliationLabels[run.reconciliation]}</td>
          <td><DateTime value={run.updated_at} /></td>
        </tr>)}</tbody>
      </DataTable> : resource.data ? <EmptyState title="此範圍尚無工作流執行" heading="h3" /> : null}
    </Panel>
  </>;
}

function WorkflowDetail({ id, reads, scope: { project_id, workspace_id }, onAccessLost }: Props & { id: string }) {
  const read = useCallback((signal: AbortSignal) => reads.detail(id, { project_id, workspace_id }, signal),
    [reads, id, project_id, workspace_id]);
  const resource = useAdminRead(read);
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  if (denied) return null;
  const run = resource.data;
  return <>
    <DetailHeader focusHeading title="工作流程執行" id={id} idLabel="執行 ID" backLabel="返回工作流程"
      backHref={adminHref('workflows', { query: { project_id, workspace_id } })} />
    <ReadFeedback resource={resource} label="工作流明細" />
    {run ? <>
      <Panel title="執行狀態" actions={<div className="ag-actions"><RunStatus status={run.status} />
        <Button compact onClick={resource.reload} disabled={resource.loading}>重新整理</Button></div>}>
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
