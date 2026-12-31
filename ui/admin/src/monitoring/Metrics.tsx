import { hasCapacity, OpenAttempts } from './Live';
import { DataTable } from '../components/DataTable';
import { basis, clock, duration, levels, metrics, missing, missingReason, number, outcomes, percent, period, rate, sample, countTitle } from './format';
import type { Distribution, Level, Summary, Live } from './types';
import { scope } from '../i18n';

const t = scope('monitoring');

export type Stats = { current: Summary; previous?: Summary; level: Level; zone: string; completeSince?: Summary['completeSince'] };
export function Totals({
  current, previous, level, zone, live, incompleteCapacity,
}: Stats & { live?: Live; incompleteCapacity?: boolean }) {
  const main = metrics(current, level);
  const prior = previous && metrics(previous, level);
  const slots = live?.agents;
  const cells = [
    [countTitle(level), number(main.count), prior && number(prior.count)],
    [
      level === 'service' ? t('serviceSuccessRate') : t('successRate'),
      rate(main.results.success),
      prior && rate(prior.results.success),
      sample(main.results.success),
    ],
    [
      level === 'agent' ? t('averageAttempt') : t('averageResponse'),
      duration(main.duration.averageMs),
      prior && duration(prior.duration.averageMs),
      sample(main.duration.coverage),
    ],
  ];
  return (
    <>
      <div className="mon-grid">
        {cells.map(([title, value, before, hint]) => (
          <div key={title}>
            {title}
            <strong>{value}</strong>
            {hint && <small>{hint}</small>}
            {before && <small>{t('previousValue', { value: before })}</small>}
          </div>
        ))}
        {live && (
          <>
            <OpenAttempts live={live} />
            <div>
              {t('slotsTotal')}
              <strong>
                {!incompleteCapacity && slots?.length && slots.every(hasCapacity)
                  ? slots.reduce((n, s) => n + s.occupied, 0) + ' / ' + slots.reduce((n, s) => n + s.slots, 0)
                  : t('notEnough')}
              </strong>
            </div>
          </>
        )}
      </div>
      <p className="faint">
        {levels[level]} · {period(current.window, zone)} {zone}
        {previous && (
          <>
            <br />
            {t('previousValue', { value: period(previous.window, zone) })}
          </>
        )}
        <br />
        {basis(level)} {t('basis.note')}
      </p>
    </>
  );
}

function Durations({ summary: s }: { summary: Summary }) {
  type Row = Distribution & { name: string };
  const rows = [
    { name: t('response'), ...s.response },
    { name: t('queue'), ...s.queue },
    { name: t('attemptRun'), ...s.attemptDuration },
  ];
  return (
    <DataTable
      caption={t('durations')}
      rows={rows}
      rowKey={(r) => r.name}
      rowName={(r) => r.name}
      columns={[
        { key: 'name', label: t('item'), render: (r) => r.name },
        ...(['averageMs', 'p50Ms', 'p95Ms', 'p99Ms', 'totalMs'] as const).map((key, i) => ({
          key,
          label: [t('average'), 'P50', 'P95', 'P99', t('total')][i],
          numeric: true,
          render: (r: Row) => (r.coverage.numerator ? duration(r[key]) : missing()),
        })),
        {
          key: 'coverage',
          label: t('coverage'),
          numeric: true,
          render: (r) => (
            <>
              {rate(r.coverage)} · {sample(r.coverage)}
            </>
          ),
        },
      ]}
    />
  );
}
const seconds = (value: number | null) => duration(value == null ? null : value * 1000);
export function Breakdown({ current: s, level, zone, completeSince }: Stats) {
  const dates = Object.entries({ ...completeSince, ...s.completeSince });
  const results = s[level],
    c = s.capacity;
  const rates = [results.failure, s.retryRate, s.reassignmentRate, s.firstSuccessRate, results.coverage];
  return (
    <>
      <h3>{t('countsAndResults')}</h3>
      <p>
        {t('totals', {
          calls: number(s.externalCalls),
          delegations: number(s.delegations),
          attempts: number(s.attempts),
          perHour: number(s.completedPerHour),
        })}
      </p>
      <div className="mon-grid">
        {rates.map((r, i) => (
          <div key={i}>
            {[t('failureRate'), t('retryRate'), t('reassignmentRate'), t('firstSuccessRate'), t('resultCoverage')][i]}
            <strong>{rate(r)}</strong>
            <small>{sample(r)}</small>
          </div>
        ))}
      </div>
      <p>
        {Object.entries(results.outcomes ?? {})
          .map(([key, n]) => (outcomes[key] ?? key) + ' ' + n)
          .join(' · ')}{' '}
        · {t('consecutiveFailures', { count: s.consecutiveFailures })}
      </p>
      <h3>{t('durations')}</h3>
      <Durations summary={s} />
      <h3>{t('runCapacity')}</h3>
      {c.missingReason || c.busyRate == null ? (
        <p>{missingReason(c.missingReason || 'incomplete_capacity')}</p>
      ) : (
        <p>
          {t('capacity.summary', {
            busy: percent(c.busyRate),
            used: number(c.occupiedSlotSeconds),
            total: number(c.slotSeconds),
            peak: c.peakConcurrency,
            idle: seconds(c.averageIdleSeconds),
            saturated: seconds(c.saturatedSeconds),
            count: c.saturationPeriods,
            longest: seconds(c.longestHighLoadSeconds),
          })}
        </p>
      )}
      {!dates.length && <small>{t('completeSince.unknown')}</small>}
      {dates.map(([metric, date]) => (
        <small key={metric}>
          {t('completeSince', { metric, date: clock(zone)(date) })}
        </small>
      ))}
    </>
  );
}
