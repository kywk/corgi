import assert from 'node:assert/strict';
import test from 'node:test';
import { AdminError, type AdminRequest, type AdminSession } from '../api';
import { loginReturn, parseRoute, projectHref } from '../routes';
import { pageAllowed } from '../workbench/workbench-access';
import type { WorkbenchAssignment } from '../workbench/workbench-auth';
import { canEditSubprojects, readSubprojects } from './subproject-policy';

const scope = { workspace_id: 'W', project_id: 'P' };
const admin: WorkbenchAssignment = {
  id: 'admin', role: 'workspace admin', scope: { workspace_id: 'W' }, revision: 1,
  actions: ['settings.read', 'project.write'],
};
const session = (...assignments: WorkbenchAssignment[]): AdminSession => ({
  actor: { kind: 'human', id: 'operator' }, assignments, workspaces: [{ id: 'W', project_ids: ['P'] }],
});

test('SP13 deep links require a named reader in the selected project', () => {
  const href = projectHref(scope, 'subprojects');
  const route = parseRoute(href.slice(1));
  assert.equal(loginReturn(route), href);
  assert.ok(parseRoute('projects/P/subprojects').notFound);
  assert.ok(parseRoute('projects/P/subprojects?workspace_id=W&project_id=Q').notFound);
  const allowed = (user: AdminSession) => pageAllowed('projects', user, route.scope, route.id, route.detail, true);
  assert.ok(allowed(session({ ...admin, role: 'business manager', actions: ['settings.read'] })));
  assert.ok(!allowed(session({ ...admin, actions: ['project.write'] })));
  assert.ok(!allowed(session({ ...admin, scope: { ...scope, project_id: 'Q' } })));
  assert.ok(!allowed({ ...session(admin), actor: { kind: 'token', id: 'token' } }));
});

test('SP13 writes require project.write on the same active workspace admin assignment', () => {
  assert.ok(canEditSubprojects(session(admin), scope));
  const read = { ...admin, actions: ['settings.read'] };
  for (const other of [
    { ...admin, scope: { workspace_id: 'other' } },
    { ...admin, scope },
    { ...admin, role: 'business manager' as const },
    { ...admin, role: 'superadmin' as const, scope: {}, actions: ['*'] },
    { ...admin, revoked_at: '2026-01-01' },
  ]) {
    assert.ok(!canEditSubprojects(session(read, { ...other, id: 'other' }), scope));
  }
});

test('SP13 rejects a mixed directory before displaying any row', async () => {
  const row = { workspaceId: 'W', parentProjectId: 'P' };
  for (const invalid of [{ ...row, workspaceId: 'other' }, { ...row, parentProjectId: 'Q' }]) {
    const request: AdminRequest = async <T>() => ({ subprojects: [row, invalid] }) as T;
    await assert.rejects(readSubprojects(request, scope, new AbortController().signal),
      error => error instanceof AdminError && error.status === 404);
  }
});

test('SP22 binding.manage requires a named admin assignment on the owning workspace', () => {
  const binding = { ...admin, actions: ['settings.read', 'binding.manage'] };
  const allowed = (user: AdminSession) => canEditSubprojects(user, scope, 'binding.manage');
  assert.ok(allowed(session(binding)));
  assert.ok(!allowed(session(admin)));
  assert.ok(!allowed(session(admin, { ...binding, scope: { workspace_id: 'other' } })));
  assert.ok(!allowed(session({ ...binding, role: 'workspace manager' })));
  assert.ok(!allowed({ ...session(binding), actor: { kind: 'token', id: 'token' } }));
});
