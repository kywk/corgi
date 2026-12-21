import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { renderToStaticMarkup } from 'react-dom/server';
import { FormFields, parseForm } from './form';
import { pages, context } from './pages';
import { DataEndpoints, Overview } from './overview';
import { availableActions } from './console';
import { routes } from './generated/admin-routes';
import { endpoint } from './api';

const spec = JSON.parse(readFileSync('../../contracts/openapi-v1.json', 'utf8'));
const scope = { workspaceId: 'ws', projectId: 'prj_main' };

test('every page and action resolves to a live operation and renders its request fields', () => {
  for (const page of pages) {
    assert.equal(routes[page.list].method, 'GET');
    for (const [id] of [...page.actions, ...page.row]) {
      const { path, method } = routes[id];
      assert.equal(spec.paths[path][method.toLowerCase()].operationId, id);
      renderToStaticMarkup(<FormFields id={id} initial={{}} />);
    }
  }
});

test('obsolete provider, node, and legacy agent pages/actions are removed', () => {
  const titles = new Set(pages.map((p) => p.title));
  for (const removed of ['供應商 Provider', '託管 Agent', '遠端 Agent', '節點 Node']) {
    assert.ok(!titles.has(removed), `unexpected obsolete page: ${removed}`);
  }
  const ops = new Set<string>(
    pages.flatMap((p) => [p.list, ...p.actions.map((a) => a[0]), ...p.row.map((r) => r[0])]),
  );
  for (const removedOp of ['reconcileProjectModel', 'reconcileRemoteUsage', 'listNodes', 'listWorkbenchProviders']) {
    assert.ok(!ops.has(removedOp), `unexpected obsolete operation: ${removedOp}`);
  }
  assert.deepEqual(spec.components.schemas.ReviewRequest.properties.targetType.enum, [
    'upstreamAgent',
    'group',
    'project',
  ]);
});

test('only a second person can decide pending reviews', () => {
  const page = pages.find((p) => p.list === 'listReleaseReviews')!;
  const row = { requestedBy: 'first', status: 'pending' };
  assert.deepEqual(availableActions(page, row, 'first'), []);
  assert.equal(availableActions(page, row, 'second').length, 2);
  assert.deepEqual(availableActions(page, { ...row, status: 'approved' }, 'second'), []);
});

test('subproject changes address the child, not the parent', () => {
  const page = pages.find((p) => p.list === 'listAdminSubprojects')!;
  assert.equal(
    endpoint('adminRenameSubproject', context(page, scope, { id: 'prj_child' })),
    '/v1/admin/workspaces/ws/projects/prj_child/subproject',
  );
});

test('Access Client grant form preserves booleans, action sets and revision', () => {
  const data = new FormData();
  for (const [key, value] of Object.entries({
    name: 'team',
    enabled: 'true',
    revision: '0',
    grants: '0',
    'grants.0.projectId': 'prj_main',
    'grants.0.enabled': 'true',
    'grants.0.createSubproject': 'false',
    'grants.0.targets': 'alpha\nbeta',
    'grants.0.actions': 'read',
  }))
    data.set('body.' + key, value);
  data.append('body.grants.0.actions', 'invoke');
  assert.deepEqual(parseForm('putAccessClient', data).body, {
    name: 'team',
    enabled: true,
    revision: 0,
    grants: [
      {
        projectId: 'prj_main',
        enabled: true,
        createSubproject: false,
        targets: ['alpha', 'beta'],
        actions: ['read', 'invoke'],
      },
    ],
  });
});

test('event subscriptions expose the complete event enum from v1', () => {
  const html = renderToStaticMarkup(<FormFields id="putConsumerEventSubscription" initial={{}} />);
  for (const event of spec.components.schemas.ConsumerEventType.enum) assert.ok(html.includes(event));
  assert.match(html, /body.workspaceId/);
  assert.match(html, /body.projectId/);
});

test('Skill publication carries the selected draft version and preflight', () => {
  const data = new FormData();
  data.set('body.expectedDraftVersion', '7');
  data.set('body.preflightId', 'check');
  data.set('body.idempotencyKey', 'request');
  assert.deepEqual(parseForm('publishProjectAgentResource', data).body, {
    expectedDraftVersion: 7,
    preflightId: 'check',
    idempotencyKey: 'request',
  });
});

test('overview separates management links from project and agent endpoints', (t) => {
  Object.defineProperty(globalThis, 'location', {
    configurable: true,
    value: { origin: 'https://gateway.example' },
  });
  t.after(() => { Reflect.deleteProperty(globalThis, 'location'); });
  const html = renderToStaticMarkup(<Overview projectId="prj_main" />);
  assert.match(html, /Control Plane/);
  assert.match(html, /Data Plane/);
  assert.ok(html.includes('https://gateway.example/v1/projects/prj_main/mcp'));
  for (const [, hash] of html.matchAll(/href="#([^"]+)"/g)) {
    assert.ok(pages.some((page) => page.title === decodeURIComponent(hash)));
  }
  const urls = renderToStaticMarkup(<DataEndpoints projectId="prj_main" alias="summary bot" />);
  assert.ok(urls.includes('/v1/projects/prj_main/agents/summary%20bot/.well-known/agent-card.json'));
  assert.ok(urls.includes('/v1/projects/prj_main/mcp'));
  assert.ok(!renderToStaticMarkup(<Overview projectId="" />).includes('/mcp'));
});
