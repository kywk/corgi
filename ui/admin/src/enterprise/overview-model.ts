import type { AdminScope, ReportScope } from '../api';
import type { CostBudgetAlert, CostEntry, CostTotals } from './model';

export interface OverviewWindow {
  from: string;
  before: string;
}

export interface OverviewQuery extends ReportScope, Partial<OverviewWindow> {
  agent_id?: string;
  currency?: string;
  agent_offset?: string;
}

export interface OverviewTasks {
  task_count: number;
  succeeded: number;
  failed: number;
  cancelled: number;
  running: number;
  queued: number;
  waiting_input: number;
  cancelling: number;
  success_rate: number | null;
  active_workspaces: number;
  first_wait: {
    p95_ms: number | null;
    sample_count: number;
    missing_sample_count: number;
  };
  oldest_queued_ms: number | null;
}

export interface OverviewDay extends OverviewWindow {
  day: string;
  task_count: number;
}

export interface OverviewCost extends CostTotals {
  source: CostEntry['source'];
  at_basis: CostEntry['at_basis'];
  entry_count: number;
}

type Availability = 'available' | 'empty' | 'partial' | 'unavailable';

export interface OverviewPeriod extends OverviewWindow {
  tasks: OverviewTasks;
  costs: OverviewCost[];
  availability: { tasks: Availability; first_wait: Availability; costs: Availability };
}

export interface OverviewReport {
  scope: AdminScope;
  agent_id?: string;
  currency?: string;
  time_zone: 'UTC';
  observed_at: string;
  available_groupings: ('day' | 'agent')[];
  current: OverviewPeriod;
  previous: OverviewPeriod;
  by_day: OverviewDay[];
  by_agent: { agent_id: string | null; tasks: OverviewTasks }[];
  next_agent_offset?: number;
  budgets: CostBudgetAlert[];
}

export type OverviewRead = (query: OverviewQuery, signal: AbortSignal) => Promise<OverviewReport>;
