import assert from 'node:assert/strict';
import test from 'node:test';
import type { KeyEntry } from '../api';
import { isPendingKeyHandover } from './key-handover';

test('the handover list includes eligible Keys before and after the suspension deadline', () => {
  const key: KeyEntry = {
    workspaceId: 'ws-notes', id: 'sample-key', revision: 1, lineageId: 'line', grants: [], name: 'Reports',
    createdAt: '2026-12-08T00:00:00Z', expiresAt: null, revokedAt: null, lastUsedAt: null,
  };
  assert.equal(isPendingKeyHandover({ ...key, handoverState: 'pending', status: 'active' }), true);
  assert.equal(isPendingKeyHandover({ ...key, handoverState: 'suspended_pending', status: 'suspended' }), true);
  assert.equal(isPendingKeyHandover({ ...key, handoverState: 'none', status: 'suspended' }), false);
  assert.equal(isPendingKeyHandover({ ...key, handoverState: 'pending', status: 'expired' }), false);
  assert.equal(isPendingKeyHandover({ ...key, handoverState: 'suspended_pending', status: 'revoked' }), false);
  assert.equal(isPendingKeyHandover(key), false);
});
