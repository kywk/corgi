import { json, type AdminRequest, type AdminScope, type CompanyAgent, type WorkspaceAgentAssignment } from '../api';
import { isIdentifier } from '../components';

interface RemoteSettings {
  card_url: string;
  connection_mode: 'direct' | 'connector';
  timeout_seconds: number;
  cost_policy_id: string;
}

export interface RemoteAgent extends Pick<CompanyAgent, 'id' | 'name' | 'enabled' | 'revision' | 'capability'> {
  kind: 'remote';
  remote: RemoteSettings & {
    credential_configured: boolean;
    health: string;
    sync_status: string;
    last_success_at: string | null;
    incompatible: boolean;
    discovered_revision: number | null;
    approved_revision: number | null;
    approved_by: string | null;
    candidate: {
      endpoint: string;
      protocol_version: string;
      digest: string;
      diff: { changes: string[]; submitted_by: string };
      card: Record<string, unknown> & { capabilities?: { streaming?: boolean } };
    } | null;
  };
}

type Registration = Pick<RemoteAgent, 'name' | 'enabled' | 'id' | 'capability'> & {
  remote: RemoteSettings & { credential_ref?: string };
};

type RemoteGrant = { workspace_id: string; agent_id: string; revision: number; enabled: boolean };

export function remoteAPI(request: AdminRequest) {
  const path = (id: string) => '/company-agents/' + encodeURIComponent(id);
  const workspace = (id: string) => '/workspaces/' + encodeURIComponent(id);
  const grantPath = (ws: string, id: string) => workspace(ws) + '/agent-grants/' + encodeURIComponent(id);
  return {
    register: (body: Registration) => request<RemoteAgent>('/company-agents', json('POST', { ...body, kind: 'remote' })),
    read: (id: string, signal: AbortSignal) => request<RemoteAgent>(path(id), { signal }),
    enable: (id: string, enabled: boolean) => request<RemoteAgent>(path(id), json('PATCH', { enabled })),
    sync: (id: string) => request<{ sync_status: string; sync_id: string }>(path(id) + '/sync', json('POST', {})),
    approve: (agent: RemoteAgent, reason: string, contract: object) =>
      request<{ approved_revision: number; approved_by: string }>(path(agent.id) + '/approve', json('POST', {
        expected_revision: agent.remote.discovered_revision, digest: agent.remote.candidate?.digest, reason, contract,
      })),
    readGrant: (ws: string, id: string, signal?: AbortSignal) => request<RemoteGrant>(grantPath(ws, id), { signal }),
    grant: (ws: string, id: string, enabled: boolean, expected_revision: number, reason: string) =>
      request<RemoteGrant>(grantPath(ws, id),
        json('PUT', { enabled, expected_revision, reason })),
    assign: (scope: Required<AdminScope>, id: string, remote_revision: number) =>
      request<Pick<WorkspaceAgentAssignment, 'revision' | 'remote_revision' | 'grant_enabled'>>(
        workspace(scope.workspace_id) + '/projects/' + encodeURIComponent(scope.project_id) + '/agents/' + encodeURIComponent(id),
        json('PUT', { remote_revision })),
  };
}

export function contractTemplate({ capability, remote }: RemoteAgent) {
  return JSON.stringify({
    contract_id: capability, version: 1,
    input_schema: { type: 'object' }, output_schema: { type: 'object' },
    semantics: { capability },
    capabilities: { streaming: false, multi_turn: false, input_required: false, cancel: false },
    side_effects: 'none', idempotency: 'required', timeout_seconds: remote.timeout_seconds,
    retention: { mode: 'metadata_only' },
  }, null, 2);
}

export function reviewProblem(value: string, { capability, remote }: RemoteAgent): string {
  let contract;
  try { contract = JSON.parse(value); } catch { return '請確認契約 JSON 格式。'; }
  if (!contract || ![contract.contract_id, contract.side_effects, contract.idempotency].every(
    key => typeof key === 'string' && isIdentifier(key)) || !Number.isSafeInteger(contract.version) || contract.version < 1)
    return '請確認契約 ID、正整數版本、副作用與冪等設定。';
  if (contract.semantics?.capability !== capability) return '契約能力必須為 ' + capability + '。';
  if (contract.input_schema?.type !== 'object' || contract.output_schema?.type !== 'object')
    return '輸入與輸出 Schema 的根型別須為 object。';
  const flags = contract.capabilities;
  if (!flags || Object.keys(flags).length !== 4 ||
    ['streaming', 'multi_turn', 'input_required', 'cancel'].some(key => typeof flags[key] !== 'boolean'))
    return '請明列四項互動能力的布林值。';
  if (flags.streaming && remote.candidate?.card.capabilities?.streaming !== true) return '名片未宣告支援串流。';
  if (!Number.isSafeInteger(contract.timeout_seconds) || contract.timeout_seconds < 1 || contract.timeout_seconds > remote.timeout_seconds)
    return `逾時須為 1 至 ${remote.timeout_seconds} 秒的整數。`;
  const retention = contract.retention;
  if (!['metadata_only', 'timed', 'persistent'].includes(retention?.mode) ||
    (retention.mode === 'timed' && (!Number.isSafeInteger(retention.seconds) || retention.seconds < 1)))
    return '請確認保存模式。限時保存須填入正整數秒數。';
  return '';
}
