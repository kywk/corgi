import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { Load } from './Live';
import type { Attempt, Live } from './types';

test('未結束嘗試分列開始證據，缺少容量觀測不推斷離線或閒置', () => {
  const agent = { workspaceId: 'w', sourceProjectId: 'p', agentId: 'a' };
  const attempt = { workspaceId: 'w', projectId: 'p', taskId: 'sent', agent } as Attempt;
  const live: Live = {
    at: '2026-01-01T00:00:00Z',
    queued: 0,
    longestWaitSeconds: 0,
    timeoutRisk: [],
    recent: [],
    activeTasks: [],
    dispatched: [attempt],
    running: [{ ...attempt, taskId: 'started', startedAt: '2025-12-31T23:59:00Z' }],
    agents: [
      { agent, connected: false, dispatchable: false, slots: 0, occupied: 0, utilization: null },
      { agent: { ...agent, agentId: 'b' }, connected: true, dispatchable: true, slots: 2, occupied: 0, utilization: null },
    ],
  };
  const html = renderToStaticMarkup(<Load live={live} zone="UTC" open={() => {}} />);
  assert.match(html, /已派工未結束<strong>2 筆/);
  assert.match(html, /已確認開始 1 筆 · 開始時間未知 1 筆/);
  assert.doesNotMatch(html, /離線|閒置|0 \/ 0/);
});
