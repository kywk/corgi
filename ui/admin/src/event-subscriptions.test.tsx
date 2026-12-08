import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { adminResources } from './api';
import { EventSubscriptionsPage } from './event-subscriptions';
import { canManageEventSubscriptions } from './workbench-access';

test('訂閱表單提供凍結目錄的所有事件類型與投遞深連結', () => {
  const fixture = JSON.parse(readFileSync('../../contracts/fixtures/consumer-governance/events.json', 'utf8'));
  const client = adminResources(async () => { throw new Error('unexpected request'); });
  const html = renderToStaticMarkup(<EventSubscriptionsPage client={client} initialID="receiver:reports" />);
  const listed = Array.from(html.matchAll(/name="event_types" value="([^"]+)"/g), match => match[1]);
  assert.deepEqual(listed.sort(), fixture.events.map((event: { type: string }) => event.type).sort());
  assert.match(html, /href="#event-subscriptions\/receiver%3Areports\/deliveries"/);
  assert.doesNotMatch(html, /admin-token-value/);
});

test('事件訂閱入口只提供具 Project 或全域範圍的平台管理者', () => {
  assert.equal(canManageEventSubscriptions({ role: 'platform_admin', grants: [
    { role: 'platform_admin', scope: { project_id: 'reports' } },
  ] }), true);
  assert.equal(canManageEventSubscriptions({ role: 'platform_admin', grants: [
    { role: 'platform_admin', scope: { project_id: 'reports', workspace_id: 'qa' } },
  ] }), false);
  assert.equal(canManageEventSubscriptions({ role: 'project_admin', grants: [
    { role: 'project_admin', scope: { project_id: 'reports' } },
  ] }), false);
});
