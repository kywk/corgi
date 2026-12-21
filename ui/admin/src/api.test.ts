import test from 'node:test';
import assert from 'node:assert/strict';
import { ApiError, createClient, endpoint } from './api';

const path = { workspaceId: 'workspace', projectId: 'prj_one' };

test('project path and audit query use separate encodings', () => {
  assert.equal(endpoint('listAgentGroups', path), '/v1/admin/workspaces/workspace/projects/prj_one/groups');
  assert.equal(
    endpoint('listAuditEvents', { workspaceId: 'team A', limit: 10, extra: 'x' }),
    '/v1/admin/audit?workspaceId=team+A&limit=10',
  );
  for (const projectId of ['', '..', 'other/project', 'other\\project']) {
    assert.throws(() => endpoint('listUpstreamAgents', { ...path, projectId }));
  }
});

test('LDAP session supplies CSRF for mutation and logout, never for reads', async (t) => {
  const client = createClient(() => assert.fail());
  const requests: RequestInit[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, init: RequestInit) => {
    requests.push(init);
    return init.method === 'DELETE'
      ? new Response(null, { status: 204 })
      : new Response('{}', { headers: { 'X-CSRF-Token': 'session-token' } });
  });
  await client.call('loginAdminLDAP', { body: { username: 'example', password: 'test' } });
  await client.call('listUpstreamAgents', { path });
  const body = {
    targetId: 'agent',
    targetType: 'upstreamAgent',
    revision: 3,
    action: 'publish',
    reason: 'ready',
  } as const;
  await client.call('requestReleaseReview', { path, body });
  await client.call('logoutAdminSession', {});
  await client.call('loginAdminSession', { body: { adminToken: 'test' } });
  assert.deepEqual(
    requests.map((r) => new Headers(r.headers).get('X-CSRF-Token')),
    [null, null, 'session-token', 'session-token', null],
  );
  assert.deepEqual(JSON.parse(String(requests[2].body)), body);
  assert.ok(requests.every((r) => r.credentials === 'same-origin' && r.cache === 'no-store'));
});

test('ProblemDetail retains conflict details and expires on HTTP 401 only', async (t) => {
  let expired = 0;
  const client = createClient(() => expired++);
  const responses = [
    new Response(JSON.stringify({ title: '衝突', status: 409, detail: '版本已變動', instance: '/a' }), {
      status: 409,
    }),
    new Response('<html>proxy</html>', { status: 403 }),
    new Response(null, { status: 401 }),
  ];
  t.mock.method(globalThis, 'fetch', async () => responses.shift());
  await assert.rejects(
    client.call('listReleaseReviews', { path }),
    (e) => e instanceof ApiError && e.problem.instance === '/a' && e.message === '版本已變動',
  );
  await assert.rejects(
    client.call('listWorkspaces', {}),
    (e) => e instanceof ApiError && e.problem.status === 403 && !e.message.includes('html'),
  );
  assert.equal(expired, 0);
  await assert.rejects(client.call('getAdminSession', {}), ApiError);
  assert.equal(expired, 1);
});
