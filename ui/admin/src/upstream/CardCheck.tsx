import { Time } from '../cells';
import { Badge } from '../components/feedback';
import type { UpstreamAgentSummary, UpstreamCardCheck } from './helpers';
import { join, scope } from '../i18n';

const t = scope('upstream');

const reasons = t.group('card.error.');

/** 只在內容不同時提醒，一時連不上不算變更。 */
export function CardBadge({ agent }: { agent: UpstreamAgentSummary }) {
  return agent.cardCheck?.status === 'drifted' ? <Badge tone="warn">{t('card.drifted')}</Badge> : null;
}

export function CardCheckResult({ check }: { check: UpstreamCardCheck | undefined }) {
  if (!check) return t('card.unchecked');
  return (
    <div className="card-check">
      {check.status === 'matched' && <Badge tone="good">{t('card.matches', { version: check.revision })}</Badge>}
      {check.status === 'drifted' && (
        <>
          <Badge tone="warn">{t('card.differs', { version: check.revision })}</Badge>
          <p>{t('card.changes', { fields: join(check.changes) })}</p>
          <p>{t('card.driftedHelp')}</p>
        </>
      )}
      {check.error && <p>{t('card.lastError', { reason: reasons[check.error] })}</p>}
      <small>
        {t.rich('card.checked', { time: <Time value={check.checkedAt} ago /> })}
      </small>
    </div>
  );
}
