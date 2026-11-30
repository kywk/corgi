import type { ReactNode } from 'react';
import { DataTable } from '@agent-gateway/ui';
import { Panel } from '../components';
import type { OverviewDay } from './overview-model';

type TrendDay = Omit<OverviewDay, 'task_count'> & { task_count: number | null };

const shortDate = new Intl.DateTimeFormat('zh-TW', { month: 'numeric', day: 'numeric', timeZone: 'UTC' });
const number = new Intl.NumberFormat('zh-TW');

function dayLabel(day: string) {
  return shortDate.format(new Date(day));
}

function Bar({ tasks, ceiling }: { tasks: number | null; ceiling: number }) {
  return <span className="overview-bar"
    data-value={tasks === null ? 'unknown' : tasks === 0 ? 'zero' : 'count'}
    style={{ blockSize: tasks ? `${tasks / ceiling * 100}%` : undefined }} />;
}

export function OverviewTrend({ days, open, onToggle, count }: {
  days: TrendDay[];
  open: boolean;
  onToggle: (open: boolean) => void;
  count: (day: TrendDay) => ReactNode;
}) {
  const peak = days.reduce<TrendDay | undefined>((highest, day) =>
    day.task_count !== null && (!highest || day.task_count > (highest.task_count ?? 0)) ? day : highest, undefined);
  const largest = peak?.task_count ?? 0;
  const step = Math.max(1, Math.ceil(largest / 4));
  const ceiling = step * 4;
  const scale = [0, step, step * 2, step * 3, ceiling];
  const hasUnknown = days.some(day => day.task_count === null);
  const labelEvery = Math.max(1, Math.ceil(days.length / 6));
  const columns = { gridTemplateColumns: `repeat(${days.length}, minmax(0, 1fr))` };

  return <Panel title="任務使用趨勢">
    <figure className="overview-trend">
      <figcaption>
        {peak?.task_count ? `本期有資料的日期中，${dayLabel(peak.day)} 的任務最多，共 ${number.format(peak.task_count)} 件。`
          : peak ? '本期有資料的日期中，任務量皆為 0。' : '本期每日任務量未知。'}
        <span>依 UTC 建立日分組。</span>
      </figcaption>
      {hasUnknown ? <p className="overview-legend"><span className="overview-key" aria-hidden="true" />虛線表示未知</p> : null}
      {days.length > 0 ? <div className="overview-chart" aria-hidden="true">
        <span className="overview-axis-unit">件</span>
        <div className="overview-scale">
          {scale.map(value => <span key={value}>{number.format(value)}</span>)}
        </div>
        <div className="overview-plot">
          {scale.map(value => <span key={value} className="overview-gridline"
            style={{ insetBlockEnd: `${value / ceiling * 100}%` }} />)}
          <div className="overview-bars" style={columns}>
            {days.map(day => <div className="overview-bar-slot" key={day.day}>
              <Bar tasks={day.task_count} ceiling={ceiling} />
            </div>)}
          </div>
        </div>
        <div className="overview-chart-dates" style={columns} data-dense={days.length > 7 || undefined}>
          {days.map((day, index) => {
            const edge = index === 0 ? 'first' : index === days.length - 1 ? 'last' : undefined;
            return <span key={day.day} data-edge={edge}>
              {edge || index % labelEvery === 0 && index < days.length - labelEvery ? dayLabel(day.day) : null}
            </span>;
          })}
        </div>
      </div> : null}
    </figure>
    {days.length > 0 ? <details className="overview-daily" open={open}
      onToggle={event => onToggle(event.currentTarget.open)}>
      <summary>檢視每日任務量資料</summary>
      <DataTable caption="本期每日任務量（UTC）" className="overview-table">
        <thead><tr>
          <th scope="col">UTC 日期</th><th scope="col" className="overview-number">任務（件）</th>
        </tr></thead>
        <tbody>{days.map(day => <tr key={day.day}>
          <th scope="row"><time dateTime={day.day}>{day.day}</time></th>
          <td className="overview-number">{count(day)}</td>
        </tr>)}</tbody>
      </DataTable>
    </details> : null}
  </Panel>;
}
