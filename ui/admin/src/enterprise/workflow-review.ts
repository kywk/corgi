import { AdminError } from '../api';
import type { AdminRequest, AdminSession } from '../api';
import { workbenchAction } from '../workbench/workbench-auth';
import type { WorkflowClient, WorkflowRunView } from './model';

export function reviewBlock(run: WorkflowRunView, now = Date.now()) {
  if (run.status !== 'waiting_approval' || run.approval.status !== 'waiting' ||
    run.steps[0].status !== 'succeeded' || !run.steps[0].task_id || run.steps[1].status !== 'undispatched') {
    return '目前狀態無法核准，請重新整理。';
  }
  if (![run.workflow_version, run.approval.version].every(value => Number.isSafeInteger(value) && Number(value) > 0)) {
    return '無法確認流程或核准版本，請重新整理。';
  }
  if (!(Date.parse(run.approval.deadline) > now)) return '核准期限已過或無效，無法核准。';
}

export function workflowReview(request: AdminRequest): Pick<WorkflowClient, 'canApprove' | 'approve'> {
  return {
    async canApprove(scope, signal) {
      const session = await request<AdminSession>('/session', { signal });
      return session.actor.kind === 'human' && Boolean(session.actor.id) &&
        workbenchAction(session, 'workflow.approve', scope);
    },
    async approve(run, signal) {
      if (reviewBlock(run)) throw new AdminError(409, 'invalid_state');
      return request<WorkflowRunView>(`/workflow-runs/${encodeURIComponent(run.run_id)}/approval`, {
        method: 'POST', signal,
        body: JSON.stringify({ workflow_version: run.workflow_version, approval_version: run.approval.version }),
      });
    },
  };
}

export function reviewFailure(error: unknown) {
  if (error instanceof AdminError) {
    if (error.status === 403) return '核准遭拒。僅限具專案核准權限的指定主管，原使用者不得自行核准。';
    if (error.status === 404) return '此範圍或資料目前無法存取。';
    if (error.code === 'workflow_expired') return '已超過核准期限，無法核准。';
    if (error.code === 'version_conflict') return '流程或核准版本已變更，請重新整理並再次審核。';
    if (error.code === 'invalid_state') return '流程狀態已變更，請重新整理。';
  }
  return '無法確認核准結果，請重新整理以查核最新狀態。';
}
