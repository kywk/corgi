import { json } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import type { ProviderModelRef } from '../workbench/workbench-api';

export interface SandboxOption {
  id: string;
  name: string;
  reason_code?: string;
}

export interface SandboxModelOption extends ProviderModelRef {
  name: string;
  currency: string;
}

export function sandboxModelValue(model: ProviderModelRef) {
  return JSON.stringify([model.provider_id, model.model_id]);
}

export interface SandboxWorkspace {
  id: string;
  name: string;
  workers: SandboxOption[];
  models: SandboxModelOption[];
  test_sites?: SandboxTestSite[];
}

export interface SandboxTestSite {
  id: string;
  name: string;
  destination: string;
  allow_cleanup: boolean;
}

export interface SandboxTicket {
  case_id: string;
  work_id: string;
  status: 'not_sent' | 'sending' | 'pending_confirmation' | 'created' | 'rejected';
  ticket_id?: string;
  cleanup_status: 'not_applicable' | 'pending' | 'retained' | 'cleaning' | 'unconfirmed' | 'failed' | 'deleted';
  in_progress: boolean;
  reconciled_at?: string;
}

export interface SandboxCase {
  case_id: string;
  title: string;
  input: object;
  assertions: { kind: string; expected: string }[];
  tool_fixtures?: unknown[];
  create_test_ticket?: boolean;
}

type Verdict = 'passed' | 'failed' | 'not_verified';

export interface SandboxRun {
  run_id: string;
  project_id: string;
  workspace_id: string;
  requested_by: string;
  target_worker_id: string;
  actual_worker_id?: string;
  target_provider_id: string;
  target_model_id: string;
  auto_worker?: boolean;
  auto_model?: boolean;
  model: { provider_id?: string; provider_model_id: string; version: number };
  status: 'prepared' | 'queued' | 'running' | 'completed' | 'not_verified' | 'expired';
  reason_code?: string;
  created_at: string;
  deadline: string;
  draft: { draft_version: number; text_sha256: string };
  baseline_revision?: number;
  evidence_plan_version?: number;
  platform_policy?: PlatformCasePolicyRef;
  mounted_draft?: SandboxRun['draft'];
  evidence: Verdict;
  evidence_current: boolean;
  tool_mode: 'stub' | 'test_site';
  test_site?: SandboxTestSite;
  external_tickets?: SandboxTicket[];
  budget: {
    currency?: string;
    project_limit_micros: string;
    run_limit_micros: string;
    estimate_micros: string;
    reservation_micros: string;
    max_model_requests: number;
    input_token_estimate: number;
    output_token_limit: number;
    project_period_end?: string;
  };
  usage: {
    model_requests: number;
    input_tokens: number | null;
    output_tokens: number | null;
    unknown_calls: number;
    known_cost_micros: string;
    held_cost_micros: string;
  };
  cleanup: { gateway: string; worker: string; external: SandboxTicket['cleanup_status'] };
  cases: {
    case_id: string;
    title: string;
    outcome: Verdict;
    reason_code?: string;
    used_fixture_ids?: string[];
    assertions: { kind: string; expected: string; outcome: Verdict }[];
  }[];
}

interface SandboxSettings {
  worker_id?: string;
  draft_version: number;
  cost_cap_micros: string;
  model_requests_per_case: number;
  cases: SandboxCase[];
  test_site_id?: string;
}

export type SandboxPreparation = SandboxSettings & (ProviderModelRef | { provider_id?: never; model_id?: never });
export type SandboxPlanSettings = SandboxSettings & ProviderModelRef & { worker_id: string };

export interface EvidenceResult {
  status: Verdict | 'pending';
  run_id?: string;
  reason_code?: string;
  external_ticket?: Pick<SandboxTicket, 'work_id' | 'ticket_id' | 'status'>;
}

export interface EvidenceCase {
  case_id: string;
  title: string;
  candidate: EvidenceResult;
  baseline?: EvidenceResult;
}

export interface PlatformCasePolicyRef {
  resource_id: string;
  revision: number;
}

export interface PlatformCaseResults {
  platform_policy: PlatformCasePolicyRef;
  harness_revision: number;
  required: boolean;
  cases: EvidenceCase[];
}

export interface ResourceEvidence extends ProviderModelRef {
  plan_version: number;
  workspace_id: string;
  worker_id: string;
  test_site_id?: string;
  preflight_id?: string;
  cases: EvidenceCase[];
  platform_cases?: PlatformCaseResults[];
}

export interface ResourceComparison {
  plan: { version: number; settings: SandboxPlanSettings } | null;
  draft_version: number;
  baseline_revision: number;
  draft_sha256?: string;
  baseline_sha256?: string;
  cases: EvidenceCase[];
  platform_cases?: PlatformCaseResults[];
}

export interface EvidencePreparation {
  expected_plan_version: number;
  expected_draft_version: number;
  baseline_revision?: number;
  case_ids: string[];
  platform_policy?: PlatformCasePolicyRef;
}

export function rudySandboxAPI(request: AdminRequest, scope: Required<AdminScope>, resource: string) {
  const path = `/workspaces/${encodeURIComponent(scope.workspace_id)}/projects/${encodeURIComponent(scope.project_id)}/agent-resources/${encodeURIComponent(resource)}/sandbox`;
  const runPath = (id: string) => `${path}/runs/${encodeURIComponent(id)}`;
  return {
    options: (signal: AbortSignal) => request<{ workspaces: SandboxWorkspace[] }>(`${path}/options`, { signal }),
    runs: (signal: AbortSignal) => request<{ runs: Pick<SandboxRun,
      'run_id' | 'workspace_id' | 'target_worker_id' | 'status' | 'draft' | 'baseline_revision' | 'created_at'>[] }>(`${path}/runs`, { signal }),
    run: (id: string, signal: AbortSignal) => request<SandboxRun>(runPath(id), { signal }),
    prepare: (body: SandboxPreparation, key: string) =>
      request<SandboxRun>(`${path}/runs`, json('POST', { ...body, input_kind: 'synthetic', idempotency_key: key })),
    evidence: (signal: AbortSignal) => request<ResourceComparison>(`${path}/evidence`, { signal }),
    savePlan: (version: number, settings: SandboxPlanSettings) => request<ResourceComparison>(`${path}/evidence`, json('PUT', {
      expected_plan_version: version, settings: { ...settings, input_kind: 'synthetic' },
    })),
    prepareEvidence: (body: EvidencePreparation, key: string) =>
      request<SandboxRun>(`${path}/evidence/runs`, json('POST', { ...body, idempotency_key: key })),
    start: (id: string, confirmExternalWrite: boolean) => request<SandboxRun>(`${runPath(id)}/start`,
      confirmExternalWrite ? json('POST', { confirm_external_write: true }) : { method: 'POST' }),
    reconcile: (id: string, caseId: string) => request<SandboxTicket>(`${runPath(id)}/tickets/${encodeURIComponent(caseId)}/reconcile`,
      { method: 'POST' }),
    cleanup: (id: string, caseId: string) => request<SandboxTicket>(`${runPath(id)}/tickets/${encodeURIComponent(caseId)}/cleanup`,
      json('POST', { confirm_cleanup: true })),
  };
}
