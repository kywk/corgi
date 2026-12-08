import { json } from './api';
import type { AdminRequest } from './api';
import type { RudyGatewayState } from './rudy-gateway-api';
import type { Diagnosis } from './rudy-model-diagnosis';
import type { WorkbenchScope } from './workbench-auth';
import type { ProviderModelRef } from './workbench-api';

export interface RudyChatContext extends Partial<ProviderModelRef> {
  page?: string;
  task_id?: string;
  attempt_id?: string;
  verification_work_id?: string;
  sandbox_run_id?: string;
  gateway_draft_id?: string;
  resource_id?: string;
  draft_version?: number;
}

export interface RudyChatRequest {
  scope: WorkbenchScope;
  context: RudyChatContext;
  question: string;
  conversation_id?: string;
  hard_limit_tokens: number;
  accept_unknown_usage?: boolean;
}

export interface RudyChatGuidance {
  code: string;
  message: string;
  action?: 'support_settings';
}

interface RudyChatTarget {
  kind: 'gateway_verification' | 'model_verification' | 'sandbox';
  work_id: string;
  status: string;
  reason_code?: string;
  provider_id?: string;
  model_id?: string;
  worker_id?: string;
  actual_worker_id?: string;
  resource_id?: string;
  draft_version?: number;
  connection_version?: number;
  provider_version?: number;
  evidence?: string;
}

type UsageStatus = 'reserved' | 'measured' | 'unknown' | 'not_sent';
interface TokenUsage {
  input_tokens: number | null;
  output_tokens: number | null;
  accounted_tokens: number;
}

export interface RudyChatTurn {
  work_id: string;
  scope: WorkbenchScope;
  conversation_id?: string;
  settings_version: number;
  status: 'running' | 'answered' | 'guidance';
  question: string;
  answer?: string;
  guidance?: RudyChatGuidance;
  references: {
    page?: string;
    has_eligible_models?: boolean;
    diagnosis?: Diagnosis;
    provider?: {
      provider_id: string;
      model_id?: string;
      provider_version: number;
      provider_enabled: boolean;
      provider_available: boolean;
      credential_configured: boolean;
      sync_status: string;
      model_enabled?: boolean;
      model_present?: boolean;
    };
    target?: RudyChatTarget;
    draft?: { kind: 'gateway' | 'harness' | 'skill'; resource_id: string; draft_version: number };
  };
  attempts: (ProviderModelRef & TokenUsage & {
    position: number;
    provider_version?: number;
    status: 'running' | 'succeeded' | 'failed' | 'skipped';
    reason_code?: string;
    usage_status: UsageStatus;
  })[];
  usage: TokenUsage & { pool: 'platform_support'; hard_limit_tokens: number; status: UsageStatus };
  started_at: string;
  finished_at: string | null;
}

export interface RudyChatState {
  scope: WorkbenchScope;
  can_ask: boolean;
  quota: Omit<RudyGatewayState['quota'], 'pool'> & { pool: 'platform_support' };
  plan: RudyGatewayState['verification_plan'];
  max_question_bytes: number;
  guidance?: RudyChatGuidance;
  latest_turn?: RudyChatTurn;
}

export interface RudyChatRoute extends ProviderModelRef {
  verification_work_id: string;
  data_policy: 'platform_only' | 'workspace_grant';
}

export interface RudyChatModelCheck extends ProviderModelRef, TokenUsage {
  id: string;
  provider_version: number;
  status: 'running' | 'succeeded' | 'failed';
  reason_code?: string;
  usage_status: UsageStatus;
  started_at: string;
  finished_at: string | null;
}

interface RudyChatRouting {
  version: number;
  routes: RudyChatRoute[];
}

export interface RudyChatSettings extends RudyChatRouting {
  verification_quota: RudyGatewayState['quota'];
  verification_plan: RudyGatewayState['verification_plan'];
  verifications: RudyChatModelCheck[];
}

const path = '/workbench/rudy/chat';

export function rudyChatAPI(request: AdminRequest) {
  return {
    read: (scope: WorkbenchScope, conversationId: string | undefined, signal: AbortSignal) => {
      const params = new URLSearchParams();
      if (scope.workspace_id) params.set('workspace_id', scope.workspace_id);
      if (scope.project_id) params.set('project_id', scope.project_id);
      if (conversationId) params.set('conversation_id', conversationId);
      return request<RudyChatState>(`${path}?${params}`, { signal });
    },
    turn: (id: string, signal: AbortSignal) => request<RudyChatTurn>(`${path}/turns/${encodeURIComponent(id)}`, { signal }),
    ask: (body: RudyChatRequest, key: string, signal: AbortSignal) => request<RudyChatTurn>(`${path}/turns`, {
      ...json('POST', body, { 'Idempotency-Key': key }), signal,
    }),
    settings: (signal: AbortSignal) => request<RudyChatSettings>(`${path}/settings`, { signal }),
    save: (version: number, routes: RudyChatRoute[]) => request<RudyChatRouting>(`${path}/settings`, json('PUT', {
      expected_version: version, routes, confirmed: true,
    })),
    verify: (ref: ProviderModelRef, ceiling: number, acceptUnknown: boolean, key: string) => request<RudyChatModelCheck>(
      `${path}/settings/verifications`, json('POST', { ...ref, hard_limit_tokens: ceiling, accept_unknown_usage: acceptUnknown }, { 'Idempotency-Key': key }),
    ),
  };
}

export function rudyChatRequestKey() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join('');
}
