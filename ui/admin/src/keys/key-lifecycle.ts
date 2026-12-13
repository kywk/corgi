import type { KeyEntry } from '../api';
import type { GovernanceSettings } from '../governance-settings';

export const millisecondsPerDay = 24 * 60 * 60 * 1000;
export type KeyLifecycleFilter = '' | 'idle' | 'expiring';
type IdleThresholds = Pick<GovernanceSettings, 'idle_prod_notify_days' | 'idle_non_prod_notify_days'>;

export function projectKeyStatus(key: KeyEntry, now: number): NonNullable<KeyEntry['status']> {
  if (key.revoked_at || key.status === 'revoked') return 'revoked';
  if (key.expires_at && Date.parse(key.expires_at) <= now) return 'expired';
  return key.status ?? 'active';
}

export function matchesKeyLifecycle(key: KeyEntry, filter: KeyLifecycleFilter, now: number, settings?: IdleThresholds) {
  if (!filter) return true;
  const status = projectKeyStatus(key, now);
  if (status === 'expired' || status === 'revoked' || (key.revoke_after && Date.parse(key.revoke_after) <= now)) return false;
  if (filter === 'expiring') {
    return key.expires_at !== null && Date.parse(key.expires_at) <= now + 30 * millisecondsPerDay;
  }
  if (status === 'suspended') return key.suspended_reason === 'idle';
  if (!settings) return false;
  const days = key.environment === 'non_prod' ? settings.idle_non_prod_notify_days : settings.idle_prod_notify_days;
  return Date.parse(key.last_used_at ?? key.created_at) <= now - days * millisecondsPerDay;
}
