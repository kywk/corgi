import { useState } from 'react';
import { Badge } from '../components/feedback';
import { useReport } from './adapter';
import { Status } from './Common';
import { duration, number, percent, period } from './format';
import { taskKey, type Open } from './Tasks';
import type { Query, TaskKey } from './types';
import { scope } from '../i18n';

const t = scope('monitoring');

const titles = t.group('insight.');
const metrics = t.group('metric.');
function reading(metric: string, value: number) {
  if (metric === 'busyRateSpread' || metric.endsWith('Success')) return percent(value);
  if (metric.endsWith('Ms')) return duration(value);
  return metric.endsWith('Seconds') ? duration(value * 1000) : t('times', { value: number(value), count: value });
}
const preview = 5;
/** 成功率異常可能附上數百筆任務，先列前幾筆供抽查。 */
export function TaskLinks({ tasks, open }: { tasks: TaskKey[]; open: Open }) {
  const [all, showAll] = useState(false);
  if (!tasks.length) return null;
  return (
    <div className="mon-tasks">
      {t('relatedTasks', { value: number(tasks.length) })}
      {(all ? tasks : tasks.slice(0, preview)).map((task) => (
        <button type="button" className="link" key={taskKey(task)} aria-label={t('viewTask', { id: task.taskId })} onClick={() => open(task)}>
          {task.taskId}
        </button>
      ))}
      {tasks.length > preview && (
        <button type="button" aria-expanded={all} onClick={() => showAll(!all)}>
          {all ? t('collapse') : t('showAll')}
        </button>
      )}
    </div>
  );
}
export function Insights({ query, open }: { query: Query; open: Open }) {
  const report = useReport('insights', query);
  const zone = report.data?.meta.timezone || 'Asia/Taipei';
  return (
    <>
      <h3>{t('insights')}</h3>
      <Status result={report} secondary />
      {report.data && !report.data.items.length && <p>{t('insights.empty')}</p>}
      {report.data?.items.map((item, i) => (
        <article className="task" key={i}>
          <h3>
            <Badge tone={item.severity === 'critical' ? 'bad' : item.severity === 'warning' ? 'warn' : 'info'}>
              {item.severity === 'critical' ? t('severity.critical') : item.severity === 'warning' ? t('severity.warning') : t('severity.info')}
            </Badge>
            {titles[item.code] ?? item.code}
          </h3>
          <p>
            {period(item.window, zone)} · {t('samples', { count: item.samples })} · {metrics[item.metric] ?? item.metric} ·{' '}
            {item.code === 'insufficient_samples'
              ? t('tooFewSamples', { count: item.threshold })
              : t('againstThreshold', { value: reading(item.metric, item.value), threshold: reading(item.metric, item.threshold) })}
            {item.baseline && <> · {t('baseline', { period: period(item.baseline, zone) })}</>}
          </p>
          <TaskLinks tasks={item.tasks} open={open} />
        </article>
      ))}
    </>
  );
}
