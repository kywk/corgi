import assert from 'node:assert/strict';
import test from 'node:test';
import { AdminError } from '../api';
import type { AdminRequest, AdminSession } from '../api';
import { actionAPI, allowedActions, moveRoute } from './rudy-action-preview-api';
import type { Action, Preview } from './rudy-action-preview-api';
import type { RudyChatRoute } from './rudy-chat-api';

const scope = { workspace_id: 'demo', project_id: 'alpha' };
const action: Action = { action: 'project.create', workspace_id: 'demo', slug: 'alpha', name: 'Alpha' };
const preview: Preview = {
  id: 'action-123', status: 'preview', target: 'demo/alpha', before: null, after: action,
  impact: '建立空專案', approval_required: false, expires_at: new Date(Date.now() + 600000).toISOString(),
};

test('只開放具名人員與對應層級的權限，預算需要讀寫兩項', () => {
  const session: AdminSession = {
    actor: { kind: 'human', id: 'user' },
    workspaces: [{ id: 'demo', project_ids: ['alpha'] }],
    assignments: [{ id: 'a', revision: 1, role: 'workspace admin', scope,
      actions: ['project.write', 'provider.settings.write', 'budget.write'] }],
  };
  const grant = session.assignments[0];
  assert.deepEqual(allowedActions(session, scope), []);
  grant.actions.push('cost.read');
  assert.deepEqual(allowedActions(session, scope), ['budget.update']);
  assert.deepEqual(allowedActions(session, {}), []);
  grant.scope = { workspace_id: 'demo' };
  assert.deepEqual(allowedActions(session, scope), ['project.create', 'budget.update']);
  assert.deepEqual(allowedActions(session, { ...scope, workspace_id: 'other' }), []);
  assert.deepEqual(allowedActions(session, { ...scope, project_id: 'other' }), []);
  grant.scope = {};
  assert.deepEqual(allowedActions(session, {}), ['rudy.chat.reorder']);
  grant.revoked_at = 'now';
  assert.deepEqual(allowedActions(session, scope), []);
  delete grant.revoked_at;
  session.actor.id = '';
  assert.deepEqual(allowedActions(session, {}), []);
});

test('排序保留全部政策及實測，三種預覽僅送結構化欄位', async () => {
  const routes: RudyChatRoute[] = [
    { provider_id: 'a', model_id: 'same', verification_work_id: 'check-a', data_policy: 'workspace_grant' },
    { provider_id: 'b', model_id: 'same', verification_work_id: 'check-b', data_policy: 'platform_only' },
  ];
  const reordered = moveRoute(routes, 1, 0);
  assert.deepEqual(reordered, [routes[1], routes[0]]);
  const bodies: Action[] = [action, { action: 'rudy.chat.reorder', expected_version: 2, routes: reordered },
    { action: 'budget.update', ...scope, currency: 'TWD', expected_version: 0, period: 'day', mode: 'hard',
      warning_micros: '0', limit_micros: '9007199254740993' }];
  for (const body of bodies) {
    const request: AdminRequest = async <T>(path: string, options?: RequestInit) => {
      assert.equal(path, '/rudy/actions/previews');
      assert.equal(options?.method, 'POST');
      assert.deepEqual(JSON.parse(String(options.body)), body);
      return preview as T;
    };
    await actionAPI(request).preview(body);
  }
});

test('預算讀取限定同一 Workspace 與 Project', async () => {
  const row = { ...scope, currency: 'TWD', version: 6 };
  const api = actionAPI(async <T>(path: string) => {
    assert.equal(path, '/costs?workspace_id=demo&project_id=alpha&limit=1');
    return { budgets: [row, { ...row, workspace_id: 'other' }, { ...row, project_id: 'other' }] } as T;
  });
  assert.deepEqual(await api.budgets(scope, new AbortController().signal), [row]);
});

test('確認回應遺失先查回，仍待確認時重送沿用同鍵，再查回收據', async () => {
  const calls: [string, unknown][] = [];
  const receipt = { ...preview, status: 'applied', project_id: 'prj_019b4a2e-7c12-7000-8000-123456789abc', audit_ref: preview.id, result_version: 1 };
  const api = actionAPI(async <T>(path: string, options?: RequestInit) => {
    calls.push([path, options?.body ? JSON.parse(String(options.body)) : undefined]);
    if (calls.length === 1) throw new TypeError('offline');
    return (calls.length === 2 ? preview : receipt) as T;
  });
  const pending = await api.confirm(preview, 'req-123');
  assert.equal(pending.status, 'preview');
  assert.deepEqual(await api.confirm(pending, 'req-123'), receipt);
  const path = '/rudy/actions/previews/action-123';
  const pair = [[path + '/apply', { confirmed: true, request_id: 'req-123' }], [path, undefined]];
  assert.deepEqual(calls, [...pair, ...pair]);
});

test('已套用、過期、需覆核均不送出，撤權與衝突不自動重試', async () => {
  for (const status of [403, 404, 409]) {
    let calls = 0;
    const api = actionAPI(async () => { calls++; throw new AdminError(status); });
    for (const patch of [{ status: 'applied' }, { status: 'expired' }, { expires_at: new Date(0).toISOString() },
      { approval_required: true }] as const) {
      await assert.rejects(api.confirm({ ...preview, ...patch }, 'req'), { status: 409 });
    }
    assert.equal(calls, 0);
    await assert.rejects(api.confirm(preview, 'req'), { status });
    assert.equal(calls, 1);
  }
});
