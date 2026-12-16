import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest, AdminSession, GatewayTask } from '../api';
import { InstanceResults, LastSubmission, Observations, latestVisibleTask, listInstances } from './instances';
import { initial, listReviews } from './reviews';
import type { Workflow } from './workflow';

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

test('實際送件限有任務權限且預覽唯一對應的 Client 和配給版本，依新到舊比對', () => {
  const pin = { bindingId: 'bind_demo', bindingRevision: 2 };
  const render = (allowed: boolean, bindings = [pin], clients = [client]) => renderToStaticMarkup(
    <LastSubmission flow={{ can: () => allowed, scope } as unknown as Workflow} client={client}
      item={{ ...pin, itemId: 'item_a', name: 'reader', kind: 'agent', revision: 4, status: 'enabled' }}
      impact={{ bindings, clients, tasks: ['one', 'two'] }} />);
  assert.match(render(true), /查詢最後送件/);
  assert.match(render(false), /未獲任務查詢權限/);
  assert.match(render(true, [pin, { ...pin, bindingRevision: 1 }]), /無法從預覽確認/);
  assert.match(render(true, [pin], ['ac_other']), /無法從預覽確認/);
  const tasks = [{ ...scope, task_id: 'other' }, { ...scope, project_id: 'other', task_id: 'one' },
    { ...scope, task_id: 'two', created_at: updated }, { ...scope, task_id: 'one' }] as GatewayTask[];
  assert.equal(latestVisibleTask(scope, tasks, ['one', 'two'])?.created_at, updated);
  assert.equal(latestVisibleTask(scope, tasks, ['missing']), undefined);
});
