import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { renderToStaticMarkup } from 'react-dom/server';
import { rules } from './action-rules';
import { DataEndpoints } from './endpoints';
import { FormFields } from './form';
import { formOf, parseForm } from './form-read';
import { availableActions, context, isDanger, pages, rowId, rowTitle } from './pages';
import { Overview } from './overview';
import { routes } from './generated/admin-routes';
import { endpoint } from './api';

const spec = JSON.parse(readFileSync('../../contracts/openapi-v1.json', 'utf8'));
const scope = { workspaceId: 'ws', projectId: 'prj_main' };

test('every page and action resolves to a live operation and renders its request fields', () => {
  for (const page of pages) {
    assert.equal(routes[page.list].method, 'GET');
    for (const [id] of [...page.actions, ...page.row, ...(page.related?.row ?? [])]) {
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

test('overview links resolve to pages and endpoints use the public gateway address', (t) => {
  Object.defineProperty(globalThis, 'location', {
    configurable: true,
    value: { origin: 'https://gateway.example' },
  });
  t.after(() => { Reflect.deleteProperty(globalThis, 'location'); });
  const html = renderToStaticMarkup(<Overview scope={scope} actor="first" />);
  assert.ok(html.includes('https://gateway.example/v1/projects/prj_main/mcp'));
  for (const [, slug] of html.matchAll(/href="#([^"?]+)/g)) assert.ok(pages.some((page) => page.slug === slug), slug);
  const urls = renderToStaticMarkup(<DataEndpoints projectId="prj_main" alias="summary bot" />);
  assert.ok(urls.includes('/v1/projects/prj_main/agents/summary%20bot/.well-known/agent-card.json'));
  assert.ok(urls.includes('/v1/projects/prj_main/mcp'));
  assert.ok(!renderToStaticMarkup(<Overview scope={{ ...scope, projectId: '' }} actor="first" />).includes('/mcp'));
});

test('actions follow the state of the row', () => {
  const keys = pages.find((p) => p.slug === 'keys')!;
  const ids = (status: string) => availableActions(keys, { status }, 'me').map(([id]) => id);
  assert.ok(ids('active').includes('suspendWorkspaceKey') && !ids('active').includes('resumeWorkspaceKey'));
  assert.ok(ids('suspended').includes('resumeWorkspaceKey') && !ids('suspended').includes('rotateWorkspaceKey'));
  assert.deepEqual(ids('revoked'), []);
  const agents = pages.find((p) => p.slug === 'agents')!;
  const review = (row: Record<string, unknown>) => {
    const [, title] = availableActions(agents, row, 'me').find(([id]) => id === 'requestReleaseReview')!;
    return [title, context(agents, {}, row).action];
  };
  assert.deepEqual(review({ published: true, publishableRevision: 2 }), ['送審發布', 'publish']);
  assert.deepEqual(review({ published: true }), ['申請停用', 'disable']);
  assert.deepEqual(review({ published: false }), ['申請啟用', 'enable']);
});

test('irreversible actions are marked, explained and named by row', () => {
  for (const page of pages)
    for (const action of page.row)
      if (isDanger(action) && page.slug !== 'agents')
        assert.ok(rules[action[0]]?.note, action[0]);
  assert.equal(rowTitle({ id: 'x', name: '摘要' }), '摘要');
  const slugs = pages.map((page) => page.slug);
  assert.equal(new Set(slugs).size, slugs.length);
  const costs = pages.find((page) => page.slug === 'costs')!;
  assert.notEqual(rowId(costs, { taskId: 't', source: 'reported' }), rowId(costs, { taskId: 't', source: 'estimated' }));
});

test('form rules only name fields that exist in the contract', () => {
  for (const [id, rule] of Object.entries(rules)) {
    const form = formOf(id as keyof typeof rules);
    const text = JSON.stringify(form) + JSON.stringify(spec.components.schemas);
    for (const name of [...(rule.omit ?? []), ...Object.keys(rule.fixed ?? {}), ...Object.keys(rule.help ?? {})])
      assert.ok(text.includes(`"${name.split('.').pop()}"`), `${id}: ${name}`);
  }
});

test('a review offers the action that applies and names the matching revision', () => {
  const page = pages.find((p) => p.slug === 'agents')!;
  const offered = (row: Record<string, unknown>) => {
    const { action, revision } = context(page, scope, { id: 'a', revision: 4, ...row });
    return [action, revision];
  };
  assert.deepEqual(offered({ published: false, publicationRevision: 4, publishableRevision: 4 }), ['publish', 4]);
  assert.deepEqual(offered({ published: true, publicationRevision: 1, publishableRevision: 4 }), ['publish', 4]);
  assert.deepEqual(offered({ published: true, publicationRevision: 1 }), ['disable', 1]);
  assert.deepEqual(offered({ published: false, publicationRevision: 1 }), ['enable', 1]);

  const revisions = { publicationRevision: 1, publishableRevision: 4 };
  for (const [action, revision] of [['publish', 4], ['disable', 1]] as const) {
    const body = { action, revision: 4 };
    rules.requestReleaseReview!.finish!({ values: {}, body }, revisions, {} as never);
    assert.equal(body.revision, revision);
  }
});

test('an archived workspace can only be restored', () => {
  const page = pages.find((p) => p.slug === 'workspaces')!;
  const offered = (row: Record<string, unknown>) => availableActions(page, row, 'me').map(([, title]) => title);
  assert.deepEqual(offered({ id: 'w', status: 'active' }), ['更名', '封存']);
  assert.deepEqual(offered({ id: 'w', status: 'archived' }), ['恢復']);
  assert.deepEqual(offered({ id: 'w' }), []);
  const next = (status: string) => context(page, {}, { id: 'w', status });
  assert.deepEqual([next('active').status, next('archived').status, next('active').workspaceId], ['archived', 'active', 'w']);
});
