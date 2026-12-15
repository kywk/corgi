import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminRequest, AdminSession } from '../api';
import { inboxRows, itemHref, readInbox } from './overview-client';
import type { Inbox, InboxItem } from './overview-client';

const scope = { workspace_id: 'w', project_id: 'p' };
const period = { from: '2026-01-01T00:00:00Z', before: '2026-01-08T00:00:00Z' };
const event: InboxItem = {
  kind: 'task', scope, source_id: 'job', event_version: '2', object_key: 'job',
  occurred_at: period.from, severity: 'history', reason_code: 'task_failed',
};
function session(...actions: string[]): AdminSession {
  return {
    actor: { kind: 'human', id: 'reader' }, workspaces: [{ id: 'w', project_ids: ['p'] }],
    assignments: [{ id: 'r', role: 'workspace admin', revision: 1, scope, actions }],
  };
}

test('待辦只傳 I1 條件，保留完整範圍、半開期間、游標及取消訊號', async () => {
  const { signal } = new AbortController();
  const request: AdminRequest = async <T>(path: string, options?: RequestInit) => {
    const [route, query] = path.split('?');
    assert.equal(route, '/operations/inbox');
    assert.deepEqual(Object.fromEntries(new URLSearchParams(query)), {
      ...scope, ...period, kind: 'task', limit: '10', cursor: 'next+/=',
    });
    assert.equal(options?.signal, signal);
    return { next_cursor: 'more' } as T;
  };
  const filters = { ...period, currency: 'USD', agent_id: 'a' };
  assert.equal((await readInbox(request, scope, filters, 'task', 'next+/=')(signal)).next_cursor, 'more');
});

test('來源未知、無權與零筆可區分，不從頁面筆數推算總量或合併不同範圍', () => {
  const data: Inbox = {
    as_of: period.before,
    sources: [
      { kind: 'task', status: 'ok', total: 32, last_success_at: period.before },
      { kind: 'review', status: 'ok', total: 0, last_success_at: period.before },
      { kind: 'budget', status: 'unknown', last_success_at: null },
    ],
    items: [event, { ...event, scope: { ...scope, workspace_id: 'other' } },
      { ...event, kind: 'provider' }, { ...event, kind: 'budget' }],
  };
  const { known, visible } = inboxRows(data, scope);
  assert.deepEqual([...known], ['task', 'review']);
  assert.deepEqual(visible, [event]);
  assert.equal(inboxRows(data, {}).visible.length, 2);
  assert.equal(data.sources[0].total, 32);
  assert.equal(inboxRows({ ...data, sources: [data.sources[2]] }, scope).known.size, 0);
});

test('統計權不能開啟任務診斷，撤權或跨 Workspace 同名專案沒有入口', () => {
  const actor = session('statistics.read');
  assert.equal(itemHref(actor, event, period, '#overview'), undefined);
  actor.assignments[0].actions.push('settings.read');
  const link = itemHref(actor, event, period, '#overview')!;
  assert.equal(link.split('?')[0], '#tasks/job');
  assert.deepEqual(Object.fromEntries(new URLSearchParams(link.split('?')[1])), {
    ...scope, ...period, status: 'failed', return_to: '#overview',
  });
  assert.equal(itemHref(actor, { ...event, scope: { ...scope, workspace_id: 'other' } }, period, ''), undefined);
  actor.assignments[0].revoked_at = period.before;
  assert.equal(itemHref(actor, event, period, ''), undefined);
});

test('依來源授權導覽到專案預算、Key、草稿或平台服務', () => {
  const actor = session('cost.read', 'key.issue', 'release.publish', 'provider.read');
  const href = (patch: Partial<InboxItem>) => itemHref(actor, { ...event, ...patch }, period, '#overview');
  assert.equal(href({ kind: 'key' }), '#api-keys?workspace_id=w&project_id=p');
  assert.match(href({ kind: 'budget', source_id: 'USD' })!, /^#costs\?workspace_id=w&project_id=p&currency=USD&view=budgets&/);
  assert.match(href({ kind: 'review', object_key: 'agent/job' })!, /^#projects\/p\/agents\?workspace_id=w&agent_id=agent&draft_id=job&/);
  assert.equal(href({ kind: 'provider', scope: {} }), undefined);
  actor.assignments[0].scope = {};
  assert.equal(href({ kind: 'provider', scope: {} }), '#providers/job');
  assert.equal(href({ kind: 'review', scope: {} }), undefined);
});
