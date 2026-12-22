import assert from 'node:assert/strict';
import test from 'node:test';
import type { KeyEntry } from '../api';
import { matchesKeyLifecycle, millisecondsPerDay } from './key-lifecycle';

const now = Date.parse('2026-12-08T00:00:00Z');
const at = (days: number) => new Date(now + days * millisecondsPerDay).toISOString();
const settings = { idle_prod_notify_days: 10, idle_non_prod_notify_days: 4 };
const key: KeyEntry = {
  environment: 'prod', status: 'active', workspaceId: 'ws-notes', id: 'sample-key', revision: 1, lineageId: 'line', grants: [], name: '報表整合',
  createdAt: at(-4), expiresAt: at(90), revokedAt: null, lastUsedAt: null,
} as unknown as KeyEntry;

test('idle uses the current environment threshold and falls back to issue time', () => {
  assert.equal(matchesKeyLifecycle({ ...key, environment: 'non_prod' }, 'idle', now, settings), true);
  assert.equal(matchesKeyLifecycle(key, 'idle', now, settings), false);
  assert.equal(matchesKeyLifecycle({ ...key, createdAt: at(-10) }, 'idle', now, settings), true);
  assert.equal(matchesKeyLifecycle({ ...key, createdAt: at(-10), lastUsedAt: at(-1) }, 'idle', now, settings), false);
});

test('idle shows confirmed idle suspensions when the actor cannot read governance settings', () => {
  const paused = { ...key, status: 'suspended' } as const;
  assert.equal(matchesKeyLifecycle({ ...paused, suspendedReason: 'idle' }, 'idle', now), true);
  assert.equal(matchesKeyLifecycle({ ...paused, suspendedReason: '維護' }, 'idle', now, settings), false);
  assert.equal(matchesKeyLifecycle({ ...key, createdAt: at(-100) }, 'idle', now), false);
  assert.equal(matchesKeyLifecycle({ ...paused, suspendedReason: 'idle', revokedAt: at(-1) }, 'idle', now), false);
});

test('expiring includes only unexpired, non-revoked Keys within the 30-day window', () => {
  assert.equal(matchesKeyLifecycle({ ...key, expiresAt: at(30) }, 'expiring', now), true);
  assert.equal(matchesKeyLifecycle({ ...key, status: 'suspended', expiresAt: at(1) }, 'expiring', now), true);
  assert.equal(matchesKeyLifecycle({ ...key, expiresAt: at(31) }, 'expiring', now), false);
  assert.equal(matchesKeyLifecycle({ ...key, status: 'active', expiresAt: at(0) }, 'expiring', now), false);
  assert.equal(matchesKeyLifecycle({ ...key, expiresAt: at(1), revokeAfter: at(0) }, 'expiring', now), false);
  assert.equal(matchesKeyLifecycle({ ...key, expiresAt: null }, 'expiring', now), false);
});
