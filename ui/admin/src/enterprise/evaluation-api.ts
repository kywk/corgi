import { json } from '../api';
import type { AdminRequest } from '../api';
import type { PublicationTarget } from '../workbench/workbench-api';

export interface EvaluationScope {
  project_id: string;
  workspace_id: string;
  project_name: string;
  workspace_name: string;
  can_run: boolean;
}

export interface EvaluationCase {
  case_id: string;
  title: string;
  input_kind: 'synthetic' | 'approved_deidentified';
  input: Record<string, unknown>;
  match: 'contains' | 'equals';
  expected: string;
  tool_fixtures?: { id: string; name: string; description: string; parameters: Record<string, unknown>; response: unknown }[];
}

export interface EvaluationSuite {
  suite_id?: string;
  suite_revision: number;
  saved_at?: string;
  saved_by?: string;
  cases: EvaluationCase[];
}

type EvaluationRef = { revision: number } | { draft_id: string; draft_version: number };
export type EvaluationBinding = EvaluationRef & {
  provider_id: string;
  model_id: string;
  model_version: number;
  price_version: number;
  currency: string;
  max_requests: number;
  tool_ids: string[];
};

export interface EvaluationMoney {
  currency: string;
  amount_minor: string;
  amount_micros: string;
}

interface EvaluationDefinition {
  target: { agent_id: string; project_id: string; workspace_id: string };
  workbench_target: PublicationTarget;
  suite_id: string;
  suite_revision: number;
  case_count: number;
  policy_version: number;
  baseline: EvaluationBinding;
  candidate: EvaluationBinding;
  estimated_cost: EvaluationMoney[];
  cost_ceiling: EvaluationMoney[];
}

export interface EvaluationQuote extends EvaluationDefinition {
  quote_token: string;
  expires_at: string;
}

export interface EvaluationRun extends EvaluationDefinition {
  run_id: string;
  execution_kind: 'evaluation';
  requested_by: string;
  status: 'queued' | 'running' | 'completed' | 'interrupted';
  created_at: string;
  finished_at?: string;
  expires_at: string;
}

export interface EvaluationAccounting {
  calls: number;
  unknown_calls: number;
  input_tokens: string | null;
  output_tokens: string | null;
  estimated_cost: EvaluationMoney | null;
  known_cost?: EvaluationMoney;
  pending_cost_ceiling?: EvaluationMoney;
}

export interface EvaluationSide {
  outcome: 'passed' | 'failed' | 'skipped' | 'error';
  reason_code: string;
  summary?: string;
  accounting: EvaluationAccounting;
}

export interface EvaluationDetail extends EvaluationRun {
  content_expired: boolean;
  cases?: { case_id: string; title?: string; match?: EvaluationCase['match']; expected?: string;
    baseline: EvaluationSide; candidate: EvaluationSide }[];
  costs?: (EvaluationAccounting & { currency: string })[];
  estimated_impact?: { comparable_cases: number; missing_cases: number; improved_cases: number;
    regressed_cases: number; unchanged_cases: number; computed_at: string };
}

export interface EvaluationHistory {
  runs: EvaluationRun[];
  next_before_run_id?: string;
}

export function evaluationAPI(request: AdminRequest) {
  const pathPart = encodeURIComponent;
  return {
    options: (agent: string, signal: AbortSignal) => request<{ enabled: boolean; scopes: EvaluationScope[] }>(
      `/company-agents/${pathPart(agent)}/evaluation`, { signal }),
    forScope: (agent: string, scope: EvaluationScope) => scopedEvaluationAPI(request,
      `/workspaces/${pathPart(scope.workspace_id)}/projects/${pathPart(scope.project_id)}/publication/agents/${pathPart(agent)}/evaluation`,
      { type: 'agent', id: agent }),
  };
}

export function scopedEvaluationAPI(request: AdminRequest, path: string, workbenchTarget: PublicationTarget) {
  const part = encodeURIComponent;
  return {
    suite: (signal: AbortSignal) => request<EvaluationSuite>(`${path}/suite`, { signal }),
    save: (suite: EvaluationSuite, cases: EvaluationCase[]) => request<EvaluationSuite>(`${path}/suite`,
      json('PUT', { expected_suite_revision: suite.suite_revision, cases })),
    quote: (suiteRevision: number, baseline: EvaluationRef, candidate: EvaluationRef) => request<EvaluationQuote>(`${path}/quotes`,
      json('POST', { suite_revision: suiteRevision, baseline, candidate, workbench_target: workbenchTarget })),
    submit: (quote: EvaluationQuote) => request<EvaluationRun>(`${path}/runs`, json('POST', { quote_token: quote.quote_token })),
    runs: (signal: AbortSignal, before?: string) => request<EvaluationHistory>(
      `${path}/runs?limit=15${before ? `&before_run_id=${part(before)}` : ''}`, { signal }),
    run: (id: string, signal: AbortSignal) => request<EvaluationDetail>(`${path}/runs/${part(id)}`, { signal }),
  };
}

export type EvaluationAPI = ReturnType<typeof evaluationAPI>;
export type ScopedEvaluationAPI = ReturnType<EvaluationAPI['forScope']>;
