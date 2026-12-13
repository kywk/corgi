import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { adminResources } from './api';
import { EventSubscriptionsPage } from './event-subscriptions';
import { canManageEventSubscriptions } from './workbench/workbench-access';

test('訂閱表單提供凍結目錄的所有事件類型與投遞深連結', () => {
  const fixture = JSON.parse(readFileSync('../../contracts/fixtures/consumer-governance/events.json', 'utf8'));
  const client = adminResources(async () => { throw new Error('unexpected request'); });
  const html = renderToStaticMarkup(<EventSubscriptionsPage client={client} initialID="receiver:reports" />);
  const listed = Array.from(html.matchAll(/name="event_types" value="([^"]+)"/g), match => match[1]);
  assert.deepEqual(listed.sort(), fixture.events.map((event: { type: string }) => event.type).sort());
  assert.match(html, /href="#event-subscriptions\/receiver%3Areports\/deliveries"/);
  assert.match(html, /name="workspace_id"/);
  assert.match(html, /name="project_id"/);
  assert.doesNotMatch(html, /admin-token-value/);
});

test('事件訂閱入口只提供具全域事件訂閱權限的角色', () => {
  assert.equal(canManageEventSubscriptions({
    actor: { kind: 'human', id: 'pw01-owner', role: 'superadmin' },
    workspaces: [],
    assignments: [{ id: 'platform', role: 'superadmin', scope: {}, revision: 1, actions: ['event.subscription.write'] }],
  }), true);
  assert.equal(canManageEventSubscriptions({
    actor: { kind: 'human', id: 'pw01-scoped', role: 'workspace admin' },
    workspaces: [{ id: 'ws-notes', project_ids: ['pr-notes'] }],
    assignments: [{ id: 'notes', role: 'workspace admin', scope: { workspace_id: 'ws-notes' }, revision: 1, actions: ['event.subscription.write'] }],
  }), false);
  assert.equal(canManageEventSubscriptions({
    actor: { kind: 'human', id: 'pw01-admin', role: 'workspace admin' },
    workspaces: [{ id: 'ws-notes', project_ids: ['pr-notes'] }],
    assignments: [{ id: 'notes', role: 'workspace admin', scope: { workspace_id: 'ws-notes' }, revision: 1, actions: ['key.issue'] }],
  }), false);
});
