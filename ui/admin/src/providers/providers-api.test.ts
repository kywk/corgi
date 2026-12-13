import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminRequest } from '../api';
import { canApply, prepareApply, providerOperations, unfinished } from './providers-api';
import type { Preview, Result } from './providers-api';

const targets = ['summary-v1', 'review', 'reason', 'chat'].map(model_id => ({ model_id, enabled: false }));
const preview: Preview = {
  preview_id: 'preview-1', expires_at: '2026-12-12T00:10:00Z',
  items: targets.map((item, i) => ({ ...item, current_enabled: true, present: true, observed_version: i + 3,
    impact_complete: true, can_apply: true, dependencies: [{ kind: 'grant', workspace_id: 'w' }] })),
};

function client(...responses: unknown[]) {
  const calls: { path: string; method?: string; body: unknown }[] = [];
  const request: AdminRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, method: options?.method, body: JSON.parse(String(options?.body)) });
    const next = responses.shift();
    if (next instanceof Error) throw next;
    return next as T;
  };
  return { api: providerOperations(request), calls };
}

test('OpenAI 與 inbound 傳端點，outbound 省略端點與憑證，建立帶版本零', async () => {
  const { api, calls } = client();
  const details = { name: 'Atlas', enabled: true, expected_version: 0 };
  const connection = { endpoint: 'https://models.example.com/v1', credential: 'test-only' };
  await api.save('atlas', { ...details, ...connection, kind: 'openai_compatible' });
  await api.save('in', { ...details, ...connection, kind: 'mcp_manager', connection_mode: 'inbound' });
  await api.save('out', { ...details, ...connection, kind: 'mcp_manager', connection_mode: 'outbound' });
  assert.deepEqual(calls, [
    { method: 'PUT', path: '/providers/atlas', body: { ...details, ...connection, kind: 'openai_compatible' } },
    { method: 'PUT', path: '/providers/in', body: { ...details, ...connection, kind: 'mcp_manager', connection_mode: 'inbound' } },
    { method: 'PUT', path: '/providers/out', body: { ...details, kind: 'mcp_manager', connection_mode: 'outbound' } },
  ]);
});

test('I2 僅依各模型的觀察版本套用，逾時以原內容重送，部分結果排除已完成項', async () => {
  const items: Result[] = [
    { model_id: 'summary-v1', status: 'succeeded', version: 4, replayed: true },
    { model_id: 'review', status: 'conflict', reason_code: 'impact_changed', replayed: false },
    { model_id: 'reason', status: 'failed', reason_code: 'model_unavailable', replayed: false },
    { model_id: 'chat', status: 'not_executed', reason_code: 'forbidden', replayed: false },
  ];
  const { api, calls } = client(preview, new Error('timeout'), { items },
    { ...preview, preview_id: 'preview-2', items: preview.items.slice(1) });
  const body = prepareApply(await api.preview('team:atlas', targets));
  assert.equal(new Set(body.items.map(item => item.idempotency_key)).size, 4);
  assert.deepEqual(body.items.map(({ idempotency_key, ...item }) => item),
    targets.map((item, i) => ({ ...item, observed_version: i + 3 })));
  await assert.rejects(api.apply('team:atlas', body));
  const results = await api.apply('team:atlas', body);
  const retry = unfinished(body.items, results);
  assert.deepEqual(retry, targets.slice(1));
  const next = prepareApply(await api.preview('team:atlas', retry));
  assert.notEqual(next.items[0].idempotency_key, body.items[1].idempotency_key);
  assert.equal(next.preview_id, 'preview-2');
  const path = '/providers/team%3Aatlas/model-changes/';
  assert.deepEqual(calls[0], { path: path + 'preview', method: 'POST', body: { items: targets } });
  assert.deepEqual(calls[1], { path: path + 'apply', method: 'POST', body });
  assert.deepEqual(calls[2], calls[1]);
  assert.deepEqual(calls[3].body, { items: targets.slice(1) });
});

test('影響未知、不可套用、過期、版本不精確均阻擋確認', () => {
  const expiry = Date.parse(preview.expires_at);
  assert.equal(canApply(preview, expiry - 1), true);
  assert.equal(canApply(preview, expiry), false);
  for (const change of [{ impact_complete: false }, { can_apply: false }, { observed_version: 2 ** 53 }]) {
    assert.equal(canApply({ ...preview, items: [{ ...preview.items[0], ...change }] }, expiry - 1), false);
  }
});

test('空批、重複、超量不送出，來源回傳模型錯序時拒絕套用', async () => {
  const { api, calls } = client({ ...preview, items: [...preview.items].reverse() });
  await assert.rejects(api.preview('a', []));
  await assert.rejects(api.preview('a', [...targets, targets[0]]));
  await assert.rejects(api.preview('a', Array.from({ length: 101 }, (_, i) => ({ model_id: String(i), enabled: true }))));
  assert.equal(calls.length, 0);
  await assert.rejects(api.preview('a', targets));
  assert.equal(calls.length, 1);
});
