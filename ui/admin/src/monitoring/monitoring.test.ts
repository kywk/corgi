import test from 'node:test';
import assert from 'node:assert/strict';
import { range } from './period';
import { pathFor } from './adapter';

test('同期按工作區日期切分，跨日光節約時間不偏移，迄日含整天', () => {
  const now = Date.parse('2026-03-09T04:30:00Z');
  assert.deepEqual(range({ period: 'week' }, 'America/New_York', now), {
    from: '2026-03-09T04:00:00.000Z',
    before: '2026-03-09T04:30:00.000Z',
    previousFrom: '2026-03-02T05:00:00.000Z',
    previousBefore: '2026-03-02T05:30:00.000Z',
  });
  const custom = range({ period: 'custom', start: '2026-03-08', end: '2026-03-08' }, 'Asia/Taipei', now);
  assert.equal(custom.from, '2026-03-07T16:00:00.000Z');
  assert.equal(custom.before, '2026-03-08T16:00:00.000Z');
});

test('失敗嘗試匯出沿用歷程範圍和結束時間，排除游標與畫面狀態', () => {
  const filters = {
    workspaceId: 'w',
    projectId: 'p',
    agentId: 'a',
    from: '2026-03-08T16:00:00Z',
    outcome: 'failure',
    unit: 'attempt',
    timeBasis: 'endedAt',
  };
  const values = { ...filters, cursor: 'next', limit: '50', selection: 'b', row: 'a' };
  const params = (path: string) => Object.fromEntries(new URLSearchParams(path.split('?')[1]));
  assert.deepEqual(params(pathFor('tasks', values)), { ...filters, cursor: 'next', limit: '50' });
  assert.deepEqual(params(pathFor('exports', values)), filters);
  assert.equal(pathFor('detail', { ...values, taskId: 'task#1' }), 'tasks/task%231?workspaceId=w&projectId=p');
});
