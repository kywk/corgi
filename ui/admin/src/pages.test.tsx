import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { renderToStaticMarkup } from 'react-dom/server';
import { rules } from './action-rules';
import { DeploymentContext, unknownDeployment } from './deployment';
import { DataEndpoints } from './endpoints';
import { FormFields } from './form';
import { term } from './format';
import { formOf, parseForm } from './form-read';
import { MountChanges, differences } from './mount-changes';
import { availableActions, context, isDanger, pages, pagesFor, relatedActions, rowId, rowTitle } from './pages';
import { Overview } from './overview';
import { routes } from './generated/admin-routes';
import { endpoint } from './api';

const spec = JSON.parse(readFileSync('../../contracts/openapi-v1.json', 'utf8'));
const scope = { workspaceId: 'ws', projectId: 'prj_main' };

test('every page and action resolves to a live operation and renders its request fields', () => {
  for (const page of pages) {
    assert.equal(routes[page.list].method, 'GET');
    for (const [id] of [...page.actions, ...page.row, ...(page.related ?? []).flatMap((related) => related.row)]) {
      const { path, method } = routes[id];
      assert.equal(spec.paths[path][method.toLowerCase()].operationId, id);
      renderToStaticMarkup(<FormFields id={id} initial={{}} />);
    }
  }
});

test('every change made from the console has a readable name in the audit list', () => {
  const reviews = new Set(['requestReleaseReview', 'approveReleaseReview', 'rejectReleaseReview']);
  for (const page of pages) {
    for (const [id] of [...page.actions, ...page.row, ...(page.related ?? []).flatMap((related) => related.row)]) {
      if (routes[id].method !== 'GET' && !reviews.has(id)) assert.notEqual(term(id), id, id);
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

test('Skill publication carries the selected draft version', () => {
  const data = new FormData();
  data.set('body.expectedDraftVersion', '7');
  data.set('body.idempotencyKey', 'request');
  assert.deepEqual(parseForm('publishProjectAgentResource', data).body, {
    expectedDraftVersion: 7,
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
  const visible = pagesFor({ assignments: [] });
  for (const [, slug] of html.matchAll(/href="#([^"?]+)/g)) assert.ok(visible.some((page) => page.slug === slug), slug);
  const urls = renderToStaticMarkup(<DataEndpoints projectId="prj_main" alias="summary bot" />);
  assert.ok(urls.includes('/v1/projects/prj_main/agents/summary%20bot/.well-known/agent-card.json'));
  assert.ok(urls.includes('/v1/projects/prj_main/mcp'));
  const configured = renderToStaticMarkup(
    <DeploymentContext value={{ ...unknownDeployment, publicUrl: 'https://public.example/gw/' }}>
      <DataEndpoints projectId="prj_main" />
    </DeploymentContext>,
  );
  assert.ok(configured.includes('https://public.example/gw/v1/projects/prj_main/mcp'));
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
  assert.notEqual(rowId(costs, { taskId: 't', at: '2026-12-01T00:00:00Z' }), rowId(costs, { taskId: 't', at: '2026-12-01T00:00:01Z' }));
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

test('account pages follow the role of the signed-in administrator', () => {
  const slugs = (role: 'superadmin' | 'workspace admin' | 'member') => pagesFor({ assignments: [{ workspaceId: 'w', role }] }).map((page) => page.slug);
  assert.ok(slugs('superadmin').includes('users') && slugs('superadmin').includes('members'));
  assert.ok(!slugs('workspace admin').includes('users') && slugs('workspace admin').includes('members'));
  assert.ok(!slugs('member').includes('users') && !slugs('member').includes('members') && slugs('member').includes('agents'));
  const members = pages.find((page) => page.slug === 'members')!;
  assert.deepEqual(availableActions(members, { userId: 'me' }, 'me'), []);
  assert.equal(availableActions(members, { userId: 'other' }, 'me').length, 2);
  const users = pages.find((page) => page.slug === 'users')!;
  assert.equal(endpoint('updateAdminUser', context(users, {}, { id: 'u1', login: 'a@b' })), '/v1/admin/users/u1');
});

test('a resource form asks for the kind once and a revoked version stays revoked', () => {
  const page = pages.find((item) => item.slug === 'resources')!;
  const create = renderToStaticMarkup(<FormFields id="createProjectAgentResource" initial={context(page, scope, {})} />);
  assert.match(create, /<select name="body\.kind" required=""/);
  assert.match(create, /Harness/);
  const versions = page.related!.find((related) => related.list === 'listProjectAgentResourceVersions')!;
  assert.equal(relatedActions(versions, { status: 'published' }).length, 1);
  assert.deepEqual(relatedActions(versions, { status: 'revoked' }), []);
  const values = { ...context(page, scope, { resourceId: 'r' }), revision: 3 };
  assert.match(endpoint('revokeProjectAgentResourceVersion', values), /agent-resources\/r\/versions\/3\/revoke$/);
});

test('a reviewer sees what changes for each member', () => {
  const mount = (resourceId: string, revision: number) => ({ resourceId, revision, kind: 'skill' as const, slug: resourceId, name: resourceId });
  const change = { agentId: 'a', agentName: '摘要工班', proposed: [mount('new', 1), mount('up', 3), mount('same', 2)], current: [mount('up', 1), mount('same', 2), mount('gone', 4)] };
  assert.deepEqual(differences(change).map((item) => [item.mount.resourceId, item.text]), [
    ['new', '新增第 1 版'], ['up', '第 1 版改為第 3 版'], ['same', '第 2 版，不變'], ['gone', '移除第 4 版'],
  ]);
  assert.match(renderToStaticMarkup(<MountChanges changes={[change]} />), /摘要工班/);
  assert.equal(renderToStaticMarkup(<MountChanges changes={[]} />), '');
});
