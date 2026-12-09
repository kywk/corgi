import assert from 'node:assert/strict';
import test from 'node:test';
import type { KeyEntry } from './api';
import { matchesKeyLifecycle, millisecondsPerDay } from './key-lifecycle';

const now = Date.parse('2026-12-08T00:00:00Z');
const at = (days: number) => new Date(now + days * millisecondsPerDay).toISOString();
const settings = { idle_prod_notify_days: 10, idle_non_prod_notify_days: 4 };
const key: KeyEntry = {
  id: 'sample-key', project_id: 'sample-project', name: '報表整合', role: 'project', workspace_ids: ['reports'],
  created_at: at(-4), expires_at: at(90), revoked_at: null, last_used_at: null,
};

test('idle uses the current environment threshold and falls back to issue time', () => {
  assert.equal(matchesKeyLifecycle({ ...key, environment: 'non_prod' }, 'idle', now, settings), true);
  assert.equal(matchesKeyLifecycle(key, 'idle', now, settings), false);
  assert.equal(matchesKeyLifecycle({ ...key, created_at: at(-10) }, 'idle', now, settings), true);
  assert.equal(matchesKeyLifecycle({ ...key, created_at: at(-10), last_used_at: at(-1) }, 'idle', now, settings), false);
});

test('idle shows confirmed idle suspensions when the actor cannot read governance settings', () => {
  const paused = { ...key, status: 'suspended' } as const;
  assert.equal(matchesKeyLifecycle({ ...paused, suspended_reason: 'idle' }, 'idle', now), true);
  assert.equal(matchesKeyLifecycle({ ...paused, suspended_reason: '維護' }, 'idle', now, settings), false);
  assert.equal(matchesKeyLifecycle({ ...key, created_at: at(-100) }, 'idle', now), false);
  assert.equal(matchesKeyLifecycle({ ...paused, suspended_reason: 'idle', revoked_at: at(-1) }, 'idle', now), false);
});

test('expiring includes only unexpired, non-revoked Keys within the 30-day window', () => {
  assert.equal(matchesKeyLifecycle({ ...key, expires_at: at(30) }, 'expiring', now), true);
  assert.equal(matchesKeyLifecycle({ ...key, status: 'suspended', expires_at: at(1) }, 'expiring', now), true);
  assert.equal(matchesKeyLifecycle({ ...key, expires_at: at(31) }, 'expiring', now), false);
  assert.equal(matchesKeyLifecycle({ ...key, status: 'active', expires_at: at(0) }, 'expiring', now), false);
  assert.equal(matchesKeyLifecycle({ ...key, expires_at: at(1), revoke_after: at(0) }, 'expiring', now), false);
  assert.equal(matchesKeyLifecycle({ ...key, expires_at: null }, 'expiring', now), false);
});
