import { useContext, useState } from 'react';
import { DataTable } from '../components/DataTable';
import { useReport } from './adapter';
import { Chart } from './Chart';
import { NamesContext, Status } from './Common';
import { t } from '../i18n/monitoring';
import { clock, duration, metrics, number, percent, rate, sample, countTitle, unit } from './format';
import { inline, perLocale } from '../i18n/locale';
import type { Level, Query, Row, Summary, HeatCell } from './types';

function Heatmap({ daily, weekly, zone }: { daily?: HeatCell[]; weekly?: HeatCell[]; zone: string }) {
  const [week, set] = useState(false);
  const [busy, showBusy] = useState(true);
  const cells = week ? weekly : daily;
  const peak = cells?.reduce((max, c) => Math.max(max, c.completed), 0) ?? 0;
  const hours = Array.from({ length: 24 }, (_, i) => i);
  const rows = week ? [1, 2, 3, 4, 5, 6, 0] : [undefined];
  return (
    <section>
      <div className="mon-line">
        <h3>{t('heatmap')}</h3>
        <select aria-label={t('heatmap.period')} value={week ? 'week' : 'day'} onChange={(e) => set(e.target.value === 'week')}>
          <option value="day">{t('daily')}</option>
          <option value="week">{t('weekly')}</option>
        </select>
        <select
          aria-label={t('heatmap.metric')}
          value={busy ? 'busy' : 'completed'}
          onChange={(e) => showBusy(e.target.value === 'busy')}
        >
          <option value="busy">{t('busyRate')}</option>
          <option value="completed">{t('completed')}</option>
        </select>
        {t('heatmap.note', { zone })}
      </div>
      {cells?.length ? (
        <div className="mon-heat" tabIndex={0} role="region" aria-label={t('heatmap.region')}>
          <table>
            <thead>
              <tr>
                <th>{t('heatmap.hour')}</th>
                {hours.map((h) => (
                  <th key={h}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((day) => (
                <tr key={day ?? 'day'}>
                  <th scope="row">{day == null ? t('daily') : weekday().format(Date.UTC(2023, 0, 1 + day))}</th>
                  {hours.map((h) => {
                    const cell = cells.find((c) => c.weekday === day && c.hour === h);
                    const value = busy ? cell?.busyRate : cell?.completed;
                    const intensity = (value ?? 0) / (busy ? 1 : peak || 1);
                    return (
                      <td
                        key={h}
                        style={{ background: 'color-mix(in srgb, var(--action) ' + intensity * 32 + '%, var(--surface))' }}
                      >
                        {value == null ? <span aria-label={t('notEnough')}>–</span> : busy ? percent(value) : number(value)}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p>{t('heatmap.empty')}</p>
      )}
    </section>
  );
}
/** 2023-01-01 是星期日，用來取得各星期的名稱。 */
const weekday = perLocale((locale) => new Intl.DateTimeFormat(locale, { weekday: 'short', timeZone: 'UTC' }));
/** 組別太多時逐一畫圖難以比較，也會拉長頁面。 */
const groupLimit = 6;
type Props = { query: Query; level: Level; selected?: string[]; heat?: boolean };
export function Trends({ query, level, selected = [], heat }: Props) {
  const names = useContext(NamesContext);
  // 小時彙總的回應只帶專案識別碼。
  const label = (r: Row) => (r.name && r.name === r.projectId ? names.project(r.projectId) : r.name);
  const report = useReport('series', query);
  const zone = report.data?.meta.timezone || 'Asia/Taipei';
  const time = clock(zone);
  const rows = (report.data?.rows ?? [])
    .filter((r) => !selected.length || selected.includes(r.key))
    .sort((a, b) => Date.parse(a.current.window.start) - Date.parse(b.current.window.start));
  const groups = new Map<string, Row[]>();
  for (const row of rows) {
    if (!groups.has(row.key)) groups.set(row.key, []);
    groups.get(row.key)!.push(row);
  }
  // 同一時間桶在每一組都使用相同橫座標，缺漏的桶保留斷點。
  const buckets = [...new Set(rows.map((row) => row.current.window.start))];
  // 小圖只需月日與時分，年份已列在上方期間。
  const times = buckets.map((start) => time(start).slice(5, 16));
  const aligned = [...groups].map(([key, group]) => {
    const byTime = new Map(group.map((r) => [r.current.window.start, r]));
    return { key, name: label(group[0]), series: buckets.map((start) => byTime.get(start)) };
  });
  const compare = query.compare === 'yes';
  const total = (series: (Row | undefined)[]) => series.reduce((n, r) => n + (r ? metrics(r.current, level).count : 0), 0);
  const shown = aligned.length > groupLimit && !selected.length
    ? aligned.toSorted((a, b) => total(b.series) - total(a.series)).slice(0, groupLimit)
    : aligned;
  const single = shown.length === 1;
  const charts: [string, (s: Summary) => number | null, (value?: number | null) => string, number?][] = [
    [countTitle(level), (s) => metrics(s, level).count, number],
    [t('successRate'), (s) => metrics(s, level).results.success.value, percent, 1],
    [t('p95Duration'), (s) => metrics(s, level).duration.p95Ms, duration],
    [t('busyRate'), (s) => s.capacity.busyRate, percent, 1],
  ];
  const points = rows.flatMap((r) =>
    (compare ? [r.current, r.previous] : [r.current]).map((s, i) => ({
      label: i ? t('previousPeriod') : t('thisPeriod'),
      key: r.key,
      name: label(r),
      s,
      ...metrics(s, level),
    })),
  );
  return (
    <>
      <h3>{t('trendOf', { unit: unit(level) })}</h3>
      <Status result={report} secondary />
      {report.data && !rows.length && <p>{t('noDataInPeriod')}</p>}
      {!!rows.length && (
        <>
          <p>
            {time(rows[0].current.window.start)} → {time(rows.at(-1)!.current.window.end)} · {zone}
            {compare && ' · ' + t('trend.lines')}
            {shown.length < aligned.length && ' · ' + t('trend.limited', { total: aligned.length, unit: inline(unit(level)), limit: groupLimit })}
          </p>
          <div className={single ? 'mon-charts' : undefined}>
          {charts.map(([title, get, format, fixed]) => {
            const max = fixed ?? points.reduce((n, p) => Math.max(n, get(p.s) ?? 0), 0);
            return (
              <div className="mon-chart" key={title}>
                <strong>
                  {title}
                  <small> 0 – {format(max)}</small>
                </strong>
                {shown.map(({ key, name, series }) => (
                  <Chart
                    key={key}
                    name={name || t('unknown')}
                    values={series.map((r) => (r ? get(r.current) : null))}
                    prior={compare ? series.map((r) => (r ? get(r.previous) : null)) : undefined}
                    times={times}
                    {...{ max, format }}
                  />
                ))}
              </div>
            );
          })}
          </div>
          <details>
            <summary>{t('trendTable')}</summary>
            <DataTable
              caption={t('timeSeries')}
              rows={points}
              rowKey={(p) => JSON.stringify([p.key, p.label, p.s.window.start])}
              rowName={(p) => p.name}
              columns={[
                {
                  key: 'time',
                  label: t('bucketStart'),
                  render: (p) => (
                    <>
                      {p.label} {time(p.s.window.start)}
                      <small>{p.name}</small>
                    </>
                  ),
                },
                { key: 'count', label: countTitle(level), numeric: true, render: (p) => number(p.count) },
                {
                  key: 'success',
                  label: t('successRate'),
                  numeric: true,
                  render: (p) => (
                    <>
                      {rate(p.results.success)} · {sample(p.results.success)}
                    </>
                  ),
                },
                { key: 'avg', label: t('averageDuration'), numeric: true, render: (p) => duration(p.duration.averageMs) },
                { key: 'p95', label: t('p95Duration'), numeric: true, render: (p) => duration(p.duration.p95Ms) },
                { key: 'busy', label: t('busyRate'), numeric: true, render: (p) => percent(p.s.capacity.busyRate) },
                {
                  key: 'peak',
                  label: t('peak'),
                  numeric: true,
                  render: (p) => (p.s.capacity.missingReason ? t('notEnough') : p.s.capacity.peakConcurrency),
                },
              ]}
            />
          </details>
        </>
      )}
      {heat && report.data && <Heatmap zone={zone} daily={report.data.daily} weekly={report.data.weekly} />}
    </>
  );
}
