import { useContext, useEffect, useState } from 'react';
import { DataTable } from '../components/DataTable';
import { Modal } from '../components/Modal';
import { useReport } from './adapter';
import { Applied, Export, NamesContext, Status } from './Common';
import { clock, duration as formatDuration, known, outcomes, reasonText } from './format';
import type { Attempt, Query, TaskKey, TaskRecord } from './types';
import { scope } from '../i18n';

const t = scope('monitoring');

export const taskKey = ({ taskId, projectId, workspaceId }: TaskKey) =>
  new URLSearchParams({ workspaceId, projectId, taskId }).toString();
export type Open = (key: TaskKey) => void;
const result = (v: string) => outcomes[v] ?? (v || t('unknown'));
const steps = t.group('step.');
const step = (a: Attempt) => (a.reassigned ? t('reassigned') : a.retry ? t('retried') : a.first ? t('firstDispatch') : t('step.dispatched'));
function elapsed(start: string, end: string) {
  const ms = Date.parse(known(end)) - Date.parse(known(start));
  return ms >= 0 ? ms : null;
}
function duration(start: string, end: string) {
  const ms = elapsed(start, end);
  return ms === null ? t('unknown') : formatDuration(ms);
}
export function occupancy(attempts: Pick<Attempt, 'dispatchedAt' | 'endedAt'>[]) {
  const valid = attempts.map((a) => elapsed(a.dispatchedAt, a.endedAt)).filter((ms) => ms !== null);
  return {
    count: valid.length,
    seconds: valid.length ? valid.reduce((sum, ms) => sum + ms, 0) / 1000 : null,
  };
}
export function TaskDrawer({ id, open, close }: { id: string; open: Open; close: () => void }) {
  const names = useContext(NamesContext);
  const values = Object.fromEntries(new URLSearchParams(id));
  const report = useReport('detail', values);
  const d = report.data;
  const time = clock(d?.meta.timezone || 'Asia/Taipei');
  const task = d?.task;
  const occupied = occupancy(d?.attempts ?? []);
  const link = (key: TaskKey) => (
    <button className="link" key={taskKey(key)} onClick={() => open(key)}>
      {key.taskId}
    </button>
  );
  return (
    <Modal variant="drawer" wide title={task?.taskId ?? t('taskDetails')} subtitle={task && names.project(task.projectId)} onDismiss={close}>
      <div className="modal-body mon">
        <Status result={report} />
        {d && task && (
          <>
            <h3>
              {task.target} · {result(task.outcome)}
            </h3>
            <p>
              {t('task.summary', {
                source: names.project(task.sourceProjectId),
                version: task.revision || t('unknown'),
                accepted: time(task.acceptedAt),
                completed: time(task.completedAt),
                response: duration(task.acceptedAt, task.completedAt),
                queue: formatDuration(task.queueMs),
              })}
            </p>
            <div className="mon-line">
              {d.parent && <>{t.rich('task.parent', { task: link(d.parent) })}</>} {t('task.children', { count: d.children.length })} {d.children.map(link)}
            </div>
            <h3>{t('dispatchOrder', { count: d.attempts.length })}</h3>
            <p>
              {t('task.occupancy', {
                used: occupied.seconds === null ? t('unknown') : t('slotSeconds', { value: occupied.seconds }),
                valid: occupied.count,
                total: d.attempts.length,
              })}
            </p>
            {d.attempts
              .toSorted((a, b) => Date.parse(a.dispatchedAt) - Date.parse(b.dispatchedAt))
              .map((a, i) => (
                <section className="task" key={a.attemptId}>
                  <strong>
                    {i + 1}. {step(a)} → {names.agent(a.agent)} · {result(a.outcome)}{a.reason && a.reason !== a.outcome && ' · ' + reasonText(a.reason)}
                  </strong>
                  <code>{a.attemptId}</code>
                  <p>
                    {t('attempt.times', { dispatched: time(a.dispatchedAt), ended: time(a.endedAt), span: duration(a.dispatchedAt, a.endedAt) })}
                    <br />
                    {t('attempt.run', { started: time(a.startedAt), span: duration(a.startedAt, a.endedAt) })}
                  </p>
                  <p>
                    Agent {a.versions?.agent || t('unknown')} · Skill {a.versions?.skill || t('unknown')} · Harness{' '}
                    {a.versions?.harness || t('unknown')}
                  </p>
                </section>
              ))}
            <h3>{t('timeline')}</h3>
            {d.timeline.length ? (
              <ol>
                {d.timeline.map((event, i) => (
                  <li key={i}>
                    {time(event.at)} · {steps[event.kind] ?? event.kind} {event.attemptId} {reasonText(event.reason)}
                  </li>
                ))}
              </ol>
            ) : (
              <p>{t('timeline.empty')}</p>
            )}
          </>
        )}
      </div>
    </Modal>
  );
}
export function TaskList({ query, open, onZone }: { query: Query; open: Open; onZone?: (zone: string) => void }) {
  const names = useContext(NamesContext);
  const [cursors, set] = useState<string[]>([]);
  const report = useReport('tasks', { ...query, cursor: cursors.at(-1) ?? '', limit: '50' });
  const d = report.data;
  const time = clock(d?.meta.timezone || 'Asia/Taipei');
  const zone = d?.meta.timezone;
  useEffect(() => {
    if (zone) onZone?.(zone);
  }, [zone, onZone]);
  const attempt = query.unit === 'attempt';
  const key = (r: TaskRecord) => taskKey(r.task) + (attempt ? r.attempts[0]?.attemptId : '');
  return (
    <>
      <Status result={report} />
      {d && (
        <>
          <Applied meta={d.meta} />
          {d.items.length ? (
            <DataTable
              caption={t('taskHistory')}
              rows={d.items}
              rowName={(r) => r.task.taskId}
              rowKey={key}
              onOpen={(r) => open(r.task)}
              columns={[
                {
                  key: 'task',
                  label: t('taskProject'),
                  render: (r) => (
                    <>
                      {r.task.taskId}
                      <small>{names.project(r.task.projectId)}</small>
                    </>
                  ),
                },
                { key: 'target', label: t('publishedTarget'), render: (r) => r.task.target },
                { key: 'outcome', label: t('finalResult'), render: (r) => result(r.task.outcome) },
                {
                  key: 'attempts',
                  label: t('attemptsAndResults'),
                  render: (r) =>
                    r.attempts.length
                      ? r.attempts.map((a) => (
                          <div key={a.attemptId}>
                            {step(a)} · {names.agent(a.agent)} · {result(a.outcome)}{a.reason && a.reason !== a.outcome && ' · ' + reasonText(a.reason)}
                            <small> {a.attemptId}</small>
                          </div>
                        ))
                      : t('noAttempts'),
                },
                {
                  key: 'time',
                  label: attempt ? t('dispatchedEnded') : t('acceptedCompleted'),
                  render: (r) =>
                    attempt ? (
                      r.attempts.map((a) => (
                        <div key={a.attemptId}>
                          {time(a.dispatchedAt)} → {time(a.endedAt)}
                        </div>
                      ))
                    ) : (
                      <>
                        {time(r.task.acceptedAt)} → {time(r.task.completedAt)}
                      </>
                    ),
                },
              ]}
            />
          ) : (
            <p>{t('noTasks')}</p>
          )}
          <div className="mon-line">
            <Export query={query} options={['tasks']} />
            {(cursors.length > 0 || d.nextCursor) && (
              <>
                <button disabled={!cursors.length} onClick={() => set(cursors.slice(0, -1))}>
                  {t('previous')}
                </button>
                {t('page', { count: cursors.length + 1 })}
                <button disabled={!d.nextCursor} onClick={() => set([...cursors, d.nextCursor!])}>
                  {t('next')}
                </button>
              </>
            )}
          </div>
        </>
      )}
    </>
  );
}
