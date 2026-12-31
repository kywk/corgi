import { useContext } from 'react';
import { DataTable } from '../components/DataTable';
import { Badge } from '../components/feedback';
import { NamesContext } from './Common';
import { clock, duration, known, number, percent, rate, sample, period } from './format';
import { taskKey, type Open } from './Tasks';
import type { Live, Snapshot } from './types';

export function OpenAttempts({ live }: { live: Live }) {
  const confirmed = live.running.length;
  const unknown = live.dispatched?.length;
  return (
    <div>
      已派工未結束<strong>{unknown == null ? '未知' : confirmed + unknown + ' 筆'}</strong>
      <small>
        已確認開始 {confirmed} 筆 · {unknown == null ? '未確認筆數未知' : '開始時間未知 ' + unknown + ' 筆'}
      </small>
    </div>
  );
}

export function hasCapacity(s: Snapshot) {
  if (!(s.slots > 0 && s.occupied >= 0 && s.occupied <= s.slots)) return false;
  return s.connected === false || (s.connected && s.utilization != null);
}

function status(s: Snapshot) {
  if (!hasCapacity(s)) return '未知';
  if (!s.connected) return '離線';
  if (s.utilization === 1) return '滿載';
  if (!s.dispatchable) return '暫停派工';
  return s.occupied ? '忙碌' : '閒置';
}
export function Load({ live, zone, open, compact = false }: { live: Live; zone: string; open: Open; compact?: boolean }) {
  const names = useContext(NamesContext);
  const risk = new Set(live.timeoutRisk.map(taskKey));
  const unknownDeadlines = live.activeTasks.filter((t) => !known(t.deadline)).length;
  const time = clock(zone);
  const running = new Set(live.running.map(taskKey));
  const paths = new Map<string, string[]>();
  for (const attempt of [...(live.dispatched ?? []), ...live.running]) {
    const key = taskKey(attempt);
    paths.set(key, [...(paths.get(key) ?? []), names.agent(attempt.agent)]);
  }
  return (
    <>
      <div className="mon-grid">
        <div>
          排隊中<strong>{live.queued} 筆</strong>
        </div>
        <div>
          最久等待<strong>{duration(live.longestWaitSeconds * 1000)}</strong>
        </div>
        <div>
          逾時風險
          <strong>{unknownDeadlines && unknownDeadlines === live.activeTasks.length ? '未知' : risk.size + ' 筆'}</strong>
          <small>已逾時或 1 分鐘內到期 · 期限未知 {unknownDeadlines} 筆</small>
        </div>
        <OpenAttempts live={live} />
      </div>
      <h3>連線與派工</h3>
      {live.agents.length ? (
        <DataTable
          caption="即時槽位"
          pageSize={25}
          rows={live.agents}
          rowKey={(s) => JSON.stringify(s.agent)}
          rowName={(s) => names.agent(s.agent)}
          columns={[
            {
              key: 'agent',
              label: '上游 Agent',
              sort: (s) => names.agent(s.agent),
              render: (s) => (
                <>
                  {names.agent(s.agent)}
                  <small>{names.project(s.agent.sourceProjectId)}</small>
                </>
              ),
            },
            {
              key: 'status',
              label: '連線',
              sort: status,
              render: (s) => (
                <Badge tone={!hasCapacity(s) ? 'warn' : !s.connected ? 'bad' : s.dispatchable ? 'good' : 'warn'}>
                  {hasCapacity(s) && s.connected ? '在線 · ' : ''}
                  {status(s)}
                </Badge>
              ),
            },
            { key: 'dispatch', label: '接受派工', render: (s) => (!hasCapacity(s) ? '未知' : s.dispatchable ? '是' : '否') },
            { key: 'slots', label: '占用 / 槽位', numeric: true, render: (s) => (hasCapacity(s) ? s.occupied + ' / ' + s.slots : '未知') },
            {
              key: 'usage',
              label: '使用率',
              numeric: true,
              sort: (s) => s.utilization ?? -1,
              render: (s) => (!hasCapacity(s) || s.utilization == null ? '資料不足' : percent(s.utilization)),
            },
          ]}
        />
      ) : (
        <p>容量未知，沒有可用的槽位資料。</p>
      )}
      {!compact && (
        <>
          <h3>目前任務</h3>
          {live.activeTasks.length ? (
            <DataTable
              caption="目前任務"
              rows={live.activeTasks}
              rowKey={taskKey}
              rowName={(t) => t.taskId}
              onOpen={open}
              columns={[
                {
                  key: 'id',
                  label: '任務 / 專案',
                  render: (t) => (
                    <>
                      {t.taskId}
                      <small>{names.project(t.projectId)}</small>
                    </>
                  ),
                },
                {
                  key: 'path',
                  label: '執行路徑',
                  render: (t) => [t.groupId, t.target, ...(paths.get(taskKey(t)) ?? [])].filter(Boolean).join(' → '),
                },
                {
                  key: 'status',
                  label: '進度',
                  render: (t) =>
                    known(t.queuedAt)
                      ? '排隊中'
                      : running.has(taskKey(t))
                        ? '執行中（已確認開始）'
                        : t.outcome === 'awaiting_input'
                          ? '等待補件'
                          : paths.has(taskKey(t))
                            ? '已派工（開始時間未知）'
                            : '未知',
                },
                {
                  key: 'start',
                  label: '排隊起點 / 受理',
                  sort: (t) => known(t.queuedAt) || t.acceptedAt,
                  render: (t) => time(known(t.queuedAt) || t.acceptedAt),
                },
                {
                  key: 'deadline',
                  label: '期限',
                  render: (t) => (
                    <>
                      {risk.has(taskKey(t)) && <Badge tone="warn">逾時風險</Badge>} {time(t.deadline)}
                    </>
                  ),
                },
              ]}
            />
          ) : (
            <p>目前沒有進行中的任務。</p>
          )}
          <h3>近期吞吐量</h3>
          <DataTable
            caption="短期比較"
            rows={live.recent}
            rowName={(s) => s.window.start}
            rowKey={(s) => s.window.start}
            columns={[
              {
                key: 'window',
                label: '期間',
                render: (s) => {
                  const minutes = (Date.parse(s.window.end) - Date.parse(s.window.start)) / 60000;
                  return (
                    <>
                      近 {number(minutes)} 分鐘<small>{period(s.window, zone)}</small>
                    </>
                  );
                },
              },
              { key: 'count', label: '完成量', numeric: true, render: (s) => s.completed + ' 筆' },
              { key: 'throughput', label: '每分鐘完成', numeric: true, render: (s) => number(s.completedPerHour / 60) },
              {
                key: 'rate',
                label: '服務成功率',
                numeric: true,
                render: (s) => rate(s.service.success) + ' · ' + sample(s.service.success),
              },
              { key: 'avg', label: '平均總響應', numeric: true, render: (s) => duration(s.response.averageMs) },
            ]}
          />
        </>
      )}
    </>
  );
}
