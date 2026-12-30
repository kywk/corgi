import { useState } from 'react';
import { Badge } from '../components/feedback';
import { useReport } from './adapter';
import { Status } from './Common';
import { duration, number, percent, period } from './format';
import { taskKey, type Open } from './Tasks';
import type { Query, TaskKey } from './types';

const titles: Query = {
  low_success: '成功率偏低，請檢查失敗原因',
  consecutive_failures: '連續失敗',
  high_p95: 'P95 高於近期基準，請追查耗時較長的任務',
  high_load: '持續高負載',
  long_queue: '等待過久',
  insufficient_samples: '樣本不足',
  repeated_saturation: '重複飽和',
  group_imbalance: '群組負載不均',
};
const metrics: Query = {
  serviceSuccess: '服務成功率',
  agentSuccess: '執行成功率',
  responseMs: '總響應 P95',
  attemptMs: '嘗試耗時 P95',
  consecutiveFailures: '連續失敗次數',
  waitSeconds: '排隊時間',
  highLoadSeconds: '高負載時間',
  saturationPeriods: '飽和次數',
  busyRateSpread: '忙碌率差距',
};
function reading(metric: string, value: number) {
  if (metric === 'busyRateSpread' || metric.endsWith('Success')) return percent(value);
  if (metric.endsWith('Ms')) return duration(value);
  return metric.endsWith('Seconds') ? duration(value * 1000) : number(value, ' 次');
}
const preview = 5;
/** 成功率異常可能附上數百筆任務，先列前幾筆供抽查。 */
export function TaskLinks({ tasks, open }: { tasks: TaskKey[]; open: Open }) {
  const [all, showAll] = useState(false);
  if (!tasks.length) return null;
  return (
    <div className="mon-tasks">
      相關任務 {number(tasks.length, ' 筆')}
      {(all ? tasks : tasks.slice(0, preview)).map((t) => (
        <button type="button" className="link" key={taskKey(t)} aria-label={'查看任務 ' + t.taskId} onClick={() => open(t)}>
          {t.taskId}
        </button>
      ))}
      {tasks.length > preview && (
        <button type="button" aria-expanded={all} onClick={() => showAll(!all)}>
          {all ? '收合' : '顯示全部'}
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
      <h3>異常提示與調度建議</h3>
      <Status result={report} secondary />
      {report.data && !report.data.items.length && <p>目前沒有異常提示。</p>}
      {report.data?.items.map((item, i) => (
        <article className="task" key={i}>
          <h3>
            <Badge tone={item.severity === 'critical' ? 'bad' : item.severity === 'warning' ? 'warn' : 'info'}>
              {item.severity === 'critical' ? '嚴重' : item.severity === 'warning' ? '警告' : '提示'}
            </Badge>
            {titles[item.code] ?? item.code}
          </h3>
          <p>
            {period(item.window, zone)} · {item.samples} 筆樣本 · {metrics[item.metric] ?? item.metric} ·{' '}
            {item.code === 'insufficient_samples'
              ? '未達 ' + item.threshold + ' 筆，暫不判斷比率異常'
              : reading(item.metric, item.value) + ' · 門檻 ' + reading(item.metric, item.threshold)}
            {item.baseline && <> · 基準 {period(item.baseline, zone)}</>}
          </p>
          <TaskLinks tasks={item.tasks} open={open} />
        </article>
      ))}
    </>
  );
}
