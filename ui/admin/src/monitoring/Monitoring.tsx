import { useEffect, useState, type ReactNode } from 'react';
import { Modal } from '../components/Modal';
import { Tabs, type Tab } from '../components/Tabs';
import type { MonitorPage } from '../pages';
import { formatRoute, navigate, useFilters, useRoute } from '../router';
import { useReport } from './adapter';
import { Export, NamesContext, ReportScope, Status, useNames } from './Common';
import { Comparison, DistributionTable, narrow } from './Comparison';
import { Filters, reportScope } from './Filters';
import { Insights } from './Insights';
import { Load } from './Live';
import { Breakdown, Totals, type Stats } from './Metrics';
import { TaskDrawer, TaskList, taskKey, type Open } from './Tasks';
import { Trends } from './Trends';
import { outcomes, reasonText } from './format';
import { range } from './period';
import type { Level, Query, Responses, Scope, Row } from './types';
import './monitoring.css';
import { scope } from '../i18n';

const t = scope('monitoring');

type Section = 'compare' | 'trend' | 'spread' | 'alerts';
const sections: Tab<Section>[] = [
  { id: 'compare', get title() { return t('compare'); }, icon: 'overview' },
  { id: 'trend', get title() { return t('trend'); }, icon: 'usage' },
  { id: 'spread', get title() { return t('spread'); }, icon: 'nodes' },
  { id: 'alerts', get title() { return t('alerts'); }, icon: 'event-subscriptions' },
];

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
      <h3>{attempt ? t('attemptHistory') : t('taskHistory')}</h3>
      {failure && (
        <div className="ds-switch" role="group" aria-label={t('failedResults')}>
          {failures.map(([code, n]) => (
            <button type="button" className="ds-option" key={code} aria-pressed={code === outcome} onClick={() => choose(code)}>
              {outcomes[code]} {n}
            </button>
          ))}
        </div>
      )}
      <div className="mon-line">
        <label>
          {t('result')}
          <select value={outcome} onChange={(e) => choose(e.target.value)}>
            <option value="">{t('all')}</option>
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
            {t('reason')}
            <input type="search" name="reason" />
          </label>
          <button>{t('findRecords')}</button>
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
      <h3>{t('liveLoad')}</h3>
      <Status result={live} />
      {live.data && <Load live={live.data.live} zone={live.data.meta.timezone} open={open} compact />}
      <Status result={summary} />
      {stats && d && (
        <>
          <Totals {...stats} />
          <Trends query={query} level={level} />
          <Breakdown {...stats} />
          <DistributionTable items={d.breakdowns ?? []} />
          <h3>{t('failureReasons')}</h3>
          <p>
            {Object.entries(d.current.failureReasons)
              .map(([reason, count]) => t('reasonCount', { reason: reasonText(reason), count: count }))
              .join(' · ') || t('failureReasons.empty')}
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
      <h3>{t('last24')}</h3>
      {history ? <History {...{ query, level, open }} /> : <Detail {...{ query, level, open }} />}
      {id && <TaskDrawer key={id} id={id} open={open} close={() => set('')} />}
    </div>
  );
}

type ReportProps = {
  title: string;
  tab?: string;
  data?: Responses['summary'];
  stats?: Stats;
  source?: string;
  heat: boolean;
  query: Query;
  level: Level;
  selected: string[];
  show: (row: Row, failure: boolean) => void;
  open: Open;
  set: (key: string, value: string) => void;
  toolbar: ReactNode;
};
/** 同一次查詢的四種閱讀任務。分頁記在網址，條件與摘要不隨切換重設。 */
function ReportTabs({ title, tab, data, stats, source, heat, query, level, selected, show, open, set, toolbar }: ReportProps) {
  const content = (section: Section) => {
    if (!data || !stats) return null;
    if (section === 'trend') return <Trends {...{ query, level, selected, heat }} />;
    if (section === 'alerts') return <Insights {...{ query, open }} />;
    if (section === 'spread')
      return (
        <>
          <Breakdown {...stats} />
          <DistributionTable items={data.breakdowns ?? []} />
        </>
      );
    return (
      <>
        {source && <h3>{t('sharedTotal', { id: source })}</h3>}
        <Totals {...stats} />
        <Comparison
          {...{ source, query, level, show, selected }}
          rows={data.rows}
          select={(keys) => set('selection', new URLSearchParams(keys.map((k) => ['key', k])).toString())}
        />
      </>
    );
  };
  return (
    <Tabs
      label={t('tabsOf', { title })}
      tabs={sections.map((item) => (item.id === 'trend' ? { ...item, count: selected.length } : item))}
      value={sections.find(({ id }) => id === tab)?.id ?? 'compare'}
      onChange={(id) => set('tab', id === 'compare' ? '' : id)}
      toolbar={toolbar}
    >
      {(id) => data && <section className="ds-panel mon">{content(id)}</section>}
    </Tabs>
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
    if (values.tab) params = { ...params, tab: values.tab };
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
  const conditions = (
    <Filters
      key={JSON.stringify([now, values.period, values.groupBy, shared])}
      {...{ mode, values, apply, zone, sourceOption, shared }}
    />
  );
  const invalid = !live && !window.from && <p role="alert">{t('invalidDates')}</p>;
  const totals = stats && (
    <Totals {...stats} live={liveData?.live} incompleteCapacity={liveData?.meta.missingReason === 'incomplete_capacity'} />
  );
  return (
    <>
      {page && (
        <div className="ds-head">
          <h1 className="ds-title">{page.title}</h1>
          {(live || d) && (
            <div className="ds-actions">
              {live && <button onClick={() => pause(!paused)}>{paused ? t('resume') : t('pause')}</button>}
              {d && <Export query={query} options={[usage ? 'projects' : 'agents', 'series', 'failureReasons']} />}
            </div>
          )}
        </div>
      )}
      {overview && (
        <>
          <section className="ds-panel">
            <div className="ds-panel-head">
              <h2>{t('summary')}</h2>
              <div className="ds-actions">
                <a href={formatRoute({ ...route, page: 'agent-performance', item: '' })}>{t('toPerformance')}</a>
                <a href={formatRoute({ ...route, page: 'project-usage', item: '' })}>{t('projectUsage')}</a>
              </div>
            </div>
            <div className="mon">
              {conditions}
              {load.error !== undefined && summary.error === undefined && <Status result={load} />}
              {invalid}
              {window.from && <Status result={summary} />}
              {totals}
            </div>
          </section>
          {d && (
            <>
              <section className="ds-panel mon">
                <Trends {...{ query, level, selected }} />
              </section>
              <section className="ds-panel mon">
                <Insights {...{ query, open }} />
              </section>
            </>
          )}
        </>
      )}
      {(live || history) && (
        <>
          {conditions}
          <section className="ds-panel mon">
            <h2 className="sr-only">{t('queryAndResults')}</h2>
            {invalid}
            {live && <Status result={load} />}
            {live && liveData && <Load live={liveData.live} zone={liveData.meta.timezone} open={open} />}
            {history && window.from && <TaskList key={JSON.stringify(query)} onZone={setZone} {...{ query, open }} />}
          </section>
        </>
      )}
      {!overview && !live && !history && (
        <ReportTabs
          title={page.title}
          tab={values.tab}
          source={shared ? scope.projectId : undefined}
          heat={usage}
          {...{ data: d, stats, query, level, selected, show, open, set }}
          toolbar={
            <>
              {conditions}
              <div className="mon-state">
                {invalid}
                {window.from && <Status result={summary} />}
              </div>
            </>
          }
        />
      )}
      {row && (
        <Modal variant="drawer" wide title={row.name || t('unknown')} subtitle={page?.title} onDismiss={close}>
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
