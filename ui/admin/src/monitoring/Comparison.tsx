import { useContext } from 'react';
import { DataTable } from '../components/DataTable';
import { NamesContext } from './Common';
import { groups } from './Filters';
import { duration, metrics, number, percent, rate, sample, unit } from './format';
import type { Level, Row, Query, Breakdown } from './types';

export function narrow(row: Row, query: Query) {
  const q = { ...query };
  for (const key of ['workspaceId', 'projectId', 'sourceProjectId', 'agentId', 'groupId', 'target'] as const)
    if (!q[key] && row[key]) q[key] = row[key];
  if (['agentVersion', 'skillVersion', 'harnessVersion'].includes(q.groupBy)) q[q.groupBy] = row.name;
  return q;
}
type Props = {
  source?: string;
  rows: Row[];
  query: Query;
  level: Level;
  show: (r: Row, failure: boolean) => void;
  selected: string[];
  select: (keys: string[]) => void;
};
export function Comparison({ source, rows, query, level, show, selected, select }: Props) {
  const names = useContext(NamesContext);
  const project = level === 'service';
  const data = rows.map((row) => ({ ...row, ...metrics(row.current, level), prior: metrics(row.previous, level) }));
  const compare = (now: string | number, then: string | number) => (
    <>
      {now}
      {query.compare === 'yes' && <small>前期 {then}</small>}
    </>
  );
  return (
    <>
      <h3 className="mon-comparison">
        {project ? '專案分布' : groups[query.groupBy]} · {rows.length} 筆
      </h3>
      {data.length ? (
        <DataTable
          caption="效能比較"
          pageSize={25}
          rows={data}
          rowKey={(r) => r.key}
          rowName={(r) => r.name}
          onOpen={(r) => show(r, false)}
          columns={[
            {
              key: 'name',
              label: '名稱',
              sort: (r) => r.name,
              render: (r) => (
                <>
                  {source && (r.projectId ? (r.projectId === source ? '本案 · ' : '子案 · ') : '歸屬未知 · ')}
                  {r.name || '未知'}
                  {r.sourceProjectId && <small>{names.project(r.sourceProjectId)}</small>}
                </>
              ),
            },
            {
              key: 'count',
              label: unit(level) + '數',
              numeric: true,
              sort: (r) => r.count,
              render: (r) => compare(number(r.count), number(r.prior.count)),
            },
            {
              key: 'success',
              label: '成功率',
              numeric: true,
              sort: (r) => r.results.success.value ?? -1,
              render: (r) => (
                <>
                  {compare(rate(r.results.success), rate(r.prior.results.success))}
                  <small>{sample(r.results.success)}</small>
                </>
              ),
            },
            {
              key: 'failure',
              label: '失敗',
              numeric: true,
              sort: (r) => r.results.failure.numerator,
              render: (r) =>
                r.results.failure.numerator ? (
                  <button
                    className="link"
                    aria-label={r.name + ' 的失敗 ' + r.results.failure.numerator + ' 筆'}
                    onClick={() => show(r, true)}
                  >
                    {r.results.failure.numerator}
                  </button>
                ) : r.results.failure.denominator ? (
                  0
                ) : (
                  '無資料'
                ),
            },
            {
              key: 'avg',
              label: '平均耗時',
              numeric: true,
              sort: (r) => r.duration.averageMs ?? -1,
              render: (r) => compare(duration(r.duration.averageMs), duration(r.prior.duration.averageMs)),
            },
            {
              key: 'p95',
              label: 'P95 耗時',
              numeric: true,
              sort: (r) => r.duration.p95Ms ?? -1,
              render: (r) => compare(duration(r.duration.p95Ms), duration(r.prior.duration.p95Ms)),
            },
            {
              key: 'busy',
              label: '忙碌率',
              numeric: true,
              sort: (r) => r.current.capacity.busyRate ?? -1,
              render: (r) =>
                r.current.capacity.busyRate == null
                  ? '資料不足'
                  : compare(percent(r.current.capacity.busyRate), percent(r.previous.capacity.busyRate)),
            },
            {
              key: 'compare',
              label: '趨勢',
              render: (r) => (
                <label className="mon-check">
                  <input
                    type="checkbox"
                    aria-label={'比較 ' + r.name}
                    checked={selected.includes(r.key)}
                    onChange={(e) => select(e.target.checked ? [...selected, r.key] : selected.filter((k) => k !== r.key))}
                  />
                  比較
                </label>
              ),
            },
          ]}
        />
      ) : (
        <p>沒有符合條件的資料，請調整期間或清除條件。</p>
      )}
    </>
  );
}
const versionText = (v?: string) => (!v || v === 'unknown' ? '未知' : v);
export function DistributionTable({ items }: { items: Breakdown[] }) {
  const names = useContext(NamesContext);
  return (
    <>
      <h3>專案、目標與上游分布</h3>
      {items.length ? (
        <DataTable
          caption="使用分布"
          pageSize={10}
          rows={items}
          rowKey={(r) => JSON.stringify([r.agent, r.projectId, r.target, r.revision, r.versions])}
          rowName={(r) => names.agent(r.agent)}
          columns={[
            {
              key: 'agent',
              label: '上游 Agent',
              sort: (r) => names.agent(r.agent),
              render: (r) => (
                <>
                  {names.agent(r.agent)}
                  <small>{names.project(r.agent.sourceProjectId)}</small>
                </>
              ),
            },
            { key: 'project', label: '專案', render: (r) => names.project(r.projectId) },
            { key: 'target', label: '發布目標', render: (r) => r.target || '未知' },
            {
              key: 'version',
              label: 'Agent / Skill / Harness',
              render: (r) => [r.versions.agent, r.versions.skill, r.versions.harness].map(versionText).join(' / '),
            },
            { key: 'attempts', label: '嘗試數', numeric: true, sort: (r) => r.current.attempts, render: (r) => number(r.current.attempts) },
            {
              key: 'success',
              label: '成功率',
              numeric: true,
              sort: (r) => r.current.agent.success.value ?? -1,
              render: (r) => rate(r.current.agent.success) + ' · ' + sample(r.current.agent.success),
            },
          ]}
        />
      ) : (
        <p>尚無使用分布。</p>
      )}
    </>
  );
}
