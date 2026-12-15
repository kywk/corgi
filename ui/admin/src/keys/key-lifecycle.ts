import type { KeyEntry } from '../api';
import type { GovernanceSettings } from '../governance-settings';

export const millisecondsPerDay = 24 * 60 * 60 * 1000;
export type KeyLifecycleFilter = '' | 'idle' | 'expiring';
type IdleThresholds = Pick<GovernanceSettings, 'idle_prod_notify_days' | 'idle_non_prod_notify_days'>;

export function projectKeyStatus(key: KeyEntry, now: number): NonNullable<KeyEntry['status']> {
  if ((key.revokeAfter && Date.parse(key.revokeAfter) <= now) || key.revokedAt || key.status === 'revoked') return 'revoked';
  if (key.expiresAt && Date.parse(key.expiresAt) <= now) return 'expired';
  return key.status ?? 'active';
}

export function matchesKeyLifecycle(key: KeyEntry, filter: KeyLifecycleFilter, now: number, settings?: IdleThresholds) {
  if (!filter) return true;
  const status = projectKeyStatus(key, now);
  if (status === 'expired' || status === 'revoked') return false;
  if (filter === 'expiring') {
    return key.expiresAt !== null && Date.parse(key.expiresAt) <= now + 30 * millisecondsPerDay;
  }
  if (status === 'suspended') return key.suspendedReason === 'idle';
  if (!settings) return false;
  const days = key.environment === 'non_prod' ? settings.idle_non_prod_notify_days : settings.idle_prod_notify_days;
  return Date.parse(key.lastUsedAt ?? key.createdAt) <= now - days * millisecondsPerDay;
}
