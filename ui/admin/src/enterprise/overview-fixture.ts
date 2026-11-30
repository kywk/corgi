import example from '../../../../contracts/fixtures/admin-workbench/statistics.json';
import { AdminError } from '../api';
import type { AdminScope, GatewayTask, TaskPageQuery } from '../api';
import type { CostEntry, CostQuery, CostReport, CostTotals } from './model';
import type { OverviewCost, OverviewPeriod, OverviewQuery, OverviewReport, OverviewTasks, OverviewWindow } from './overview-model';

const fixture = example as OverviewReport;
const observedAt = Date.parse(fixture.observed_at);
const start = Date.parse(fixture.current.from);
const end = Date.parse(fixture.current.before);
const previous = Date.parse(fixture.previous.from);
const hour = 3_600_000;
const day = 24 * hour;
const iso = (time: number) => new Date(time).toISOString().replace('.000Z', 'Z');
export const overviewObservedAt = fixture.observed_at;

export const overviewWorkspaces = [
  { project_id: 'alpha', workspace_id: 'qa', name: 'QA' },
  { project_id: 'alpha', workspace_id: 'ops', name: 'Ops' },
  { project_id: 'beta', workspace_id: 'qa', name: 'QA' },
  { project_id: 'beta', workspace_id: 'ops', name: 'Ops' },
];

type SeedTask = GatewayTask & { firstWait?: number | null };
function task(task_id: string, project_id: string, workspace_id: string, agent_id: string | undefined,
  status: GatewayTask['status'], time: number, firstWait?: number | null): SeedTask {
  const created_at = iso(time);
  return {
    task_id, project_id, workspace_id, agent_id, status, firstWait, created_at, updated_at: created_at,
    user_id: '', capability: 'work', policy_version: 1,
    reason_code: status === 'queued' ? 'capacity_exhausted' : status === 'failed' ? 'execution_failed' : undefined,
  };
}

// Match the task and ledger records behind W4's checked statistics response.
const review = task('review-succeeded', 'alpha', 'qa', 'review', 'succeeded', start, 1000);
const failed = task('review-failed', 'beta', 'qa', 'review', 'failed', start + 6 * hour, 3000);
const written = task('writer-succeeded', 'alpha', 'qa', 'writer', 'succeeded', start + 36 * hour, 2000);
const external = task('writer-cancelling', 'alpha', 'ops', 'writer', 'cancelling', start + 37 * hour, 4000);
const legacy = task('legacy-succeeded', 'alpha', 'qa', undefined, 'succeeded', start + 20 * hour, null);
const older = task('older-succeeded', 'alpha', 'qa', 'review', 'succeeded', previous - 1000);
const boundary = task('boundary-succeeded', 'alpha', 'qa', 'review', 'succeeded', end);
export const overviewTasks = [
  review, failed, written, external, legacy, older, boundary,
  task('review-cancelled', 'alpha', 'qa', 'review', 'cancelled', start + day),
  task('review-queued', 'alpha', 'qa', 'review', 'queued', start + 30 * hour),
  task('previous-cancelled', 'alpha', 'ops', 'writer', 'cancelled', start - 1000),
];

function entry({ task_id, project_id, workspace_id, agent_id }: SeedTask, source: CostEntry['source'],
  at_basis: CostEntry['at_basis'], at: number, fields: Partial<CostEntry>): CostEntry {
  return {
    task_id, project_id, workspace_id, agent_id, source, at_basis, at: iso(at), state: 'unknown', reason_code: '',
    currency: null, task_fee_minor: null, input_tokens: null, output_tokens: null, estimated_cost_micros: null, held_micros: null,
    ...fields,
  };
}

function fee(task: SeedTask, at: number, currency: string, task_fee_minor: string) {
  return entry(task, 'task_fee', 'charged', at, { currency, task_fee_minor, state: 'settled' });
}

const reservedAt = start + 6 * hour + 4000;
const managed = { currency: 'USD', attempt_id: 'review-failed-attempt-1', request_id: 'usage' };
const entries: CostEntry[] = [
  fee(review, start, 'USD', '125'), fee(written, start + 36 * hour + 60_000, 'EUR', '250'),
  fee(older, previous, 'USD', '50'), fee(boundary, end, 'USD', '500'),
  entry(failed, 'managed_model', 'reserved', reservedAt, {
    ...managed, route_attempt: 1, route_key: 'primary', state: 'pending', reason_code: 'usage_unreported',
    input_tokens: '4', held_micros: '100',
  }),
  entry(failed, 'managed_model', 'reserved', reservedAt, {
    ...managed, route_attempt: 2, route_key: 'fallback', state: 'settled', input_tokens: '2', output_tokens: '1', estimated_cost_micros: '60',
  }),
  entry(legacy, 'legacy_model', 'task_created', start + 20 * hour, {
    attempt_id: 'legacy-succeeded-attempt-1', request_id: 'legacy', reason_code: 'legacy_receipt',
  }),
  entry(external, 'external', 'attempt_claimed', start + 37 * hour + 4000, {
    attempt_id: 'writer-cancelling-attempt-1', reason_code: 'external_usage_unobservable',
  }),
];

function matchesScope(record: AdminScope, scope: AdminScope) {
  return (!scope.project_id || record.project_id === scope.project_id) &&
    (!scope.workspace_id || record.workspace_id === scope.workspace_id);
}

export function inFixtureTaskFilter(task: GatewayTask, { agentId, from, before }: Pick<TaskPageQuery, 'agentId' | 'from' | 'before'>) {
  const time = Date.parse(task.created_at);
  return (agentId === undefined || (task.agent_id ?? '') === agentId) &&
    (!from || time >= Date.parse(from)) && (!before || time < Date.parse(before));
}

function inWindow(at: string, { from, before }: OverviewWindow) {
  const time = Date.parse(at);
  return time >= Date.parse(from) && time < Date.parse(before);
}

function groupBy<T, Key>(items: T[], keyOf: (item: T) => Key) {
  const groups = new Map<Key, T[]>();
  for (const item of items) {
    const key = keyOf(item);
    const group = groups.get(key);
    if (group) group.push(item);
    else groups.set(key, [item]);
  }
  return groups;
}

function compareKeys(a: string | null, b: string | null) {
  if (a === b) return 0;
  if (a === null) return 1;
  if (b === null) return -1;
  return a < b ? -1 : 1;
}

function summarizeTasks(tasks: SeedTask[]): OverviewTasks {
  const count = (status: GatewayTask['status']) => tasks.filter(task => task.status === status).length;
  const succeeded = count('succeeded');
  const failed = count('failed');
  const waits = tasks.flatMap(task => typeof task.firstWait === 'number' ? [task.firstWait] : []).sort((a, b) => a - b);
  const queuedSince = tasks.filter(task => task.status === 'queued').map(task => Date.parse(task.updated_at));
  return {
    task_count: tasks.length, succeeded, failed, success_rate: succeeded + failed ? succeeded / (succeeded + failed) : null,
    cancelled: count('cancelled'), running: count('running'), queued: queuedSince.length,
    waiting_input: count('waiting_input'), cancelling: count('cancelling'),
    active_workspaces: new Set(tasks.map(task => JSON.stringify([task.project_id, task.workspace_id]))).size,
    first_wait: {
      p95_ms: waits[Math.ceil(waits.length * 0.95) - 1] ?? null,
      sample_count: waits.length, missing_sample_count: tasks.filter(task => task.firstWait === null).length,
    },
    oldest_queued_ms: queuedSince.length ? observedAt - Math.min(...queuedSince) : null,
  };
}

function sum(values: (string | null)[]) {
  const known = values.filter(value => value !== null);
  return known.length ? String(known.reduce((total, value) => total + BigInt(value), 0n)) : null;
}

function summarizeCosts(rows: CostEntry[]): CostTotals {
  return {
    currency: rows[0].currency,
    successful_task_fees_minor: sum(rows.map(row => row.task_fee_minor)),
    input_tokens: sum(rows.map(row => row.input_tokens)), output_tokens: sum(rows.map(row => row.output_tokens)),
    estimated_cost_micros: sum(rows.map(row => row.estimated_cost_micros)), held_micros: sum(rows.map(row => row.held_micros)),
    unresolved_model_attempts: rows.filter(row => ['reserved', 'started', 'pending'].includes(row.state)).length,
    incomplete_usage_attempts: rows.filter(row => (row.source === 'managed_model' || row.source === 'legacy_model') &&
      row.state !== 'released' && (row.input_tokens === null || row.output_tokens === null)).length,
    external_attempts: rows.filter(row => row.source === 'external').length,
  };
}

type ScopeAccess = (target: AdminScope) => boolean;

function ledger(query: CostQuery, window: OverviewWindow, allowed: ScopeAccess) {
  return entries.filter(row => allowed(row) && matchesScope(row, query) && inWindow(row.at, window) &&
    (query.agent_id === undefined || (row.agent_id ?? '') === query.agent_id) &&
    (!query.currency || (row.currency ?? 'unknown') === query.currency) &&
    (!query.source || row.source === query.source) && (!query.at_basis || row.at_basis === query.at_basis));
}

function budgets(query: CostQuery, allowed: ScopeAccess) {
  if (query.workspace_id) return [];
  return fixture.budgets.filter(budget => matchesScope(budget, query) && allowed({ project_id: budget.project_id }) &&
    (!query.currency || budget.currency === query.currency));
}

function period(tasks: SeedTask[], query: OverviewQuery, window: OverviewWindow, allowed: ScopeAccess): OverviewPeriod {
  const totals = summarizeTasks(tasks);
  const costs: OverviewCost[] = [...groupBy(ledger(query, window, allowed),
    row => JSON.stringify([row.currency, row.source, row.at_basis])).values()].map(rows => ({
    ...summarizeCosts(rows), source: rows[0].source, at_basis: rows[0].at_basis, entry_count: rows.length,
  })).sort((a, b) => compareKeys(a.currency, b.currency) || compareKeys(a.source, b.source) || compareKeys(a.at_basis, b.at_basis));
  const { sample_count: samples, missing_sample_count: missing } = totals.first_wait;
  return {
    ...window, tasks: totals, costs,
    availability: {
      tasks: tasks.length ? 'available' : 'empty',
      first_wait: missing ? samples ? 'partial' : 'unavailable' : samples ? 'available' : 'empty',
      costs: !costs.length ? 'empty' : costs.some(row => row.currency === null ||
        row.unresolved_model_attempts || row.incomplete_usage_attempts) ? 'partial' : 'available',
    },
  };
}

export function readOverviewFixture(query: OverviewQuery, allowed: ScopeAccess): OverviewReport {
  const stop = query.before ? Date.parse(query.before) : Math.floor(observedAt / day) * day;
  const begin = query.from ? Date.parse(query.from) : stop - 7 * day;
  const span = stop - begin;
  const offset = Number(query.agent_offset ?? 0);
  if (Boolean(query.from) !== Boolean(query.before) || !(span > 0 && span <= 90 * day) || stop > observedAt ||
    !Number.isInteger(offset) || offset < 0 || offset > 1_000_000_000 ||
    query.currency && !/^[A-Z]{3}$/.test(query.currency)) throw new AdminError(400, 'invalid_request');
  const scope = { project_id: query.project_id, workspace_id: query.workspace_id };
  const currentWindow = { from: iso(begin), before: iso(stop) };
  const previousWindow = { from: iso(begin - span), before: currentWindow.from };
  const tasks = overviewTasks.filter(task => allowed(task) && matchesScope(task, scope) &&
    inFixtureTaskFilter(task, { agentId: query.agent_id }));
  const current = tasks.filter(task => inWindow(task.created_at, currentWindow));
  const buckets = groupBy(current, task => task.created_at.slice(0, 10));
  const byDay: OverviewReport['by_day'] = [];
  for (let date = Math.floor(begin / day) * day; date < stop; date += day) {
    const key = iso(date).slice(0, 10);
    byDay.push({ day: key, from: iso(Math.max(begin, date)), before: iso(Math.min(stop, date + day)),
      task_count: buckets.get(key)?.length ?? 0 });
  }
  const agents = [...groupBy(current, task => task.agent_id ?? null)].map(([agent_id, group]) => ({
    agent_id, tasks: summarizeTasks(group),
  })).sort((a, b) => b.tasks.task_count - a.tasks.task_count || compareKeys(a.agent_id, b.agent_id));
  return {
    scope, agent_id: query.agent_id, currency: query.currency, time_zone: 'UTC', observed_at: fixture.observed_at,
    available_groupings: fixture.available_groupings, by_day: byDay, by_agent: agents.slice(offset, offset + 50),
    next_agent_offset: agents.length > offset + 50 ? offset + 50 : undefined,
    current: period(current, query, currentWindow, allowed),
    previous: period(tasks.filter(task => inWindow(task.created_at, previousWindow)), query, previousWindow, allowed),
    budgets: budgets(query, allowed),
  };
}

export function readOverviewCostFixture(query: CostQuery, allowed: ScopeAccess): CostReport {
  const window = { from: query.from ?? fixture.observed_at.slice(0, 7) + '-01T00:00:00Z', before: query.before ?? fixture.observed_at };
  const offset = Number(query.offset ?? 0);
  if (!(Date.parse(window.from) < Date.parse(window.before)) || !Number.isInteger(offset) || offset < 0) {
    throw new AdminError(400, 'invalid_request');
  }
  const rows = ledger(query, window, allowed).sort((a, b) => b.at.localeCompare(a.at) || a.task_id.localeCompare(b.task_id) ||
    a.source.localeCompare(b.source) || (a.route_attempt ?? 0) - (b.route_attempt ?? 0));
  return {
    ...window, entries: rows.slice(offset, offset + 50),
    totals: [...groupBy(rows, row => row.currency).values()].map(summarizeCosts)
      .sort((a, b) => compareKeys(a.currency, b.currency)),
    budgets: budgets(query, allowed), next_offset: rows.length > offset + 50 ? offset + 50 : undefined,
  };
}
