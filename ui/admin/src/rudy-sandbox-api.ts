import { json } from './api';
import type { AdminRequest } from './api';

export interface SandboxOption {
  id: string;
  name: string;
  reason_code?: string;
  currency?: string;
}

export interface SandboxWorkspace {
  id: string;
  name: string;
  workers: SandboxOption[];
  models: SandboxOption[];
}

export interface SandboxCase {
  case_id: string;
  title: string;
  input: object;
  assertions: { kind: string; expected: string }[];
  tool_fixtures?: unknown[];
}

type Verdict = 'passed' | 'failed' | 'not_verified';

export interface SandboxRun {
  run_id: string;
  project_id: string;
  workspace_id: string;
  requested_by: string;
  target_worker_id: string;
  actual_worker_id?: string;
  target_model_id: string;
  model: { provider_id?: string; provider_model_id: string; version: number };
  status: 'prepared' | 'queued' | 'running' | 'completed' | 'not_verified' | 'expired';
  reason_code?: string;
  created_at: string;
  deadline: string;
  draft: { draft_version: number; text_sha256: string };
  baseline_revision?: number;
  evidence_plan_version?: number;
  mounted_draft?: SandboxRun['draft'];
  evidence: Verdict;
  evidence_current: boolean;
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
  cleanup: { gateway: string; worker: string; external: string };
  cases: {
    case_id: string;
    title: string;
    outcome: Verdict;
    reason_code?: string;
    used_fixture_ids?: string[];
    assertions: { kind: string; expected: string; outcome: Verdict }[];
  }[];
}

export interface SandboxPreparation {
  workspace_id: string;
  worker_id: string;
  model_id: string;
  draft_version: number;
  cost_cap_micros: string;
  model_requests_per_case: number;
  cases: SandboxCase[];
}

export interface EvidenceResult {
  status: Verdict | 'pending';
  run_id?: string;
  reason_code?: string;
}

export interface EvidenceCase {
  case_id: string;
  title: string;
  candidate: EvidenceResult;
  baseline?: EvidenceResult;
}

export interface ResourceEvidence {
  plan_version: number;
  workspace_id: string;
  worker_id: string;
  model_id: string;
  preflight_id?: string;
  cases: EvidenceCase[];
}

export interface ResourceComparison {
  plan: { version: number; settings: SandboxPreparation } | null;
  draft_version: number;
  baseline_revision: number;
  draft_sha256?: string;
  baseline_sha256?: string;
  cases: EvidenceCase[];
}

export interface EvidencePreparation {
  expected_plan_version: number;
  expected_draft_version: number;
  baseline_revision?: number;
  case_ids: string[];
}

export function rudySandboxAPI(request: AdminRequest, project: string, resource: string) {
  const path = `/projects/${encodeURIComponent(project)}/agent-resources/${encodeURIComponent(resource)}/sandbox`;
  const runPath = (id: string) => `${path}/runs/${encodeURIComponent(id)}`;
  return {
    options: (signal: AbortSignal) => request<{ workspaces: SandboxWorkspace[] }>(`${path}/options`, { signal }),
    runs: (signal: AbortSignal) => request<{ runs: Pick<SandboxRun,
      'run_id' | 'workspace_id' | 'target_worker_id' | 'status' | 'draft' | 'baseline_revision' | 'created_at'>[] }>(`${path}/runs`, { signal }),
    run: (id: string, signal: AbortSignal) => request<SandboxRun>(runPath(id), { signal }),
    prepare: (body: SandboxPreparation) => request<SandboxRun>(`${path}/runs`, json('POST', { ...body, input_kind: 'synthetic' })),
    start: (id: string) => request<SandboxRun>(`${runPath(id)}/start`, { method: 'POST' }),
    evidence: (signal: AbortSignal) => request<ResourceComparison>(`${path}/evidence`, { signal }),
    savePlan: (version: number, settings: SandboxPreparation) => request<ResourceComparison>(`${path}/evidence`, json('PUT', {
      expected_plan_version: version, settings: { ...settings, input_kind: 'synthetic' },
    })),
    prepareEvidence: (body: EvidencePreparation, key: string) =>
      request<SandboxRun>(`${path}/evidence/runs`, json('POST', { ...body, idempotency_key: key })),
  };
}
