import assert from 'node:assert/strict';
import { test } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { AdminError, adminResources, type AdminRequest } from '../api';
import type { WorkflowRunView } from './model';
import { gatewayEnterprise } from './scoped-client';
import { reviewBlock, reviewFailure } from './workflow-review';
import { WorkflowGraph } from './workflows';

const scope = { workspace_id: 'alpha', project_id: 'qa' };
const run: WorkflowRunView = {
  run_id: 'handoff-1', scope, workflow_id: 'document-handoff', workflow_version: 7,
  parent_task_id: 'parent', policy_version: 1, status: 'waiting_approval',
  approval: { status: 'waiting', version: 2, deadline: '2099-01-01T00:00:00Z' },
  steps: [
    { step: 1, agent_id: 'document-summary', agent_revision: 1, assignment_revision: 1, status: 'succeeded', task_id: 'summary' },
    { step: 2, agent_id: 'handoff-draft', agent_revision: 1, assignment_revision: 1, status: 'undispatched' },
  ],
  reconciliation: 'not_dispatched', created_at: '', updated_at: '',
};
const signal = new AbortController().signal;
const client = (request: AdminRequest) => gatewayEnterprise(adminResources(request), request).workflows!;

test('固定執行順序、補件與核准後的宿主派工提示', () => {
  const render = (data: WorkflowRunView) => renderToStaticMarkup(<WorkflowGraph run={data} />);
  const html = render(run);
  assert.match(html, /整理文件摘要.*主管審核.*核准版本 v2.*產出交接草稿/);
  assert.match(html, /#tasks\/summary\?workspace_id=alpha&amp;project_id=qa/);
  assert.match(render({ ...run, status: 'waiting_input', approval: { ...run.approval, status: 'not_ready', version: undefined },
    steps: [{ ...run.steps[0], status: 'waiting_input' }, run.steps[1]] }), /原使用者透過宿主補件/);
  assert.match(render({ ...run, status: 'approved', approval: { ...run.approval, status: 'approved' } }), /等待宿主派工/);
});

test('核准入口限具當前專案動作的具名人員', async () => {
  const actor = { kind: 'human', id: 'manager' };
  const grant = { actions: ['workflow.approve'], scope };
  const api = client(async <T,>(path: string) => {
    assert.equal(path, '/session');
    return { actor, assignments: [grant] } as T;
  });
  assert.equal(await api.canApprove(scope, signal), true);
  assert.equal(await api.canApprove({ ...scope, project_id: 'other' }, signal), false);
  assert.equal(await api.canApprove({ ...scope, workspace_id: 'other' }, signal), false);
  actor.kind = 'service';
  assert.equal(await api.canApprove(scope, signal), false);
  actor.kind = 'human';
  grant.actions = ['settings.read'];
  assert.equal(await api.canApprove(scope, signal), false);
});

test('沿用宿主流程版本及補件後核准版本，僅送一次管理核准', async () => {
  const paths: string[] = [];
  const api = client(async <T,>(path: string, options?: RequestInit) => {
    paths.push(path);
    assert.equal(options?.method, 'POST');
    assert.equal(options.signal, signal);
    assert.deepEqual(JSON.parse(String(options.body)), { workflow_version: 7, approval_version: 2 });
    return { ...run, status: 'approved' } as T;
  });
  assert.equal((await api.approve(run, signal)).status, 'approved');
  assert.deepEqual(paths, ['/workflow-runs/handoff-1/approval']);
});

test('逾期、無版本及非待核准狀態不送出，拒絕與衝突可區分', async () => {
  const api = client(async () => assert.fail('不應呼叫 Gateway'));
  assert.match(reviewBlock(run, Date.parse(run.approval.deadline))!, /期限/);
  for (const invalid of [
    { ...run, approval: { ...run.approval, deadline: '2000-01-01T00:00:00Z' } },
    { ...run, approval: { ...run.approval, version: undefined } },
    { ...run, status: 'cancelled' as const },
  ]) await assert.rejects(api.approve(invalid, signal), AdminError);
  assert.match(reviewFailure(new AdminError(403)), /指定主管/);
  assert.match(reviewFailure(new AdminError(404)), /無法存取/);
  assert.match(reviewFailure(new AdminError(409, 'version_conflict')), /版本已變更/);
  assert.match(reviewFailure(new AdminError(409, 'workflow_expired')), /超過核准期限/);
  assert.match(reviewFailure(new AdminError(409, 'invalid_state')), /狀態已變更/);
});
