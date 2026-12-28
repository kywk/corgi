import { useEffect, useState } from 'react';
import { Modal } from '../components/Modal';
import type { MonitorPage } from '../pages';
import { formatRoute, navigate, useFilters, useRoute } from '../router';
import { useReport } from './adapter';
import { Export, NamesContext, ReportScope, Status, useNames } from './Common';
import { Comparison, DistributionTable, narrow } from './Comparison';
import { Filters, reportScope } from './Filters';
import { Insights } from './Insights';
import { Load } from './Live';
import { Breakdown, Totals } from './Metrics';
import { TaskDrawer, TaskList, taskKey, type Open } from './Tasks';
import { Trends } from './Trends';
import { outcomes, reasonText } from './format';
import { range } from './period';
import type { Level, Query, Scope, Row } from './types';
import './monitoring.css';

type View = { query: Query; level: Level; open: Open };
function History({ query, level, open, failure }: View & { failure?: Row }) {
  const failures = Object.entries(failure?.current[level].outcomes ?? {}).filter(
    ([code, n]) =>
      n > 0 &&
      ['failure', 'execution_timeout', 'attributed_offline', 'gateway_error', 'queue_timeout'].includes(code) &&
      (level !== 'agent' || !['gateway_error', 'queue_timeout'].includes(code)),
  );
  const [outcome, choose] = useState(failure ? (failures[0]?.[0] ?? 'failure') : '');
  const [reason, setReason] = useState('');
  const attempt = level === 'agent';
  const params = {
    ...query,
    unit: attempt ? 'attempt' : 'task',
    timeBasis: attempt ? 'endedAt' : 'completedAt',
    outcome,
    reason,
  };
  return (
    <>
      <h3>{attempt ? '嘗試' : '任務'}歷程</h3>
      {failure && (
        <div className="mon-line">
          {failures.map(([code, n]) => (
            <button key={code} aria-pressed={code === outcome} onClick={() => choose(code)}>
              {outcomes[code]} {n}
            </button>
          ))}
        </div>
      )}
      <div className="mon-line">
        <label>
          結果
          <select value={outcome} onChange={(e) => choose(e.target.value)}>
            <option value="">全部</option>
            {Object.entries(outcomes).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        </label>
        <form
          className="mon-line"
          onSubmit={(e) => {
            e.preventDefault();
            setReason(String(new FormData(e.currentTarget).get('reason')));
          }}
        >
          <label>
            原因
            <input type="search" name="reason" />
          </label>
          <button>查詢紀錄</button>
        </form>
      </div>
      <TaskList key={JSON.stringify(params)} query={params} open={open} />
    </>
  );
}

function Detail({ query, level, open }: View) {
  const live = useReport('live', query, true);
  const summary = useReport('summary', query);
  const d = summary.data;
  const stats = d && {
    current: d.current,
    completeSince: d.meta.completeSince,
    previous: query.compare === 'yes' ? d.previous : undefined,
    zone: d.meta.timezone,
    level,
  };
  return (
    <>
      <h3>即時負載</h3>
      <Status result={live} />
      {live.data && <Load live={live.data.live} zone={live.data.meta.timezone} open={open} compact />}
      <Status result={summary} />
      {stats && d && (
        <>
          <Totals {...stats} />
          <Trends query={query} level={level} />
          <Breakdown {...stats} />
          <DistributionTable items={d.breakdowns ?? []} />
          <h3>失敗原因</h3>
          <p>
            {Object.entries(d.current.failureReasons)
              .map(([reason, count]) => reasonText(reason) + ' ' + count + ' 次')
              .join(' · ') || '無失敗原因紀錄'}
          </p>
          <Insights query={query} open={open} />
          <History {...{ query, level, open }} />
        </>
      )}
    </>
  );
}

type ResourceProps = { scope: Scope; filter: Query; level: Level; history?: boolean };
export function ResourceMonitor(props: ResourceProps) {
  return (
    <ReportScope>
      <NamesContext value={useNames(props.scope)}>
        <ResourceContent {...props} />
      </NamesContext>
    </ReportScope>
  );
}
function ResourceContent({ scope, filter, level, history = false }: ResourceProps) {
  const [id, set] = useState('');
  const [now] = useState(Date.now);
  const query = {
    ...scope,
    ...filter,
    ...range({}, 'Asia/Taipei', now),
    compare: 'yes',
    groupBy: level === 'service' ? 'project' : level,
  };
  const open: Open = (t) => set(taskKey(t));
  return (
    <div className="mon">
      <h3>近 24 小時 · 與前期比較</h3>
      {history ? <History {...{ query, level, open }} /> : <Detail {...{ query, level, open }} />}
      {id && <TaskDrawer key={id} id={id} open={open} close={() => set('')} />}
    </div>
  );
}

type MonitorProps = { page?: MonitorPage; scope: Scope };
export function Monitoring(props: MonitorProps) {
  return (
    <ReportScope>
      <NamesContext value={useNames(props.scope)}>
        <MonitorContent {...props} />
      </NamesContext>
    </ReportScope>
  );
}
function MonitorContent({ page, scope }: MonitorProps) {
  const mode = page?.slug ?? 'overview';
  const overview = !page,
    live = mode === 'monitor-live',
    history = mode === 'task-history',
    usage = mode === 'project-usage';
  const { values, set } = useFilters();
  const route = useRoute();
  const [zone, setZone] = useState('Asia/Taipei');
  const [now, anchor] = useState(Date.now);
  const [paused, pause] = useState(false);
  const groupBy = mode === 'agent-performance' ? values.groupBy || 'agent' : 'project';
  const level: Level = groupBy === 'project' ? 'service' : ['target', 'group'].includes(groupBy) ? 'target' : 'agent';
  const window = range(values, zone, now);
  const { sourceOption, shared, filters } = reportScope(usage, scope, values);
  const query: Query = { ...filters, groupBy, ...window };
  const summary = useReport('summary', live || history || !window.from ? null : query);
  const load = useReport('live', live || overview ? query : null, !paused);
  const d = summary.data;
  const timezone = d?.meta.timezone ?? load.data?.meta.timezone;
  useEffect(() => {
    if (timezone) setZone(timezone);
  }, [timezone]);
  const open: Open = (t) => navigate({ item: taskKey(t) });
  const selected = new URLSearchParams(values.selection).getAll('key');
  const row = values.view && d?.rows.find((r) => r.key === values.row);
  function show(r: Row, failure: boolean) {
    const params = new URLSearchParams(route.filter);
    params.set('row', r.key);
    params.set('view', failure ? 'failure' : 'detail');
    navigate({ filter: params.toString() });
  }
  function close() {
    const params = new URLSearchParams(route.filter);
    params.delete('row');
    params.delete('view');
    navigate({ filter: params.toString() }, { replace: true });
  }
  function apply(params: Query) {
    anchor(Date.now());
    navigate({ item: '', filter: new URLSearchParams(params).toString() }, { replace: true });
  }
  const liveData = load.data;
  const stats = d && {
    current: d.current,
    completeSince: d.meta.completeSince,
    previous: values.compare === 'yes' ? d.previous : undefined,
    zone: d.meta.timezone,
    level,
  };
  return (
    <>
      {page && (
        <div className="heading">
          <h1>{page.title}</h1>
          {live && <button onClick={() => pause(!paused)}>{paused ? '恢復每 5 秒更新' : '暫停每 5 秒更新'}</button>}
          {d && <Export query={query} options={[usage ? 'projects' : 'agents', 'series', 'failureReasons']} />}
        </div>
      )}
      <section className="panel mon">
        {overview && (
          <div className="heading">
            <h2>執行概況</h2>
            <a href={formatRoute({ ...route, page: 'agent-performance', item: '' })}>比較 Agent 效能</a>
            <a href={formatRoute({ ...route, page: 'project-usage', item: '' })}>專案使用分析</a>
          </div>
        )}
        {!overview && <h2 className="sr-only">查詢條件與結果</h2>}
        <Filters
          key={JSON.stringify([now, values.period, values.groupBy, shared])}
          {...{ mode, values, apply, zone, sourceOption, shared }}
        />
        {(live || (overview && load.error !== undefined && summary.error === undefined)) && <Status result={load} />}
        {live && liveData && <Load live={liveData.live} zone={liveData.meta.timezone} open={open} />}
        {!live && !window.from && <p role="alert">請確認起訖日期，迄日須在起日當天或之後。</p>}
        {history && window.from && <TaskList key={JSON.stringify(query)} onZone={setZone} {...{ query, open }} />}
        {!live && !history && window.from && <Status result={summary} />}
        {stats && d && (
          <>
            {shared && <h3>同發布來源的已授權專案合計 · 發布來源 {scope.projectId}</h3>}
            <Totals
              {...stats}
              live={liveData?.live}
              incompleteCapacity={liveData?.meta.missingReason === 'incomplete_capacity'}
            />
            {!overview && (
              <Comparison
                source={shared ? scope.projectId : undefined}
                rows={d.rows}
                {...{ query, level, show, selected }}
                select={(keys) => set('selection', new URLSearchParams(keys.map((k) => ['key', k])).toString())}
              />
            )}
          </>
        )}
      </section>
      {stats && d && (
        <>
          <section className="panel mon">
            <Trends {...{ query, level, selected }} heat={usage} />
          </section>
          {!overview && (
            <section className="panel mon">
              <Breakdown {...stats} />
              <DistributionTable items={d.breakdowns ?? []} />
            </section>
          )}
          <section className="panel mon">
            <Insights {...{ query, open }} />
          </section>
        </>
      )}
      {row && (
        <Modal variant="drawer" wide title={row.name || '未知'} subtitle={page?.title} onDismiss={close}>
          <div className="modal-body mon">
            {values.view === 'failure' ? (
              <History query={narrow(row, query)} level={level} open={open} failure={row} />
            ) : (
              <Detail query={narrow(row, query)} level={level} open={open} />
            )}
          </div>
        </Modal>
      )}
      {route.item && (!values.view || row) && (
        <TaskDrawer id={route.item} key={route.item} open={open} close={() => navigate({ item: '' }, { replace: true })} />
      )}
    </>
  );
}
