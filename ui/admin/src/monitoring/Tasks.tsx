import { useContext, useEffect, useState } from 'react';
import { DataTable } from '../components/DataTable';
import { Modal } from '../components/Modal';
import { useReport } from './adapter';
import { Applied, Export, NamesContext, Status } from './Common';
import { clock, duration as formatDuration, known, outcomes, reasonText } from './format';
import type { Attempt, Query, TaskKey, TaskRecord } from './types';

export const taskKey = ({ taskId, projectId, workspaceId }: TaskKey) =>
  new URLSearchParams({ workspaceId, projectId, taskId }).toString();
export type Open = (key: TaskKey) => void;
const result = (v: string) => outcomes[v] ?? (v || '未知');
const steps: Record<string, string> = { accepted: '受理', dispatched: '派工', started: '開始執行', ended: '嘗試結束', completed: '完成' };
const step = (a: Attempt) => (a.reassigned ? '改派' : a.retry ? '重試' : a.first ? '首次派工' : '派工');
function elapsed(start: string, end: string) {
  const ms = Date.parse(known(end)) - Date.parse(known(start));
  return ms >= 0 ? ms : null;
}
function duration(start: string, end: string) {
  const ms = elapsed(start, end);
  return ms === null ? '未知' : formatDuration(ms);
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
  const t = d?.task;
  const occupied = occupancy(d?.attempts ?? []);
  const link = (key: TaskKey) => (
    <button className="link" key={taskKey(key)} onClick={() => open(key)}>
      {key.taskId}
    </button>
  );
  return (
    <Modal variant="drawer" wide title={t?.taskId ?? '任務詳情'} subtitle={t && names.project(t.projectId)} onDismiss={close}>
      <div className="modal-body mon">
        <Status result={report} />
        {d && t && (
          <>
            <h3>
              {t.target} · {result(t.outcome)}
            </h3>
            <p>
              發布來源 {names.project(t.sourceProjectId)} · 版本 {t.revision || '未知'} · 受理 {time(t.acceptedAt)} · 完成{' '}
              {time(t.completedAt)} · 總響應 {duration(t.acceptedAt, t.completedAt)} · 排隊 {formatDuration(t.queueMs)}
            </p>
            <div className="mon-line">
              {d.parent && <>父任務 {link(d.parent)}</>} 委派 {d.children.length} 筆 {d.children.map(link)}
            </div>
            <h3>派工順序 · {d.attempts.length} 次嘗試</h3>
            <p>
              累計占用 {occupied.seconds === null ? '未知' : occupied.seconds + ' 槽秒'} · 有效 {occupied.count} /{' '}
              {d.attempts.length} 次（每次派工至結束計一槽，僅累計已知區間）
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
                    派工 {time(a.dispatchedAt)} → 結束 {time(a.endedAt)} · 派工至結束 {duration(a.dispatchedAt, a.endedAt)}
                    <br />
                    開始 {time(a.startedAt)} · 實際執行 {duration(a.startedAt, a.endedAt)}
                  </p>
                  <p>
                    Agent {a.versions?.agent || '未知'} · Skill {a.versions?.skill || '未知'} · Harness{' '}
                    {a.versions?.harness || '未知'}
                  </p>
                </section>
              ))}
            <h3>執行時間軸</h3>
            {d.timeline.length ? (
              <ol>
                {d.timeline.map((event, i) => (
                  <li key={i}>
                    {time(event.at)} · {steps[event.kind] ?? event.kind} {event.attemptId} {reasonText(event.reason)}
                  </li>
                ))}
              </ol>
            ) : (
              <p>無事件紀錄</p>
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
              caption="任務歷程"
              rows={d.items}
              rowName={(r) => r.task.taskId}
              rowKey={key}
              onOpen={(r) => open(r.task)}
              columns={[
                {
                  key: 'task',
                  label: '任務 / 專案',
                  render: (r) => (
                    <>
                      {r.task.taskId}
                      <small>{names.project(r.task.projectId)}</small>
                    </>
                  ),
                },
                { key: 'target', label: '發布目標', render: (r) => r.task.target },
                { key: 'outcome', label: '最終結果', render: (r) => result(r.task.outcome) },
                {
                  key: 'attempts',
                  label: '嘗試與結果',
                  render: (r) =>
                    r.attempts.length
                      ? r.attempts.map((a) => (
                          <div key={a.attemptId}>
                            {step(a)} · {names.agent(a.agent)} · {result(a.outcome)}{a.reason && a.reason !== a.outcome && ' · ' + reasonText(a.reason)}
                            <small> {a.attemptId}</small>
                          </div>
                        ))
                      : '無嘗試',
                },
                {
                  key: 'time',
                  label: attempt ? '派工 / 結束' : '受理 / 完成',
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
            <p>沒有符合條件的任務。</p>
          )}
          <div className="mon-line">
            <Export query={query} options={['tasks']} />
            {(cursors.length > 0 || d.nextCursor) && (
              <>
                <button disabled={!cursors.length} onClick={() => set(cursors.slice(0, -1))}>
                  上一頁
                </button>
                第 {cursors.length + 1} 頁
                <button disabled={!d.nextCursor} onClick={() => set([...cursors, d.nextCursor!])}>
                  下一頁
                </button>
              </>
            )}
          </div>
        </>
      )}
    </>
  );
}
