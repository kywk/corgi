import { DataTable } from '../components/DataTable';
import { Badge } from '../components/feedback';
import { clock, known, number, percent, rate, sample, period } from './format';
import { taskKey, type Open } from './Tasks';
import type { Live, Snapshot } from './types';

function status(s: Snapshot) {
  return !s.connected ? '離線' : !s.dispatchable ? '暫停派工' : s.utilization === 1 ? '滿載' : s.occupied ? '忙碌' : '閒置';
}
export function Load({ live, zone, open, compact = false }: { live: Live; zone: string; open: Open; compact?: boolean }) {
  const risk = new Set(live.timeoutRisk.map(taskKey));
  const time = clock(zone);
  const running = new Set(live.running.map(taskKey));
  const paths = new Map<string, string[]>();
  for (const attempt of [...(live.dispatched ?? []), ...live.running]) {
    const key = taskKey(attempt);
    paths.set(key, [...(paths.get(key) ?? []), attempt.agent.agentId]);
  }
  return (
    <>
      <div className="mon-grid">
        <div>
          排隊中<strong>{live.queued} 筆</strong>
        </div>
        <div>
          最久等待<strong>{number(live.longestWaitSeconds, ' 秒')}</strong>
        </div>
        <div>
          逾時風險<strong>{risk.size} 筆</strong>
        </div>
        <div>
          執行中<strong>{live.running.length} 筆</strong>
        </div>
      </div>
      <h3>連線與派工</h3>
      {live.agents.length ? (
        <DataTable
          caption="即時槽位"
          rows={live.agents}
          rowKey={(s) => JSON.stringify(s.agent)}
          rowName={(s) => s.agent.agentId}
          columns={[
            {
              key: 'agent',
              label: '上游 Agent',
              sort: (s) => s.agent.agentId,
              render: (s) => (
                <>
                  {s.agent.agentId}
                  <small>{s.agent.sourceProjectId}</small>
                </>
              ),
            },
            {
              key: 'status',
              label: '連線',
              sort: status,
              render: (s) => (
                <Badge tone={!s.connected ? 'bad' : s.dispatchable ? 'good' : 'warn'}>
                  {s.connected ? '在線 · ' : ''}
                  {status(s)}
                </Badge>
              ),
            },
            { key: 'dispatch', label: '接受派工', render: (s) => (s.dispatchable ? '是' : '否') },
            { key: 'slots', label: '占用 / 槽位', render: (s) => s.occupied + ' / ' + s.slots },
            {
              key: 'usage',
              label: '使用率',
              sort: (s) => s.utilization ?? -1,
              render: (s) => (s.utilization == null ? '資料不足' : percent(s.utilization)),
            },
          ]}
        />
      ) : (
        <p>沒有槽位資料。</p>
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
                      <small>{t.projectId}</small>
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
                        ? '執行中'
                        : t.outcome === 'awaiting_input'
                          ? '等待補件'
                          : '已派工',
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
              { key: 'count', label: '完成量', render: (s) => s.completed + ' 筆' },
              { key: 'throughput', label: '每分鐘完成', render: (s) => number(s.completedPerHour / 60) },
              {
                key: 'rate',
                label: '服務成功率',
                render: (s) => rate(s.service.success) + ' · ' + sample(s.service.success),
              },
              { key: 'avg', label: '平均總響應', render: (s) => number(s.response.averageMs, ' ms') },
            ]}
          />
        </>
      )}
    </>
  );
}
