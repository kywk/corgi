import { useState } from 'react';
import { DataTable } from '../components/DataTable';
import { useReport } from './adapter';
import { Status } from './Common';
import { clock, metrics, number, percent, rate, sample, unit } from './format';
import type { Level, Query, Row, Summary, HeatCell } from './types';

function Line({ values, max, prior }: { values: (number | null)[]; max: number; prior: boolean }) {
  const x = (i: number) => (values.length === 1 ? 150 : 2 + (i * 296) / (values.length - 1));
  const y = (v: number) => 62 - (v * 60) / (max || 1);
  const path = values.map((v, i) => (v == null ? '' : (values[i - 1] == null ? 'M' : 'L') + x(i) + ',' + y(v))).join(' ');
  return (
    <g stroke={prior ? 'var(--ink-soft)' : 'var(--action)'} strokeWidth="2" fill="none">
      <path d={path} strokeDasharray={prior ? '5 4' : undefined} vectorEffect="non-scaling-stroke" />
      {values.map((v, i) =>
        v != null && values[i - 1] == null && values[i + 1] == null ? <circle key={i} cx={x(i)} cy={y(v)} r={1} /> : null,
      )}
    </g>
  );
}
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
        <h3>容量熱力圖</h3>
        <select aria-label="熱力圖週期" value={week ? 'week' : 'day'} onChange={(e) => set(e.target.value === 'week')}>
          <option value="day">每日</option>
          <option value="week">每週</option>
        </select>
        <select
          aria-label="熱力圖指標"
          value={busy ? 'busy' : 'completed'}
          onChange={(e) => showBusy(e.target.value === 'busy')}
        >
          <option value="busy">忙碌率</option>
          <option value="completed">完成量</option>
        </select>
        {zone}
      </div>
      {cells?.length ? (
        <div className="mon-heat" tabIndex={0} role="region" aria-label="每小時熱力圖">
          <table>
            <thead>
              <tr>
                <th>時段</th>
                {hours.map((h) => (
                  <th key={h}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((day) => (
                <tr key={day ?? 'day'}>
                  <th scope="row">{day == null ? '每日' : '週' + '日一二三四五六'[day]}</th>
                  {hours.map((h) => {
                    const cell = cells.find((c) => c.weekday === day && c.hour === h);
                    const value = busy ? cell?.busyRate : cell?.completed;
                    const intensity = (value ?? 0) / (busy ? 1 : peak || 1);
                    return (
                      <td
                        key={h}
                        style={{ background: 'color-mix(in srgb, var(--action) ' + intensity * 32 + '%, var(--surface))' }}
                      >
                        {value == null ? '資料不足' : busy ? percent(value) : number(value)}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p>沒有足夠的時段資料。</p>
      )}
    </section>
  );
}
type Props = { query: Query; level: Level; selected?: string[]; heat?: boolean };
export function Trends({ query, level, selected = [], heat }: Props) {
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
  const aligned = [...groups].map(([key, group]) => {
    const byTime = new Map(group.map((r) => [r.current.window.start, r]));
    return { key, name: group[0].name, series: buckets.map((start) => byTime.get(start)) };
  });
  const compare = query.compare === 'yes';
  const charts: [string, (s: Summary) => number | null, boolean][] = [
    [unit(level) + '數', (s) => metrics(s, level).count, false],
    ['成功率', (s) => metrics(s, level).results.success.value, true],
    ['P95（ms）', (s) => metrics(s, level).duration.p95Ms, false],
    ['忙碌率', (s) => s.capacity.busyRate, true],
  ];
  const points = rows.flatMap((r) =>
    (compare ? [r.current, r.previous] : [r.current]).map((s, i) => ({
      label: i ? '前期' : '本期',
      key: r.key,
      name: r.name,
      s,
      ...metrics(s, level),
    })),
  );
  return (
    <>
      <h3>{unit(level)}與成功率趨勢</h3>
      <Status result={report} />
      {report.data && !rows.length && <p>期間內無資料。</p>}
      {!!rows.length && (
        <>
          <p>
            {time(rows[0].current.window.start)} → {time(rows.at(-1)!.current.window.end)} · {zone}
            {compare && ' · 實線為本期，虛線為前期'}
          </p>
          {charts.map(([title, get, pct]) => {
            const max = pct ? 1 : points.reduce((n, p) => Math.max(n, get(p.s) ?? 0), 0);
            return (
              <div className="mon-chart" key={title}>
                <strong>
                  {title}
                  <small> 0 – {pct ? '100%' : number(max)}</small>
                </strong>
                {aligned.map(({ key, name, series }) => {
                  const values = series.map((r) => (r ? get(r.current) : null));
                  return (
                    <div key={key}>
                      <span>
                        {name || '未知'} · 期末 {pct ? percent(values.at(-1)) : number(values.at(-1))}
                      </span>
                      <svg viewBox="0 0 300 64" preserveAspectRatio="none" aria-hidden="true">
                        {compare && <Line values={series.map((r) => (r ? get(r.previous) : null))} max={max} prior />}
                        <Line values={values} max={max} prior={false} />
                      </svg>
                    </div>
                  );
                })}
              </div>
            );
          })}
          <details>
            <summary>查看趨勢資料表</summary>
            <DataTable
              caption="時間序列"
              rows={points}
              rowKey={(p) => JSON.stringify([p.key, p.label, p.s.window.start])}
              rowName={(p) => p.name}
              columns={[
                {
                  key: 'time',
                  label: '時段起點',
                  render: (p) => (
                    <>
                      {p.label} {time(p.s.window.start)}
                      <small>{p.name}</small>
                    </>
                  ),
                },
                { key: 'count', label: unit(level) + '數', render: (p) => number(p.count) },
                {
                  key: 'success',
                  label: '成功率',
                  render: (p) => (
                    <>
                      {rate(p.results.success)} · {sample(p.results.success)}
                    </>
                  ),
                },
                { key: 'avg', label: '平均（ms）', render: (p) => number(p.duration.averageMs) },
                { key: 'p95', label: 'P95（ms）', render: (p) => number(p.duration.p95Ms) },
                { key: 'busy', label: '忙碌率', render: (p) => percent(p.s.capacity.busyRate) },
                {
                  key: 'peak',
                  label: '尖峰並行',
                  render: (p) => (p.s.capacity.missingReason ? '資料不足' : p.s.capacity.peakConcurrency),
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
