import { hasCapacity, OpenAttempts } from './Live';
import { DataTable } from '../components/DataTable';
import { basis, clock, duration, levels, metrics, missing, missingReason, number, outcomes, percent, period, rate, sample, unit } from './format';
import type { Distribution, Level, Summary, Live } from './types';

export type Stats = { current: Summary; previous?: Summary; level: Level; zone: string; completeSince?: Summary['completeSince'] };
export function Totals({
  current, previous, level, zone, live, incompleteCapacity,
}: Stats & { live?: Live; incompleteCapacity?: boolean }) {
  const main = metrics(current, level);
  const prior = previous && metrics(previous, level);
  const slots = live?.agents;
  const cells = [
    [unit(level) + '數', number(main.count), prior && number(prior.count)],
    [
      level === 'service' ? '服務成功率' : '成功率',
      rate(main.results.success),
      prior && rate(prior.results.success),
      sample(main.results.success),
    ],
    [
      level === 'agent' ? '平均嘗試耗時' : '平均總響應',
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
            {before && <small>前期 {before}</small>}
          </div>
        ))}
        {live && (
          <>
            <OpenAttempts live={live} />
            <div>
              占用 / 總槽位
              <strong>
                {!incompleteCapacity && slots?.length && slots.every(hasCapacity)
                  ? slots.reduce((n, s) => n + s.occupied, 0) + ' / ' + slots.reduce((n, s) => n + s.slots, 0)
                  : '資料不足'}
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
            前期 {period(previous.window, zone)}
          </>
        )}
        <br />
        {basis(level)} 成功率為成功數 / 有效樣本，耗時列出有效筆數 / 總筆數。
      </p>
    </>
  );
}

function Durations({ summary: s }: { summary: Summary }) {
  type Row = Distribution & { name: string };
  const rows = [
    { name: '總響應', ...s.response },
    { name: '排隊', ...s.queue },
    { name: '執行嘗試', ...s.attemptDuration },
  ];
  return (
    <DataTable
      caption="耗時分布"
      rows={rows}
      rowKey={(r) => r.name}
      rowName={(r) => r.name}
      columns={[
        { key: 'name', label: '項目', render: (r) => r.name },
        ...(['averageMs', 'p50Ms', 'p95Ms', 'p99Ms', 'totalMs'] as const).map((key, i) => ({
          key,
          label: ['平均', 'P50', 'P95', 'P99', '累計'][i],
          numeric: true,
          render: (r: Row) => (r.coverage.numerator ? duration(r[key]) : missing),
        })),
        {
          key: 'coverage',
          label: '涵蓋率',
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
      <h3>計數與結果</h3>
      <p>
        外部呼叫 {number(s.externalCalls)} · 內部委派 {number(s.delegations)} · 執行嘗試 {number(s.attempts)} · 每小時完成{' '}
        {number(s.completedPerHour)} 筆
      </p>
      <div className="mon-grid">
        {rates.map((r, i) => (
          <div key={i}>
            {['失敗率', '重試率', '改派率', '首次成功率', '結果涵蓋率'][i]}
            <strong>{rate(r)}</strong>
            <small>{sample(r)}</small>
          </div>
        ))}
      </div>
      <p>
        {Object.entries(results.outcomes ?? {})
          .map(([key, n]) => (outcomes[key] ?? key) + ' ' + n)
          .join(' · ')}{' '}
        · 連續失敗 {s.consecutiveFailures} 次
      </p>
      <h3>耗時分布</h3>
      <Durations summary={s} />
      <h3>執行容量</h3>
      {c.missingReason || c.busyRate == null ? (
        <p>{missingReason(c.missingReason || 'incomplete_capacity')}</p>
      ) : (
        <p>
          時間加權忙碌率 {percent(c.busyRate)}（占用 {number(c.occupiedSlotSeconds)} / {number(c.slotSeconds)} 槽秒）·
          尖峰並行 {c.peakConcurrency} · 平均閒置 {seconds(c.averageIdleSeconds)} · 飽和{' '}
          {seconds(c.saturatedSeconds)} / {c.saturationPeriods} 次 · 最長高負載{' '}
          {seconds(c.longestHighLoadSeconds)}
        </p>
      )}
      {!dates.length && <small>完整資料起始日未知</small>}
      {dates.map(([metric, date]) => (
        <small key={metric}>
          {metric} 完整資料起始日 {clock(zone)(date)}
        </small>
      ))}
    </>
  );
}
