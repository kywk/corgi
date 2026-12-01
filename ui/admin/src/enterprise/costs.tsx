import { useCallback } from 'react';
import { Button, DataTable, EmptyState, StatusBadge } from '@agent-gateway/ui';
import type { BadgeTone } from '@agent-gateway/ui';
import type { AdminScope } from '../api';
import { DateTime, field, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { SectionNav } from '../section-nav';
import { adminHref, scopeQuery } from '../routes';
import type { AdminRoute } from '../routes';
import type { CostBudgetAlert, CostEntry, CostQuery, CostReport, CostTotals } from './model';
import { agentFilter, agentFilterQuery, OverviewDrilldownHeader, overviewReturn, utcBoundary } from './overview-links';
import { useAccessRecovery } from './scoped-client';

const numbers = new Intl.NumberFormat('zh-TW');
const microsPerMinor = 1_000_000n;

export function count(value: string | null) {
  return value === null ? '未知' : numbers.format(BigInt(value));
}

export function money(value: string | null, currency: string | null, micros = false) {
  if (value === null || currency === null) return '未知';
  if (!micros) return `${currency} ${count(value)}`;
  const amount = BigInt(value);
  const fraction = (amount % microsPerMinor).toString().padStart(6, '0').replace(/0+$/, '');
  return `${currency} ${numbers.format(amount / microsPerMinor)}${fraction ? `.${fraction}` : ''}`;
}

const dates = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'medium', timeZone: 'UTC' });
export function period(start: string, end: string) {
  return `${dates.format(new Date(start))} 至 ${dates.format(new Date(end))}`;
}

export const budgetLabels: Record<CostBudgetAlert['status'], [string, BadgeTone]> = {
  normal: ['正常', 'success'],
  warning: ['達警示門檻', 'active'],
  shadow_limit_reached: ['影子模式已達上限', 'active'],
  hard_limit_reached: ['已達硬上限', 'danger'],
};
export const sourceLabels: Record<CostEntry['source'], string> = {
  task_fee: '成功任務費', managed_model: '受管模型', legacy_model: '歷史模型收據', external: '外部出口',
};
export const atBasisLabels: Record<CostEntry['at_basis'], string> = {
  charged: '收費時間', reserved: '預留時間', attempt_claimed: '領取時間（參考）', task_created: '建立時間（參考）',
};
const reasonLabels: Record<string, string> = {
  usage_unreported: '供應商未回報完整 token',
  outcome_unknown: '可能已送出，結果待確認',
  usage_invalid: '供應商回報的 token 格式或範圍無效',
  usage_out_of_bounds: '實測 token 超過預留上界',
  price_unavailable: '無可套用的價目快照',
  legacy_receipt: '歷史收據缺少用量與價目',
  external_usage_unobservable: '宿主出口用量未知',
};
const outcomeLabels: Record<string, string> = { succeeded: '模型呼叫成功', failed: '模型呼叫失敗' };
const stateLabels: Record<CostEntry['state'], [string, BadgeTone]> = {
  reserved: ['已預留', 'active'],
  started: ['送出許可已核發', 'active'],
  pending: ['待對帳', 'active'],
  settled: ['已確認', 'success'],
  released: ['未送出，已釋放', 'neutral'],
  unknown: ['未知', 'neutral'],
};

export function BudgetAlerts({ budgets }: { budgets: CostBudgetAlert[] }) {
  return <Panel title="目前 Project 預算" flush>
    <DataTable caption="目前 Project 預算與警示" className="enterprise-budget-table">
      <thead><tr>
        {['Project／幣別', '週期（UTC）', '模式與警示', '估計成本', '預留', '警示門檻／上限'].map(label =>
          <th key={label} scope="col">{label}</th>)}
      </tr></thead>
      <tbody>{budgets.map(budget => {
        const [label, tone] = budgetLabels[budget.status];
        return <tr key={`${budget.project_id}/${budget.currency}`}>
          <th scope="row">{budget.project_id}<small className="admin-subline">{budget.currency}</small></th>
          <td>{period(budget.period_start, budget.period_end)}</td>
          <td><StatusBadge tone={tone}>{label}</StatusBadge>
            <small className="admin-subline">{budget.mode === 'hard' ? '硬上限' : '影子模式'}</small></td>
          <td>{money(budget.estimated_cost_micros, budget.currency, true)}</td>
          <td>{money(budget.held_micros, budget.currency, true)}</td>
          <td>{money(budget.warning_micros, budget.currency, true)}／{money(budget.limit_micros, budget.currency, true)}</td>
        </tr>;
      })}</tbody>
    </DataTable>
  </Panel>;
}

function CostSummary({ totals }: { totals: CostTotals[] }) {
  return <Panel title="期間彙總" flush>
    <DataTable caption="期間成本與用量彙總">
      <thead><tr>
        {['幣別', '成功任務費', '已回報輸入／輸出 token', '估計供應商成本', '待對帳／用量缺漏', '外部出口'].map(label =>
          <th key={label} scope="col">{label}</th>)}
      </tr></thead>
      <tbody>{totals.map(total => <tr key={total.currency ?? ''}>
        <th scope="row">{total.currency ?? '無幣別資料'}</th>
        <td>{total.successful_task_fees_minor === null ? '—' : money(total.successful_task_fees_minor, total.currency)}</td>
        <td>{count(total.input_tokens)}／{count(total.output_tokens)}</td>
        <td>{money(total.estimated_cost_micros, total.currency, true)}</td>
        <td>{numbers.format(total.unresolved_model_attempts)}／{numbers.format(total.incomplete_usage_attempts)} 筆</td>
        <td>{numbers.format(total.external_attempts)} 筆{total.external_attempts > 0 ? ' · 用量未知' : ''}</td>
      </tr>)}</tbody>
    </DataTable>
  </Panel>;
}

function CostDetails({ entries }: { entries: CostEntry[] }) {
  return <DataTable caption="逐筆成本明細" className="enterprise-cost-details">
    <thead><tr>
      {['任務與範圍', '來源與時間', '帳務狀態', '成功任務費', '輸入／輸出 token', '估計供應商成本', '預留'].map(label =>
        <th key={label} scope="col">{label}</th>)}
    </tr></thead>
    <tbody>{entries.map(row => {
      const [label, tone] = stateLabels[row.state];
      const usageApplies = row.source !== 'task_fee' && row.state !== 'released';
      const taskScope = { project_id: row.project_id, workspace_id: row.workspace_id };
      return <tr key={JSON.stringify([row.task_id, row.source, row.attempt_id, row.request_id, row.route_attempt])}>
        <th scope="row">
          <a href={adminHref('tasks', { id: row.task_id, query: taskScope })} className="admin-row-link">{row.task_id}</a>
          <small className="admin-subline">{row.project_id} / {row.workspace_id}{row.agent_id ? ` · ${row.agent_id}` : ''}</small>
        </th>
        <td>
          <strong>{sourceLabels[row.source]}</strong>
          <small className="admin-subline"><DateTime value={row.at} />
            {row.at_basis ? ` · ${atBasisLabels[row.at_basis]}` : null}</small>
          {row.attempt_id ? <small className="admin-subline">{row.attempt_id}</small> : null}
          {row.request_id ? <small className="admin-subline">{row.request_id}
            {row.route_attempt ? ` · 第 ${row.route_attempt} 次 ${row.route_key}` : ''}</small> : null}
          {row.model_route ? <small className="admin-subline">{row.model_route}{row.model_id ? ` · ${row.model_id} v${row.model_version ?? '?'}` : ''}</small> : null}
        </td>
        <td><StatusBadge tone={tone}>{label}</StatusBadge>
          {row.source !== 'task_fee' && row.outcome && outcomeLabels[row.outcome]
            ? <small className="admin-subline">{outcomeLabels[row.outcome]}</small> : null}
          {reasonLabels[row.reason_code] ? <small className="admin-subline">{reasonLabels[row.reason_code]}</small> : null}
          {row.price_version ? <small className="admin-subline">價目 v{row.price_version} · <DateTime value={row.price_effective_at} /></small> : null}
          {row.period_start && row.period_end ? <small className="admin-subline">{period(row.period_start, row.period_end)}（UTC）</small> : null}
        </td>
        <td>{row.source === 'task_fee' ? <>{money(row.task_fee_minor, row.currency)}
          {row.agent_revision ? <small className="admin-subline">Agent v{row.agent_revision}</small> : null}</> : '—'}</td>
        <td>{usageApplies ? `${count(row.input_tokens)}／${count(row.output_tokens)}` : '—'}</td>
        <td>{usageApplies ? money(row.estimated_cost_micros, row.currency, true) : '—'}</td>
        <td>{row.held_micros === null ? '—' : money(row.held_micros, row.currency, true)}</td>
      </tr>;
    })}</tbody>
  </DataTable>;
}

export function queryDate(date: string) {
  return date.length === 10 ? `${date}T00:00:00Z` : date || undefined;
}

export function CostPage({ read, route, scope, onAccessLost }: {
  read: (query: CostQuery, signal: AbortSignal) => Promise<CostReport>;
  route: AdminRoute;
  scope: AdminScope;
  onAccessLost: () => void;
}) {
  const { project_id, workspace_id } = scope;
  const currency = route.query.get('currency') ?? '';
  const from = route.query.get('from') ?? '';
  const before = route.query.get('before') ?? '';
  const offset = route.query.get('offset') ?? '';
  const windowEnd = route.query.get('window_end') ?? '';
  const agentId = agentFilter(route.query);
  const source = route.query.get('source') as CostQuery['source'] | null;
  const atBasis = route.query.get('at_basis') as CostQuery['at_basis'] | null;
  const returnTo = overviewReturn(route.query);
  const all = route.query.has('all') ? '1' : undefined;
  const description = '金額以各幣別的最小貨幣單位呈現。供應商成本依預留時的價目估算。';
  const budgets = route.query.get('view') === 'budgets';
  const shared = { ...scopeQuery(scope), all, view: budgets ? 'budgets' : undefined, ...agentFilterQuery(agentId), source: source ?? undefined,
    at_basis: atBasis ?? undefined, return_to: returnTo };
  const readReport = useCallback((signal: AbortSignal) => read({
    project_id, workspace_id, agent_id: agentId, currency: currency || undefined, from: queryDate(from),
    before: queryDate(windowEnd || before), source: source ?? undefined, at_basis: atBasis ?? undefined, offset: offset || undefined,
  }, signal), [read, project_id, workspace_id, agentId, currency, from, before, source, atBasis, offset, windowEnd]);
  const result = useAdminRead(readReport);
  const denied = useAccessRecovery(result.failure, onAccessLost);
  const report = result.data;
  const page = (position: number) => adminHref('costs', {
    query: { ...shared, currency, from, before, offset: String(position), window_end: report?.before },
  });
  if (denied) return null;
  return <>
    <OverviewDrilldownHeader returnTo={returnTo} title="成本與預算" description={description} />
    <SectionNav label="成本與預算分頁" items={[
      { label: '成本明細', icon: 'costs', current: !budgets,
        href: adminHref('costs', { query: { ...shared, currency, from, before, view: undefined } }) },
      { label: 'Project 預算', icon: 'shield', current: budgets,
        href: adminHref('costs', { query: { ...shared, currency, from, before, view: 'budgets' } }) },
    ]} />
    <Panel title={budgets ? '預算查詢' : '查詢期間'} actions={<Button compact disabled={result.loading} onClick={result.reload}>重新整理</Button>}>
      {returnTo ? <p className="ag-hint">{description}</p> : null}
      <form className="admin-pool-lookup enterprise-filters" key={JSON.stringify([currency, from, before])}
        onSubmit={event => {
          event.preventDefault();
          const values = new FormData(event.currentTarget);
          window.location.hash = adminHref('costs', { query: {
            ...shared, currency: currency === 'unknown' ? currency : field(values, 'currency').toUpperCase(),
            from: budgets ? from : field(values, 'from'), before: budgets ? before : field(values, 'before'),
          } });
        }}>
        {!budgets ? <>
          <TextField label="起始日（UTC）" type="date" name="from" defaultValue={from.slice(0, 10)} />
          <TextField label="結束日（UTC，不含）" type="date" name="before" defaultValue={before.slice(0, 10)} />
        </> : null}
        {currency === 'unknown' ? <p>幣別未記錄</p>
          : <TextField label="幣別" name="currency" placeholder="全部" pattern="[A-Za-z]{3}" maxLength={3} defaultValue={currency} />}
        <Button type="submit">查詢</Button>
      </form>
      {!budgets && (agentId !== undefined || source || atBasis) ? <p className="ag-hint">
        {[agentId !== undefined ? `Agent ${agentId || '未指定'}` : null, source && Object.hasOwn(sourceLabels, source) && sourceLabels[source],
          atBasis && Object.hasOwn(atBasisLabels, atBasis) && atBasisLabels[atBasis]].filter(Boolean).join(' · ')}
      </p> : null}
      {!budgets && report ? <p className="ag-hint">資料期間 {utcBoundary(report.from)} 至 {utcBoundary(report.before)}（UTC，含起點、至終點前）</p> : null}
      <ReadFeedback resource={result} label="成本與預算" />
    </Panel>
    {budgets && report ? (report.budgets.length ? <BudgetAlerts budgets={report.budgets} />
      : <Panel title="目前 Project 預算"><EmptyState heading="h3" title="此範圍沒有符合的預算" /></Panel>) : null}
    {!budgets && report?.totals.length ? <CostSummary totals={report.totals} /> : null}
    {!budgets && report ? <Panel title="逐筆明細" flush={report.entries.length > 0}>
      {report.entries.length ? <CostDetails entries={report.entries} /> : <EmptyState heading="h3" title="此範圍及期間沒有成本紀錄" />}
      {Number(offset) > 0 || report.next_offset !== undefined ? <nav className="admin-pagination ag-panel-body" aria-label="成本明細分頁">
        {Number(offset) > 0 ? <a href={page(Math.max(0, Number(offset) - 50))}>上一頁</a> : <span />}
        {report.next_offset !== undefined ? <a href={page(report.next_offset)}>下一頁</a> : null}
      </nav> : null}
    </Panel> : null}
  </>;
}
