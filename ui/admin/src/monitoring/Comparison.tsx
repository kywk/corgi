import { useContext } from 'react';
import { DataTable } from '../components/DataTable';
import { NamesContext } from './Common';
import { groups } from './Filters';
import { duration, metrics, number, percent, rate, sample, countTitle } from './format';
import type { Level, Row, Query, Breakdown } from './types';
import { scope } from '../i18n';

const t = scope('monitoring');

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
      {query.compare === 'yes' && <small>{t('previousValue', { value: then })}</small>}
    </>
  );
  return (
    <>
      <h3 className="mon-comparison">
        {t('groupCount', { name: project ? t('projectSpread') : groups[query.groupBy], count: rows.length })}
      </h3>
      {data.length ? (
        <DataTable
          caption={t('comparison')}
          pageSize={25}
          rows={data}
          rowKey={(r) => r.key}
          rowName={(r) => r.name}
          onOpen={(r) => show(r, false)}
          columns={[
            {
              key: 'name',
              label: t('name'),
              sort: (r) => r.name,
              render: (r) => (
                <>
                  {source && (r.projectId ? (r.projectId === source ? t('own') : t('child')) : t('unknownOwner')) + ' · '}
                  {r.name || t('unknown')}
                  {r.sourceProjectId && <small>{names.project(r.sourceProjectId)}</small>}
                </>
              ),
            },
            {
              key: 'count',
              label: countTitle(level),
              numeric: true,
              sort: (r) => r.count,
              render: (r) => compare(number(r.count), number(r.prior.count)),
            },
            {
              key: 'success',
              label: t('successRate'),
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
              label: t('failures'),
              numeric: true,
              sort: (r) => r.results.failure.numerator,
              render: (r) =>
                r.results.failure.numerator ? (
                  <button
                    className="link"
                    aria-label={t('failuresOf', { name: r.name, count: r.results.failure.numerator })}
                    onClick={() => show(r, true)}
                  >
                    {r.results.failure.numerator}
                  </button>
                ) : r.results.failure.denominator ? (
                  0
                ) : (
                  t('noData')
                ),
            },
            {
              key: 'avg',
              label: t('averageDuration'),
              numeric: true,
              sort: (r) => r.duration.averageMs ?? -1,
              render: (r) => compare(duration(r.duration.averageMs), duration(r.prior.duration.averageMs)),
            },
            {
              key: 'p95',
              label: t('p95Duration'),
              numeric: true,
              sort: (r) => r.duration.p95Ms ?? -1,
              render: (r) => compare(duration(r.duration.p95Ms), duration(r.prior.duration.p95Ms)),
            },
            {
              key: 'busy',
              label: t('busyRate'),
              numeric: true,
              sort: (r) => r.current.capacity.busyRate ?? -1,
              render: (r) =>
                r.current.capacity.busyRate == null
                  ? t('notEnough')
                  : compare(percent(r.current.capacity.busyRate), percent(r.previous.capacity.busyRate)),
            },
            {
              key: 'compare',
              label: t('trend'),
              render: (r) => (
                <label className="mon-check">
                  <input
                    type="checkbox"
                    aria-label={t('compareName', { name: r.name })}
                    checked={selected.includes(r.key)}
                    onChange={(e) => select(e.target.checked ? [...selected, r.key] : selected.filter((k) => k !== r.key))}
                  />
                  {t('compare')}
                </label>
              ),
            },
          ]}
        />
      ) : (
        <p>{t('noRows')}</p>
      )}
    </>
  );
}
const versionText = (v?: string) => (!v || v === 'unknown' ? t('unknown') : v);
export function DistributionTable({ items }: { items: Breakdown[] }) {
  const names = useContext(NamesContext);
  return (
    <>
      <h3>{t('distribution.title')}</h3>
      {items.length ? (
        <DataTable
          caption={t('distribution')}
          pageSize={10}
          rows={items}
          rowKey={(r) => JSON.stringify([r.agent, r.projectId, r.target, r.revision, r.versions])}
          rowName={(r) => names.agent(r.agent)}
          columns={[
            {
              key: 'agent',
              label: t('upstreamAgent'),
              sort: (r) => names.agent(r.agent),
              render: (r) => (
                <>
                  {names.agent(r.agent)}
                  <small>{names.project(r.agent.sourceProjectId)}</small>
                </>
              ),
            },
            { key: 'project', label: t('project'), render: (r) => names.project(r.projectId) },
            { key: 'target', label: t('publishedTarget'), render: (r) => r.target || t('unknown') },
            {
              key: 'version',
              label: 'Agent / Skill / Harness',
              render: (r) => [r.versions.agent, r.versions.skill, r.versions.harness].map(versionText).join(' / '),
            },
            { key: 'attempts', label: t('attempts'), numeric: true, sort: (r) => r.current.attempts, render: (r) => number(r.current.attempts) },
            {
              key: 'success',
              label: t('successRate'),
              numeric: true,
              sort: (r) => r.current.agent.success.value ?? -1,
              render: (r) => rate(r.current.agent.success) + ' · ' + sample(r.current.agent.success),
            },
          ]}
        />
      ) : (
        <p>{t('distribution.empty')}</p>
      )}
    </>
  );
}
