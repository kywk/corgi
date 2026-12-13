import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminSession, KeyEntry } from '../api';
import { canSuspendProjectKey } from './key-suspension';

const key: KeyEntry = {
  workspace_id: 'ws-notes', id: 'key-sample', project_id: 'pr-notes', name: 'Reports',
  created_at: '2026-12-08T00:00:00Z', expires_at: null, revoked_at: null, last_used_at: null,
};

test('suspension requires an assignment with key.suspend covering the Key scope', () => {
  const session: AdminSession = {
    actor: { kind: 'human', id: 'pw01-admin', role: 'workspace admin' },
    assignments: [{
      id: 'reports-admin', role: 'workspace admin', scope: { workspace_id: 'ws-notes' },
      revision: 1, actions: ['key.issue', 'key.suspend'],
    }],
    workspaces: [{ id: 'ws-notes', project_ids: ['pr-notes'] }],
  };
  assert.equal(canSuspendProjectKey(session, key), true);
  assert.equal(canSuspendProjectKey(session, { ...key, workspace_id: 'ws-records' }), false);
  assert.equal(canSuspendProjectKey({ ...session, assignments: [] }, key), false);
  const platform: AdminSession = {
    actor: { kind: 'human', id: 'pw01-owner', role: 'superadmin' },
    assignments: [{ id: 'platform', role: 'superadmin', scope: {}, revision: 1, actions: ['*'] }],
    workspaces: [],
  };
  assert.equal(canSuspendProjectKey(platform, { ...key, workspace_id: 'ws-records' }), true);
});
