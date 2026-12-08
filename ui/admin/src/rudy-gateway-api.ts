import { json } from './api';
import type { AdminRequest } from './api';

export interface RudyGatewayDraft {
  id: string;
  provider_id: string;
  name: string;
  endpoint: string;
  version: number;
  connection_version: number;
  credential_configured: boolean;
  discovery_status: 'pending' | 'succeeded' | 'failed';
  discovery_error_code?: string;
  models: string[];
}

export interface RudyVerification {
  id: string;
  provider_id: string;
  model_id: string;
  draft_version: number;
  connection_version: number;
  status: 'running' | 'succeeded' | 'failed';
  error_code?: string;
  usage_status: 'reserved' | 'measured' | 'unknown' | 'not_sent';
  input_tokens: number | null;
  output_tokens: number | null;
  hard_limit_tokens: number;
  accounted_tokens: number;
  started_at: string;
  finished_at: string | null;
}

export interface RudyGatewayState {
  draft: RudyGatewayDraft | null;
  activation: {
    provider_id: string;
    model_id: string;
    work_id: string;
    draft_version: number;
    confirmed_by: string;
    confirmed_at: string;
  } | null;
  quota: { pool: 'platform_validation'; remaining_tokens: number; limit_tokens: number; resets_at: string };
  verification_plan: { estimated_input_tokens: number; input_limit_tokens: number; output_limit_tokens: number; hard_limit_tokens: number };
  verifications: RudyVerification[];
}

type DraftInput = Pick<RudyGatewayDraft, 'provider_id' | 'name' | 'endpoint'> & { expected_version: number; credential?: string };
type VerifyInput = Pick<RudyVerification, 'model_id' | 'connection_version' | 'hard_limit_tokens'> & {
  previous_work_id?: string;
  accept_unknown_usage: boolean;
};

const path = '/workbench/rudy/gateway';

export function rudyGatewayAPI(request: AdminRequest) {
  return {
    read: (signal: AbortSignal) => request<RudyGatewayState>(path, { signal }),
    save: (draft: DraftInput) => request<RudyGatewayState>(path, json('PUT', draft)),
    discover: (version: number) => request<RudyGatewayState>(`${path}/discover`, json('POST', { expected_version: version })),
    verify: (input: VerifyInput, key: string) => request<RudyVerification>(`${path}/verifications`, {
      ...json('POST', input), headers: { 'Idempotency-Key': key },
    }),
    work: (id: string, signal: AbortSignal) => request<RudyVerification>(`${path}/verifications/${encodeURIComponent(id)}`, { signal }),
    activate: (version: number, id: string) => request<RudyGatewayState>(`${path}/activate`, json('POST', {
      expected_version: version, work_id: id, confirmed: true,
    })),
  };
}
