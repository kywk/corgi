import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminSession, KeyEntry } from '../api';
import { canSuspendProjectKey } from './key-suspension';

const key: KeyEntry = {
  workspaceId: 'ws-notes', id: 'key-sample', revision: 1, lineageId: 'line', grants: [], name: 'Reports',
  createdAt: '2026-12-08T00:00:00Z', expiresAt: null, revokedAt: null, lastUsedAt: null,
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
  assert.equal(canSuspendProjectKey(session, { ...key, workspaceId: 'ws-records' }), false);
  assert.equal(canSuspendProjectKey({ ...session, assignments: [] }, key), false);
  assert.equal(canSuspendProjectKey({ ...session, assignments: [{ ...session.assignments[0], scope: { workspace_id: key.workspaceId, project_id: 'pr-notes' } }] }, key), false);
  const platform: AdminSession = {
    actor: { kind: 'human', id: 'pw01-owner', role: 'superadmin' },
    assignments: [{ id: 'platform', role: 'superadmin', scope: {}, revision: 1, actions: ['*'] }],
    workspaces: [],
  };
  assert.equal(canSuspendProjectKey(platform, { ...key, workspaceId: 'ws-records' }), true);
});
