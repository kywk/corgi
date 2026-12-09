import assert from 'node:assert/strict';
import { test } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { adminResources } from '../api';
import type { AdminRequest } from '../api';
import type { AdminRoute } from '../routes';
import { CostPage } from './costs';
import { gatewayEnterprise } from './scoped-client';

test('成本深連結帶回 Key 譜系與彙總方式', () => {
  const scope = { workspace_id: 'ws-notes', project_id: 'pr-notes' };
  const route: AdminRoute = {
    page: 'costs', id: '', detail: '', isEntry: false, notFound: false, scope,
    query: new URLSearchParams('key_lineage_id=key-sample-root&group_by=key_lineage'),
  };
  const render = () => renderToStaticMarkup(<CostPage scope={scope} route={route} onAccessLost={() => {}}
    read={async () => { throw new Error('unexpected cost read'); }} />);
  const html = render();
  assert.match(html, /name="key_lineage_id"[^>]*value="key-sample-root"/);
  assert.match(html, /<option value="key_lineage" selected="">依 Key 譜系與幣別<\/option>/);
  route.query.set('view', 'budgets');
  assert.doesNotMatch(render(), /name="(?:key_lineage_id|group_by)"/);
});

test('成本 API 客戶端傳遞譜系、分組、查詢期間與分頁', async () => {
  let url: URL | undefined;
  const checked = new Error('request inspected');
  const request: AdminRequest = async (path) => {
    url = new URL(path, 'https://example.invalid');
    throw checked;
  };
  const client = gatewayEnterprise(adminResources(request), request);
  assert.ok(client.costs);
  const filters = {
    workspace_id: 'ws-notes',
    project_id: 'pr-notes',
    key_lineage_id: 'key:sample-root',
    group_by: 'key_lineage',
    before: '2026-01-31T00:00:00Z',
    offset: '50',
  } as const;
  await assert.rejects(client.costs(filters, new AbortController().signal), error => error === checked);
  assert.equal(url?.pathname, '/costs');
  assert.deepEqual(Object.fromEntries(url?.searchParams ?? []), filters);
});
