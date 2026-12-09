import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminSession, KeyEntry } from './api';
import { canSuspendProjectKey } from './key-suspension';

const key: KeyEntry = {
  id: 'key-sample', project_id: 'legacy-project', name: 'Reports', role: 'project',
  workspace_ids: ['reports'], created_at: '2026-12-08T00:00:00Z',
  expires_at: null, revoked_at: null, last_used_at: null,
};

test('suspension requires a covering grant for the whole Key', () => {
  const session: AdminSession = {
    role: 'project_admin',
    grants: [{ role: 'project_admin', scope: { project_id: 'legacy-project' } }],
    workbench: {
      assignments: [{
        id: 'reports-admin', role: 'workspace admin', scope: { workspace_id: 'reports-team' },
        revision: 1, actions: ['key.issue', 'key.suspend'],
      }],
      workspaces: [{
        id: 'reports-team', project_ids: ['reports-project'],
        legacy_scopes: [{ project_id: 'reports-project', legacy_scope: { project_id: 'legacy-project', workspace_id: 'reports' } }],
      }],
    },
  };
  assert.equal(canSuspendProjectKey(session, key), true);
  assert.equal(canSuspendProjectKey(session, { ...key, workspace_ids: ['reports', 'billing'] }), false);
  assert.equal(canSuspendProjectKey(session, { ...key, role: 'project_admin', workspace_ids: [] }), false);
  assert.equal(canSuspendProjectKey({ ...session, workbench: undefined }, key), false);
  const platform: AdminSession = { role: 'platform_admin', grants: [{ role: 'platform_admin', scope: {} }] };
  assert.equal(canSuspendProjectKey(platform, { ...key, role: 'project_admin', workspace_ids: [] }), true);
});
