import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest, AdminSession } from '../api';
import { BindingRuntime, InstanceResults, Observations, listInstances } from './instances';
import { initial, listReviews } from './reviews';
import type { Item } from './reviews';

const scope = { workspace_id: 'sample', project_id: 'demo' };
const client = 'ac_demo';
const session: AdminSession = {
  actor: { kind: 'human', id: 'operator' },
  assignments: [{ id: 'one', role: 'workspace manager', actions: ['instance.read'], scope, revision: 1 }],
  workspaces: [{ id: 'sample', project_ids: ['demo'] }],
};
const updated = '2026-01-01T12:00:00Z';
const first = { instanceId: 'example-a', lastSeen: '2026-01-01T11:59:59Z', expiresAt: '2026-01-02T11:59:59Z',
  appName: 'demo', appVersion: 'v2', sdkLanguage: 'java', sdkVersion: '1', manifestHash: '<script>test</script>' };

test('觀測固定專案、消費端、頁大小與取消訊號，續頁原樣編碼游標', async () => {
  const signal = new AbortController().signal;
  const paths: string[] = [];
  const request: AdminRequest = async (path, options) => {
    assert.equal(options?.signal, signal);
    assert.equal(options?.body, undefined);
    paths.push(path);
    throw new Error('checked');
  };
  for (const cursor of ['', 'a+b/=']) await assert.rejects(listInstances({ request, scope, client }, cursor, signal), /checked/);
  await assert.rejects(listReviews(request, scope, { ...initial, view: 'enabled' }, '', signal), /checked/);
  assert.equal(paths.pop(), '/workspaces/sample/projects/demo/registrations?limit=50&status=enabled');
  const base = '/workspaces/sample/projects/demo/access-clients/ac_demo/instances?limit=50';
  assert.deepEqual(paths, [base, base + '&cursor=a%2Bb%2F%3D']);
});

test('僅具名使用者在授權專案可選擇觀測，切換專案或撤權不洩漏個體入口', () => {
  const render = (user: AdminSession, project = scope) => renderToStaticMarkup(<Observations
    request={assert.fail} session={user} scope={project} client="" clients={[client]} />);
  assert.match(render(session), /ac_demo/);
  for (const html of [render(session, { ...scope, project_id: 'other' }),
    render({ ...session, actor: { kind: 'bootstrap', id: 'bootstrap' } }),
    render({ ...session, assignments: [{ ...session.assignments[0], revoked_at: updated }] })]) {
    assert.match(html, /未獲/);
    assert.doesNotMatch(html, /ac_demo/);
  }
  const html = renderToStaticMarkup(<Observations request={assert.fail} session={session} scope={scope} client={client} clients={[]} />);
  assert.match(html, /更新觀測/);
  assert.match(html, /下一頁個體/);
});

test('全範圍 90 秒統計不以本頁筆數推算，版本只彙整本頁，觀測不能充作送件', () => {
  const instances = [first, { ...first, instanceId: 'example-b', lastSeen: '2026-01-01T11:58:30Z' },
    { instanceId: 'example-c', lastSeen: '2026-01-01T11:50:00Z', expiresAt: first.expiresAt }];
  const render = (number: number) => renderToStaticMarkup(<InstanceResults page={{ onlineCount: 61, instances }} number={number} updated={updated} />);
  const html = render(1);
  for (const text of ['90 秒在線 61', '本頁 3 筆', '最後觀測（心跳）', 'demo · v2 · java · 1 × 2', 'SDK 未回報',
    first.lastSeen, first.expiresAt, 'example-c', '&lt;script&gt;']) assert.ok(html.includes(text), text);
  assert.doesNotMatch(html, /最後送件|<script>|Agent 離線/);
  assert.doesNotMatch(render(2), /最後觀測（心跳）/);
});

test('未回報個體與續頁到期提供不同下一步', () => {
  const render = (number: number) => renderToStaticMarkup(<InstanceResults page={{ onlineCount: 0, instances: [] }} number={number} updated={updated} />);
  assert.match(render(1), /尚未收到服務回報.*串接指南/);
  assert.match(render(2), /回到第一頁/);
  assert.doesNotMatch(render(2), /尚未收到服務回報/);
});

test('固定版本顯示四態、觀測、實際送件與個體數，未授權時隱藏', () => {
  const item: Item = { bindingId: 'bind_demo', bindingRevision: 2, itemId: 'item_a', name: 'read',
    kind: 'agent', revision: 4, status: 'enabled' };
  const render = (runtime?: Item['runtime'], allowed = true) => renderToStaticMarkup(
    <BindingRuntime item={{ ...item, runtime }} allowed={allowed} />);
  const busy = { enabled: true, online: 'online' as const, available: true, ready: false,
    reason: 'capacity_busy', observedAt: updated, lastSubmittedAt: first.lastSeen, instanceCount: 2 };
  const html = render(busy);
  for (const text of ['配給已啟用', '在線但忙碌', '可排隊', '無法立即執行', '最近觀測', updated, '最後送件', first.lastSeen, '個體數 · 2'])
    assert.ok(html.includes(text), text);
  assert.equal(render(busy, false), '');
  assert.match(render(), /狀態未知.*最後送件未知.*版本個體數未知/);
  const unknown = render({ enabled: true, online: 'unknown', available: false, ready: false, observedAt: updated });
  assert.match(unknown, /狀態未知.*不可送件.*最後送件 · 未知.*個體數 · 未知/);
  assert.doesNotMatch(unknown, /離線|個體數 · 0/);
  assert.match(render({ ...busy, online: 'offline', reason: undefined }), /離線.*可排隊/);
  assert.match(render({ ...busy, ready: true, reason: undefined }), /在線.*可送件 · 可立即執行/);
});
