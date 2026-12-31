import { useContext } from 'react';
import { DataTable } from '../components/DataTable';
import { Badge } from '../components/feedback';
import { NamesContext } from './Common';
import { clock, duration, known, number, percent, rate, sample, period } from './format';
import { taskKey, type Open } from './Tasks';
import type { Live, Snapshot } from './types';
import { scope } from '../i18n';

const t = scope('monitoring');

export function OpenAttempts({ live }: { live: Live }) {
  const confirmed = live.running.length;
  const unknown = live.dispatched?.length;
  return (
    <div>
      {t('dispatchedOpen')}<strong>{unknown == null ? t('unknown') : t('attemptCount', { count: confirmed + unknown })}</strong>
      <small>
        {t('startConfirmed', { count: confirmed })} · {unknown == null ? t('unconfirmedUnknown') : t('startUnknown', { count: unknown })}
      </small>
    </div>
  );
}

export function hasCapacity(s: Snapshot) {
  if (!(s.slots > 0 && s.occupied >= 0 && s.occupied <= s.slots)) return false;
  return s.connected === false || (s.connected && s.utilization != null);
}

function status(s: Snapshot) {
  if (!hasCapacity(s)) return t('unknown');
  if (!s.connected) return t('offline');
  if (s.utilization === 1) return t('full');
  if (!s.dispatchable) return t('paused');
  return s.occupied ? t('busy') : t('idle');
}
export function Load({ live, zone, open, compact = false }: { live: Live; zone: string; open: Open; compact?: boolean }) {
  const names = useContext(NamesContext);
  const risk = new Set(live.timeoutRisk.map(taskKey));
  const unknownDeadlines = live.activeTasks.filter((task) => !known(task.deadline)).length;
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
          {t('queued')}<strong>{t('taskCount', { count: live.queued })}</strong>
        </div>
        <div>
          {t('longestWait')}<strong>{duration(live.longestWaitSeconds * 1000)}</strong>
        </div>
        <div>
          {t('timeoutRisk')}
          <strong>{unknownDeadlines && unknownDeadlines === live.activeTasks.length ? t('unknown') : t('taskCount', { count: risk.size })}</strong>
          <small>{t('riskHelp', { count: unknownDeadlines })}</small>
        </div>
        <OpenAttempts live={live} />
      </div>
      <h3>{t('connections')}</h3>
      {live.agents.length ? (
        <DataTable
          caption={t('liveSlots')}
          pageSize={25}
          rows={live.agents}
          rowKey={(s) => JSON.stringify(s.agent)}
          rowName={(s) => names.agent(s.agent)}
          columns={[
            {
              key: 'agent',
              label: t('upstreamAgent'),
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
              label: t('connectionState'),
              sort: status,
              render: (s) => (
                <Badge tone={!hasCapacity(s) ? 'warn' : !s.connected ? 'bad' : s.dispatchable ? 'good' : 'warn'}>
                  {hasCapacity(s) && s.connected ? t('connected') + ' · ' : ''}
                  {status(s)}
                </Badge>
              ),
            },
            { key: 'dispatch', label: t('acceptsTasks'), render: (s) => (!hasCapacity(s) ? t('unknown') : s.dispatchable ? t('yes') : t('no')) },
            { key: 'slots', label: t('slotsUsed'), numeric: true, render: (s) => (hasCapacity(s) ? s.occupied + ' / ' + s.slots : t('unknown')) },
            {
              key: 'usage',
              label: t('utilization'),
              numeric: true,
              sort: (s) => s.utilization ?? -1,
              render: (s) => (!hasCapacity(s) || s.utilization == null ? t('notEnough') : percent(s.utilization)),
            },
          ]}
        />
      ) : (
        <p>{t('noCapacity')}</p>
      )}
      {!compact && (
        <>
          <h3>{t('activeTasks')}</h3>
          {live.activeTasks.length ? (
            <DataTable
              caption={t('activeTasks')}
              rows={live.activeTasks}
              rowKey={taskKey}
              rowName={(task) => task.taskId}
              onOpen={open}
              columns={[
                {
                  key: 'id',
                  label: t('taskProject'),
                  render: (task) => (
                    <>
                      {task.taskId}
                      <small>{names.project(task.projectId)}</small>
                    </>
                  ),
                },
                {
                  key: 'path',
                  label: t('route'),
                  render: (task) => [task.groupId, task.target, ...(paths.get(taskKey(task)) ?? [])].filter(Boolean).join(' → '),
                },
                {
                  key: 'status',
                  label: t('progress'),
                  render: (task) =>
                    known(task.queuedAt)
                      ? t('queued')
                      : running.has(taskKey(task))
                        ? t('runningConfirmed')
                        : task.outcome === 'awaiting_input'
                          ? t('outcome.awaiting_input')
                          : paths.has(taskKey(task))
                            ? t('dispatchedUnknown')
                            : t('unknown'),
                },
                {
                  key: 'start',
                  label: t('queuedOrAccepted'),
                  sort: (task) => known(task.queuedAt) || task.acceptedAt,
                  render: (task) => time(known(task.queuedAt) || task.acceptedAt),
                },
                {
                  key: 'deadline',
                  label: t('deadline'),
                  render: (task) => (
                    <>
                      {risk.has(taskKey(task)) && <Badge tone="warn">{t('timeoutRisk')}</Badge>} {time(task.deadline)}
                    </>
                  ),
                },
              ]}
            />
          ) : (
            <p>{t('activeTasks.empty')}</p>
          )}
          <h3>{t('throughput')}</h3>
          <DataTable
            caption={t('shortTerm')}
            rows={live.recent}
            rowName={(s) => s.window.start}
            rowKey={(s) => s.window.start}
            columns={[
              {
                key: 'window',
                label: t('period'),
                render: (s) => {
                  const minutes = (Date.parse(s.window.end) - Date.parse(s.window.start)) / 60000;
                  return (
                    <>
                      {t('lastMinutes', { value: number(minutes), count: minutes })}
                      <small>{period(s.window, zone)}</small>
                    </>
                  );
                },
              },
              { key: 'count', label: t('completed'), numeric: true, render: (s) => t('taskCount', { count: s.completed }) },
              { key: 'throughput', label: t('completedPerMinute'), numeric: true, render: (s) => number(s.completedPerHour / 60) },
              {
                key: 'rate',
                label: t('serviceSuccessRate'),
                numeric: true,
                render: (s) => rate(s.service.success) + ' · ' + sample(s.service.success),
              },
              { key: 'avg', label: t('averageResponse'), numeric: true, render: (s) => duration(s.response.averageMs) },
            ]}
          />
        </>
      )}
    </>
  );
}
