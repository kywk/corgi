import assert from 'node:assert/strict';
import test from 'node:test';
import type { KeyEntry } from './api';
import { isPendingKeyHandover } from './key-handover';

test('the handover list includes eligible Keys before and after the suspension deadline', () => {
  const key: KeyEntry = {
    id: 'sample-key', project_id: 'sample-project', name: 'Reports', role: 'project',
    workspace_ids: ['reports'], created_at: '2026-12-08T00:00:00Z',
    expires_at: null, revoked_at: null, last_used_at: null,
  };
  assert.equal(isPendingKeyHandover({ ...key, handover_state: 'pending', status: 'active' }), true);
  assert.equal(isPendingKeyHandover({ ...key, handover_state: 'suspended_pending', status: 'suspended' }), true);
  assert.equal(isPendingKeyHandover({ ...key, handover_state: 'none', status: 'suspended' }), false);
  assert.equal(isPendingKeyHandover({ ...key, handover_state: 'pending', status: 'expired' }), false);
  assert.equal(isPendingKeyHandover({ ...key, handover_state: 'suspended_pending', status: 'revoked' }), false);
  assert.equal(isPendingKeyHandover(key), false);
});
