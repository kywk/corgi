import assert from 'node:assert/strict';
import { test } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest } from '../api';
import { TaskSummary, taskBudgetAPI } from './task-budgets';

const target = { scope: 'key', subject_id: 'source:lineage', period: 'day', currency: 'USD' } as const;

test('來源 Key 譜系按 UTC 查詢，新增預算以版本零送出最小貨幣單位字串', async () => {
  const inspected = new Error('inspected');
  const calls: { path: string; options?: RequestInit }[] = [];
  const request: AdminRequest = async (path, options) => {
    calls.push({ path, options });
    throw inspected;
  };
  const api = taskBudgetAPI(request, 'demo:workspace');
  const controller = new AbortController();
  const query = { ...target, at: '2026-01-01T00:00:00Z' };
  await assert.rejects(api.read(query, controller.signal), inspected);
  const url = new URL(calls[0].path, 'https://example.invalid');
  assert.equal(url.pathname, '/workspaces/demo%3Aworkspace/task-budgets');
  assert.deepEqual(Object.fromEntries(url.searchParams), query);
  assert.equal(calls[0].options?.signal, controller.signal);
  const draft = { mode: 'shadow', limit_minor: '9007199254740993', reason: '首次設定' } as const;
  await assert.rejects(api.save(target, draft, 0), inspected);
  assert.equal(calls[1].path, url.pathname);
  assert.equal(calls[1].options?.method, 'PUT');
  assert.deepEqual(JSON.parse(String(calls[1].options?.body)), { ...target, ...draft, expected_version: 0 });
});

test('彙總精確加總已結算與預留，區分未設定、僅警示及無法計價', () => {
  const report = { ...target, from: '2026-01-01T00:00:00Z', before: '2026-01-02T00:00:00Z',
    version: 1, settled_minor: '9007199254740993', reserved_minor: '2', limit_minor: '9007199254740992' };
  const html = renderToStaticMarkup(<TaskSummary report={{ ...report, mode: 'shadow', state: 'shadow_limit_reached' }} />);
  assert.match(html, /任務成功費彙總（USD）/);
  assert.match(html, /9,007,199,254,740,995/);
  assert.match(html, /超出額度<strong[^>]*>3</);
  assert.match(html, /已達上限，僅警示/);
  const empty = renderToStaticMarkup(<TaskSummary report={{ ...report, mode: 'none', state: 'normal', version: 0, limit_minor: '0' }} />);
  assert.match(empty, /未設定/);
  assert.doesNotMatch(empty, /剩餘額度|超出額度/);
  const missing = renderToStaticMarkup(<TaskSummary report={{ ...report, mode: 'hard', state: 'unpriced' }} />);
  assert.match(missing, /缺少費率或幣別不符/);
});

test('拒絕錯誤譜系與可能已失去精度的數值回應', async () => {
  const report = { ...target, from: '2026-01-01T00:00:00Z', before: '2026-01-02T00:00:00Z',
    version: 0, mode: 'none', state: 'normal', settled_minor: '0', reserved_minor: '0', limit_minor: '0' };
  for (const change of [{ subject_id: 'other' }, { currency: 'TWD' }, { settled_minor: 1000 }]) {
    const request: AdminRequest = async <T,>() => ({ ...report, ...change }) as T;
    await assert.rejects(taskBudgetAPI(request, 'demo').read(target, new AbortController().signal), { status: 502 });
  }
});
