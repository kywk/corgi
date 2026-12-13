import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { Button, DataTable, EmptyState, Notice, PageHeader } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { field, identifier, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { taskStatusLabels } from '../operations';
import { adminHref, scopeQuery } from '../routes';
import type { AdminRoute } from '../routes';
import { hasScopedAction } from '../workbench/workbench-access';
import { sessionKey, workbenchAction } from '../workbench/workbench-auth';
import { atBasisLabels, BudgetAlerts, count as ledgerCount, money, queryDate, sourceLabels } from './costs';
import type { EnterpriseResources } from './model';
import { agentFilter, agentFilterQuery, overviewReturn, utcBoundary } from './overview-links';
import type { OverviewCost, OverviewPeriod, OverviewReport, OverviewTasks, OverviewWindow } from './overview-model';
import { OverviewInbox } from './overview-inbox';
import { OverviewLayout } from './overview-layout';
import { OverviewServices } from './overview-services';
import { OverviewTrend } from './overview-trend';
import { useAccessRecovery } from './scoped-client';
import './overview.css';

const number = new Intl.NumberFormat('zh-TW');
const rate = new Intl.NumberFormat('zh-TW', { style: 'percent', maximumFractionDigits: 1 });
const change = new Intl.NumberFormat('zh-TW', { style: 'percent', maximumFractionDigits: 1, signDisplay: 'exceptZero' });
const signedNumber = new Intl.NumberFormat('zh-TW', { maximumFractionDigits: 1, signDisplay: 'exceptZero' });
const utcTime = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'medium', timeZone: 'UTC' });
const dayMs = 86_400_000;
const maxPeriodDays = 90;
const agentPageSize = 50;
const noAgent = '未指定 Agent';

function recentWindow(): OverviewWindow {
  const before = Math.floor(Date.now() / dayMs) * dayMs;
  return {
    from: new Date(before - 7 * dayMs).toISOString().replace('.000Z', 'Z'),
    before: new Date(before).toISOString().replace('.000Z', 'Z'),
  };
}

function dayOf(value: string) {
  return value.slice(0, 10);
}

function windowLabel({ from, before }: OverviewWindow) {
  return `${utcBoundary(from)} 至 ${utcBoundary(before)}`;
}

function duration(ms: number) {
  if (ms < 1000) return `${number.format(ms)} 毫秒`;
  if (ms < 60_000) return `${number.format(ms / 1000)} 秒`;
  if (ms >= dayMs) return `${Math.floor(ms / dayMs)} 天 ${Math.floor(ms % dayMs / 3_600_000)} 小時`;
  if (ms >= 3_600_000) return `${Math.floor(ms / 3_600_000)} 小時 ${Math.floor(ms % 3_600_000 / 60_000)} 分`;
  return `${number.format(Math.floor(ms / 60_000))} 分 ${Math.floor(ms % 60_000 / 1000)} 秒`;
}

function scopedQuery(scope: AdminScope) {
  return { ...scopeQuery(scope), all: scope.workspace_id ? undefined : '1' };
}

function DrillValue({ id, href, label, children }: {
  id: string; href?: string; label: string; children: ReactNode;
}) {
  return href ? <a id={id} href={href} aria-label={label} className="overview-drill" onClick={event => {
    if (event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      const back = overviewReturn(new URLSearchParams(href.slice(href.indexOf('?') + 1)));
      if (back) window.history.replaceState(window.history.state, '', back);
    }
  }}>{children}</a> : children;
}

function Filters({ window, agent, currency, agents, apply, reset, observedAt }: {
  window: OverviewWindow; agent?: string; currency?: string; agents: OverviewReport['by_agent'];
  apply: (values: Record<string, string | undefined>) => void;
  reset?: string; observedAt?: string;
}) {
  const options = useId();
  const [error, setError] = useState('');
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    const startDate = field(values, 'from');
    const endDate = field(values, 'before');
    const from = startDate === dayOf(window.from) ? window.from : queryDate(startDate) ?? '';
    const before = endDate === dayOf(window.before) ? window.before : queryDate(endDate) ?? '';
    const span = Date.parse(before) - Date.parse(from);
    if (!(span > 0 && span <= maxPeriodDays * dayMs)) {
      setError(`請選擇 1 至 ${maxPeriodDays} 天的期間，結束日須晚於起始日。`);
      return;
    }
    setError('');
    const agentId = field(values, 'agent_id').trim();
    apply({
      from, before,
      ...agentFilterQuery(agentId === noAgent ? '' : agentId || undefined),
      currency: field(values, 'currency').toUpperCase() || undefined,
    });
  }
  return <search>
    <form className="overview-query" aria-label="公司概況篩選（UTC）" onSubmit={submit}>
      <TextField label="UTC 起始日" name="from" type="date" min="0001-01-01" max={observedAt && dayOf(observedAt)}
        defaultValue={dayOf(window.from)} required />
      <TextField label="UTC 結束日（不含）" name="before" type="date" min="0001-01-01" max={observedAt && dayOf(observedAt)}
        defaultValue={dayOf(window.before)} required />
      <TextField label="Agent ID" name="agent_id" placeholder="全部 Agent" list={options} {...identifier}
        pattern={`${identifier.pattern}|未指定 Agent`} defaultValue={agent === '' ? noAgent : agent} />
      <datalist id={options}>
        {agents.map(item => <option key={item.agent_id ?? noAgent} value={item.agent_id ?? noAgent} />)}
      </datalist>
      <TextField label="成本幣別" name="currency" placeholder="全部" pattern="[A-Za-z]{3}" maxLength={3} defaultValue={currency} />
      <Button type="submit" variant="primary">套用篩選</Button>
      {reset ? <a className="overview-reset" href={reset}>恢復預設</a> : null}
    </form>
    {error ? <Notice message={error} /> : null}
  </search>;
}

function firstWaitText(tasks: OverviewTasks, unavailable = false) {
  const { p95_ms: p95, sample_count: samples, missing_sample_count: missing } = tasks.first_wait;
  return {
    value: p95 !== null ? duration(p95) : unavailable || missing > 0 ? '未知' : '尚無樣本',
    hasSamples: samples > 0 || missing > 0,
    samples: `${number.format(samples)} 筆有效樣本${missing > 0 ? ` · ${number.format(missing)} 筆缺時間` : ''}`,
  };
}

function Waiting({ tasks }: { tasks: OverviewTasks }) {
  const wait = firstWaitText(tasks);
  return <>
    <span>{wait.value}</span>
    <small>{wait.samples}</small>
  </>;
}

function Rate({ tasks }: { tasks: OverviewTasks }) {
  return <>
    <span>{tasks.success_rate === null ? '尚無完成任務' : rate.format(tasks.success_rate)}</span>
    <small>成功 {number.format(tasks.succeeded)} · 失敗 {number.format(tasks.failed)}</small>
  </>;
}

function Metrics({ current, previous, taskValue, statusValue }: {
  current: OverviewPeriod; previous: OverviewPeriod; taskValue: ReactNode;
  statusValue: (status: keyof typeof taskStatusLabels, count: number) => ReactNode;
}) {
  const now = current.tasks;
  const prior = previous.tasks;
  const known = current.availability.tasks !== 'unavailable';
  const priorKnown = previous.availability.tasks !== 'unavailable';
  const coverage = [current.availability.tasks, previous.availability.tasks].every(state => state === 'available' || state === 'empty');
  function compare(currentValue: number, earlier: number, unit: string) {
    if (!priorKnown) return '前期未知';
    const delta = !coverage ? '涵蓋資料不足' : earlier === 0 ? '無比較基準' : change.format((currentValue - earlier) / earlier);
    return `前期 ${number.format(earlier)} ${unit} · ${delta}`;
  }
  const currentRate = now.success_rate;
  const previousRate = prior.success_rate;
  const rateComparison = !priorKnown ? '前期未知' : previousRate === null ? '前期尚無完成任務'
    : coverage && currentRate !== null
      ? `前期 ${rate.format(previousRate)} · ${signedNumber.format((currentRate - previousRate) * 100)} 個百分點`
      : `前期 ${rate.format(previousRate)}`;
  const wait = firstWaitText(now, current.availability.first_wait === 'unavailable');
  const priorWait = firstWaitText(prior, previous.availability.first_wait === 'unavailable');
  return <dl className="overview-kpis" aria-label="本期指標與等長前期比較">
    <div><dt>任務量（件）</dt><dd>
      <span className="overview-kpi-value" data-text={!known || undefined}>{taskValue}</span>
      <small>{compare(now.task_count, prior.task_count, '件')}</small>
    </dd></div>
    <div><dt>成功率</dt><dd>
      <span className="overview-kpi-value" data-text={!known || currentRate === null || undefined}>
        {!known ? '未知' : currentRate === null ? '尚無完成任務' : rate.format(currentRate)}
      </span>
      {known && now.task_count > 0 ? <>
        <small><span className="overview-count">成功 {statusValue('succeeded', now.succeeded)}</span> · <span className="overview-count">失敗 {statusValue('failed', now.failed)}</span></small>
        <small><span className="overview-count">取消 {statusValue('cancelled', now.cancelled)}</span> · <span className="overview-count">執行中 {statusValue('running', now.running)}</span></small>
        <small><span className="overview-count">排隊 {statusValue('queued', now.queued)}</span> · <span className="overview-count">待補件 {statusValue('waiting_input', now.waiting_input)}</span> · <span className="overview-count">取消中 {statusValue('cancelling', now.cancelling)}</span></small>
      </> : null}
      {known && now.queued > 0 && now.oldest_queued_ms !== null
        ? <small>最久已排隊 {duration(now.oldest_queued_ms)}</small> : null}
      <small>{rateComparison}</small>
    </dd></div>
    <div><dt>活躍 Workspace</dt><dd>
      <span className="overview-kpi-value" data-text={!known || undefined}>{known ? number.format(now.active_workspaces) : '未知'}</span>
      <small>{compare(now.active_workspaces, prior.active_workspaces, '個')}</small>
    </dd></div>
    <div><dt>首次等待 P95</dt><dd>
      <div className="overview-kpi-value" data-text={now.first_wait.p95_ms === null || undefined}>
        {wait.value}
      </div>
      {wait.hasSamples ? <small>{wait.samples}</small> : null}
      <small>前期 {priorWait.value}{priorWait.hasSamples ? ` · ${priorWait.samples}` : null}</small>
    </dd></div>
  </dl>;
}

function Ranking({ rows, value, previous, next }: {
  rows: OverviewReport['by_agent']; value: (tasks: number, agentId: string) => ReactNode;
  previous?: string; next?: string;
}) {
  return <Panel title="Agent 排行" flush>
    {rows.length ? <DataTable caption="依本期任務量排列的 Agent 指標" className="overview-ranking overview-table">
      <thead><tr>
        <th scope="col">Agent</th><th scope="col" className="overview-number" aria-sort="descending">任務（件）</th>
        <th scope="col" className="overview-number">成功率</th><th scope="col" className="overview-number">活躍 Workspace</th>
        <th scope="col" className="overview-number">首次等待 P95</th>
      </tr></thead>
      <tbody>{rows.map(({ agent_id: agentId, tasks }) => <tr key={agentId ?? noAgent}>
        <th scope="row">{agentId ? <code>{agentId}</code> : noAgent}</th>
        <td className="overview-number">{value(tasks.task_count, agentId ?? '')}</td>
        <td className="overview-number"><Rate tasks={tasks} /></td>
        <td className="overview-number">{number.format(tasks.active_workspaces)}</td>
        <td className="overview-number"><Waiting tasks={tasks} /></td>
      </tr>)}</tbody>
    </DataTable> : <EmptyState heading="h3" title="此範圍與期間沒有可列出的 Agent 任務" text="可調整期間或 Agent 篩選。" />}
    {previous || next ? <nav aria-label="Agent 排行分頁" className="ag-panel-body admin-pagination">
      {previous ? <a href={previous}>上一頁</a> : <span />}
      {next ? <a href={next}>下一頁</a> : null}
    </nav> : null}
  </Panel>;
}

function CostBreakdown({ costs, value, caption }: {
  costs: OverviewCost[]; value: (row: OverviewCost) => ReactNode; caption: string;
}) {
  return costs.length ? <DataTable caption={caption} className="overview-costs overview-table">
    <thead><tr>
      <th scope="col">來源／時間依據</th><th scope="col">幣別</th>
      <th scope="col" className="overview-number">明細（筆）</th><th scope="col" className="overview-number">成功任務費</th>
      <th scope="col" className="overview-number">估計模型成本</th><th scope="col" className="overview-number">預留額</th>
      <th scope="col" className="overview-number">輸入／輸出 token</th>
      <th scope="col" className="overview-number">待對帳（筆）</th><th scope="col" className="overview-number">用量缺漏（筆）</th>
    </tr></thead>
    <tbody>{costs.map(row => <tr key={`${row.source}-${row.at_basis}-${row.currency ?? 'unknown'}`}>
      <th scope="row">{sourceLabels[row.source]}<small>{atBasisLabels[row.at_basis]}</small></th>
      <td>{row.currency ?? '未知'}</td>
      <td className="overview-number">{value(row)}</td>
      <td className="overview-number">{row.source === 'task_fee' ? money(row.successful_task_fees_minor, row.currency) : '—'}</td>
      <td className="overview-number">{row.source === 'task_fee' ? '—' : money(row.estimated_cost_micros, row.currency, true)}</td>
      <td className="overview-number">{row.source === 'task_fee' ? '—' : money(row.held_micros, row.currency, true)}</td>
      <td className="overview-number">{row.source === 'task_fee' ? '—' : `${ledgerCount(row.input_tokens)}／${ledgerCount(row.output_tokens)}`}</td>
      <td className="overview-number">{row.source === 'task_fee' ? '—' : number.format(row.unresolved_model_attempts)}</td>
      <td className="overview-number">{row.source === 'task_fee' ? '—' : row.source === 'external'
        ? '未知' : number.format(row.incomplete_usage_attempts)}</td>
    </tr>)}</tbody>
  </DataTable> : <EmptyState heading="h3" title="此期間沒有成本紀錄" />;
}

type OverviewProps = {
  request?: AdminRequest;
  route: AdminRoute; scope: AdminScope; session: AdminSession; resources: EnterpriseResources; onAccessLost: () => void;
};

export function OverviewPage(props: OverviewProps) {
  return <OverviewContent key={JSON.stringify([sessionKey(props.session), props.scope.workspace_id, props.scope.project_id])} {...props} />;
}

function OverviewContent({ request, route, scope, session, resources, onAccessLost }: OverviewProps) {
  const { project_id, workspace_id } = scope;
  const from = queryDate(route.query.get('from') ?? '');
  const before = queryDate(route.query.get('before') ?? '');
  const agent = agentFilter(route.query);
  const currency = route.query.get('currency') || undefined;
  const agentOffset = route.query.get('agent_offset') || undefined;
  const read = useCallback((signal: AbortSignal) => resources.overview!({
    workspace_id, project_id: workspace_id ? project_id : undefined, from, before, agent_id: agent, currency, agent_offset: agentOffset,
  }, signal), [resources, workspace_id, project_id, from, before, agent, currency, agentOffset]);
  const result = useAdminRead(read, undefined, Boolean(resources.overview));
  const failure = result.failure;
  const unavailable = !resources.overview || failure instanceof AdminError &&
    (failure.status === 404 && !failure.code && !workspace_id || failure.status === 501);
  const denied = useAccessRecovery(unavailable ? undefined : failure, onAccessLost);
  const report = result.data;
  const requestedFocus = route.query.get('focus');
  const [defaultPeriod] = useState(recentWindow);
  const [refresh, setRefresh] = useState(0);
  const [dailyOpen, setDailyOpen] = useState(() => Boolean(requestedFocus?.startsWith('overview-day-')));
  const [previousCostsOpen, setPreviousCostsOpen] = useState(() => Boolean(requestedFocus?.startsWith('overview-cost-previous-')));
  const focused = useRef(false);
  useEffect(() => {
    if (!report || focused.current || !requestedFocus?.startsWith('overview-')) return;
    const link = document.getElementById(requestedFocus);
    if (link?.closest('.company-overview')) link.focus();
    focused.current = true;
  }, [report, requestedFocus]);

  if (denied) return null;
  const reset = from || before || agent !== undefined || currency || agentOffset
    ? adminHref('overview', { query: scopedQuery(scope) }) : undefined;
  const filterPeriod = {
    from: report?.current.from ?? from ?? defaultPeriod.from,
    before: report?.current.before ?? before ?? defaultPeriod.before,
  };
  const back = adminHref('overview', { query: {
    ...scopedQuery(scope), ...filterPeriod, ...agentFilterQuery(agent), currency, agent_offset: agentOffset,
  } });
  const heading = <>
    <PageHeader title={project_id ? '專案統計' : workspace_id ? 'Workspace 統計' : '公司概況'}
      actions={<Button onClick={() => {
        setRefresh(value => value + 1);
        if (!result.loading && resources.overview) result.reload();
      }}>重新整理</Button>} />
    {request ? <>
      <OverviewServices request={request} session={session} scope={scope} refresh={refresh} />
      <OverviewInbox key={JSON.stringify([filterPeriod.from, filterPeriod.before])}
        request={request} session={session} scope={scope} period={filterPeriod}
        refresh={refresh} back={back} onAccessLost={onAccessLost} />
    </> : null}
  </>;
  if (unavailable) return <div className="company-overview">{heading}
    <EmptyState title="此 Gateway 尚未提供營運統計" />
  </div>;
  const queryForm = <Filters key={JSON.stringify([dayOf(filterPeriod.from), dayOf(filterPeriod.before), agent, currency])}
    window={filterPeriod} agent={agent} currency={currency} agents={report?.by_agent ?? []} reset={reset} observedAt={report?.observed_at}
    apply={values => { window.location.hash = adminHref('overview', { query: { ...scopedQuery(scope), ...values } }); }} />;
  if (!report) return <div className="company-overview">
    {heading}{queryForm}<ReadFeedback resource={result} label="公司概況" />
  </div>;

  const { current, previous } = report;
  const currentQuery = { ...scopedQuery(scope), from: current.from, before: current.before, ...agentFilterQuery(agent), currency };
  const origin = { ...currentQuery, agent_offset: agentOffset };
  const overviewHref = (focus: string) => adminHref('overview', { query: { ...origin, focus } });
  const canOpenTasks = hasScopedAction(session, scope, 'statistics.read') && Boolean(resources.tasks);

  function taskHref(id: string, { from, before }: OverviewWindow, agentId = agent, status?: string) {
    return canOpenTasks ? adminHref('tasks', { query: {
      ...scopedQuery(scope), from, before, ...agentFilterQuery(agentId), view: 'statistics', status, return_to: overviewHref(id),
    } }) : undefined;
  }
  function costHref(id: string, { from, before }: OverviewWindow, filters: Record<string, string | undefined>) {
    return resources.costs && hasScopedAction(session, scope, 'cost.read') ? adminHref('costs', { query: {
      ...scopedQuery(scope), from, before, ...agentFilterQuery(agent), ...filters, return_to: overviewHref(id),
    } }) : undefined;
  }
  function taskValue(id: string, tasks: number | null, context: string, window: OverviewWindow, agentId = agent) {
    if (tasks === null) return '未知';
    const value = number.format(tasks);
    return <DrillValue id={id} href={tasks > 0 ? taskHref(id, window, agentId) : undefined}
      label={`檢視 ${context} 的 ${value} 件任務`}>{value}</DrillValue>;
  }
  function costValue(row: OverviewCost, window: OverviewWindow, prefix: string) {
    const id = `overview-cost-${prefix}-${row.source}-${row.at_basis}-${row.currency ?? 'unknown'}`;
    const count = number.format(row.entry_count);
    return <DrillValue id={id} href={row.entry_count > 0 ? costHref(id, window, {
      currency: row.currency ?? 'unknown', source: row.source, at_basis: row.at_basis,
    }) : undefined} label={`檢視 ${count} 筆${sourceLabels[row.source]}明細（${row.currency ?? '幣別未知'}，${atBasisLabels[row.at_basis]}）`}>
      {count}
    </DrillValue>;
  }

  const knownTasks = current.availability.tasks !== 'unavailable';
  const noDailyActivity = knownTasks && report.by_day.every(day => day.task_count === 0);
  const budgets = report.budgets.filter(budget => {
    const budgetScope = { workspace_id: budget.workspace_id ?? scope.workspace_id, project_id: budget.project_id };
    return budgetScope.workspace_id && workbenchAction(session, 'cost.read', budgetScope);
  });
  const pageHref = (position: number) => adminHref('overview', {
    query: { ...currentQuery, agent_offset: position ? String(position) : undefined },
  });
  return <div className="company-overview">
    {heading}
    <details className="overview-filters" open={Boolean(workspace_id || reset)}>
      <summary>
        <strong>統計篩選</strong>
        <span>{windowLabel(current)}（UTC，不含結束日）</span>
        {agent !== undefined ? <span>{agent || noAgent}</span> : null}
        {currency ? <span>{currency}</span> : null}
      </summary>
      {queryForm}
      <div className="overview-context">
        <span>範圍 {workspace_id ? <><code>{workspace_id}</code>
          {project_id ? <>／<code>{project_id}</code></> : null}</> : '全部已授權範圍'}</span>
        <span>等長前期 {windowLabel(previous)}（UTC）</span>
        <span>更新時間 <time dateTime={report.observed_at}>{utcTime.format(new Date(report.observed_at))}</time> UTC</span>
      </div>
    </details>
    <ReadFeedback resource={result} label="公司概況" />
    {result.error ? <p className="ag-hint">目前顯示上次成功取得的同範圍資料。</p> : null}
    <Metrics current={current} previous={previous} taskValue={taskValue('overview-task-total',
      knownTasks ? current.tasks.task_count : null, '本期', current)} statusValue={(status, count) => {
        const id = `overview-status-${status}`;
        return <DrillValue id={id} href={count ? taskHref(id, current, agent, status) : undefined}
          label={`檢視 ${number.format(count)} 件${taskStatusLabels[status]}任務`}>{number.format(count)}</DrillValue>;
      }} />
    {current.availability.tasks === 'partial' ? <p className="overview-availability">任務統計僅涵蓋已取得的資料。</p> : null}
    {current.availability.tasks === 'empty' && !current.tasks.task_count && !current.costs.length ? <p className="ag-hint">
      這段期間沒有任務。可調整篩選。
      {workbenchAction(session, 'provider.settings.write') && workbenchAction(session, 'provider.read') && !workspace_id
        ? <a href={adminHref('providers', { query: { create: '1' } })}>接入推論服務</a> : null}
      {workbenchAction(session, 'project.write', scope) && !project_id
        ? <a href={adminHref('projects', { query: scopedQuery(scope) })}>前往專案管理</a> : null}
    </p> : null}
    <OverviewLayout actor={session.actor} blocks={{
      trend: report.available_groupings.includes('day') ? <div className="overview-trend-row" data-empty={noDailyActivity || undefined}>
        <OverviewTrend days={knownTasks ? report.by_day : report.by_day.map(day => ({ ...day, task_count: null }))}
          open={dailyOpen} onToggle={setDailyOpen} count={day => taskValue(`overview-day-${day.day}`, day.task_count, day.day, day)} />
      </div> : null,
      ranking: report.available_groupings.includes('agent') ? <Ranking rows={report.by_agent}
        value={(count, agentId) => taskValue(`overview-agent-${agentId}`, count, agentId || noAgent, current, agentId)}
        previous={Number(agentOffset) > 0 ? pageHref(Math.max(0, Number(agentOffset) - agentPageSize)) : undefined}
        next={report.next_agent_offset === undefined ? undefined : pageHref(report.next_agent_offset)} /> : null,
      costs: <Panel title="成本來源與用量">
        <p className="overview-section-note">各來源按帳本時間依據與幣別分列。金額以最小貨幣單位呈現。</p>
        {current.availability.costs === 'partial' ? <p className="overview-availability">本期帳務含待對帳或缺漏的紀錄。</p> : null}
        {current.availability.costs === 'unavailable' ? <p>本期成本未取得。</p> : <CostBreakdown costs={current.costs} caption="本期成本來源、時間依據與幣別"
          value={row => costValue(row, current, 'current')} />}
        {previous.availability.costs === 'unavailable' ? <p>前期成本未取得。</p> : previous.costs.length ? <details className="overview-daily" open={previousCostsOpen}
          onToggle={event => setPreviousCostsOpen(event.currentTarget.open)}>
          <summary>檢視等長前期成本</summary>
          {previous.availability.costs === 'partial' ? <p className="overview-availability">前期帳務含待對帳或缺漏的紀錄。</p> : null}
          <CostBreakdown costs={previous.costs} caption="等長前期成本來源、時間依據與幣別"
            value={row => costValue(row, previous, 'previous')} />
        </details> : null}
      </Panel>,
      budgets: budgets.length ? <div className="overview-budget">
        <p className="overview-section-note">預算金額使用各 Project 的目前預算週期。</p>
        <BudgetAlerts budgets={budgets} />
      </div> : null,
    }} />
  </div>;
}
