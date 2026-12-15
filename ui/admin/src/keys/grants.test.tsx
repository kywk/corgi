import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { adminResources, type KeyEntry, type Project } from '../api';
import { managementAction, type WorkbenchRole } from '../workbench/workbench-auth';
import { grantChanges, GrantSummary, matchesProject, expandsGrants } from './grants';

const projects = ['A', 'B', 'C'].map(name => ({
  name, id: 'prj_' + name, slug: 'demo-' + name.toLowerCase(), status: 'active',
} as Project));
const grants = projects.map(p => ({
  projectId: p.id, actions: ['invoke'], targets: ['x'], enabled: true, createSubproject: false,
}));
const entry: KeyEntry = {
  id: 'k', name: 'Integration', workspaceId: 'W', lineageId: 'L', revision: 4,
  grants, createdAt: '', revokedAt: null, lastUsedAt: null, expiresAt: null,
};

test('AT-34 grant summaries retain all IDs, suspension and filtered selections', () => {
  const html = renderToStaticMarkup(<GrantSummary masked={false} entry={{ ...entry, status: 'suspended' }} projects={projects} />);
  const masked = renderToStaticMarkup(<GrantSummary masked entry={entry} projects={projects} />);
  assert.match(masked, /操作與發布目標已遮罩/);
  assert.doesNotMatch(masked, /invoke| · x</);
  assert.match(html, /invoke · x/);
  assert.match(html, /目前無法存取/);
  assert.match(html, /A、B，另 1 個/);
  for (const p of projects) {
    for (const input of [p.name, p.id, p.slug!]) {
      assert.ok(matchesProject(p, input));
      assert.ok(html.includes(input));
    }
  }
  assert.deepEqual(grantChanges(grants.slice(1), grants.slice(0, 2)), { 新增: ['prj_A'], 移除: ['prj_C'], 保留: ['prj_B'] });
});

test('AT-34 widening production permissions requires a new review', () => {
  assert.equal(expandsGrants(grants, grants.slice(1)), false);
  assert.equal(expandsGrants(grants, [{ ...grants[0], targets: ['*'] }]), true);
  assert.equal(expandsGrants(grants, [{ ...grants[0], actions: ['read'] }]), true);
  assert.equal(expandsGrants(grants.slice(1), grants), true);
});

test('AT-34 publisher may toggle targets only in the assigned project, even with unrelated actions', () => {
  const scope = { workspace_id: 'W', project_id: 'A' };
  const identity = (role: WorkbenchRole, kind = 'human') => ({
    actor: { id: 'actor', kind }, workspaces: [],
    assignments: [{ id: 'role', role, revision: 1, scope, actions: ['release.publish', 'project.write'] }],
  });
  const manager = identity('workspace manager');
  assert.ok(managementAction(manager, 'release.publish', scope));
  assert.ok(!managementAction(manager, 'project.write', scope));
  assert.ok(!managementAction(manager, 'release.publish', { ...scope, project_id: 'B' }));
  for (const role of ['audit', 'business manager', 'ai manager'] as const) {
    assert.ok(!managementAction(identity(role), 'release.publish', scope));
  }
  assert.ok(!managementAction(identity('superadmin', 'consumer'), 'release.publish', scope));
});

test('AT-34 mixed workspace or inconsistent pages fail closed', async () => {
  for (const [workspaceId, revision] of [['D', 4], ['W', 5]]) {
    const client = adminResources(async path => Response.json(path.endsWith('?cursor=next') ?
      { items: [{ ...entry, workspaceId }], revision } : { items: [], revision: 4, next_cursor: 'next' }).json());
    await assert.rejects(client.keys('W', new AbortController().signal), { status: revision === 4 ? 404 : 409 });
  }
});

test('AT-34 lifecycle writes address the workspace lineage with revision', async () => {
  const calls: unknown[] = [];
  const client = adminResources(async (path, init) => {
    calls.push([path, init?.method, JSON.parse(String(init?.body))]);
    return Response.json({}).json();
  });
  await client.updateKey(entry, { grants });
  await client.rotateKey(entry, 5);
  await client.revokeKey(entry, 'retired');
  assert.deepEqual(calls, [
    ['/workspaces/W/api-keys/L', 'PATCH', { revision: 4, grants }],
    ['/workspaces/W/api-keys/L/rotate', 'POST', { revision: 4, overlapDays: 5 }],
    ['/workspaces/W/api-keys/L/revoke', 'POST', { revision: 4, reason: 'retired' }],
  ]);
});
