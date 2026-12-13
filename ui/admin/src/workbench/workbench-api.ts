import { json } from '../api';
import type { AdminRequest, AdminScope } from '../api';
import type { AgentResourceRef, ManualAgentSkill } from '../agent-resources/agent-resource-config';
import type { AgentResourceManifestMetadata } from '../agent-resources/agent-resource-metadata';
import type { PolicySnapshot } from '../agent-resource-policy/api';
import type { DiagnosticEvent, Governance, ReleaseDraft, ReleaseRevision, ReleaseTarget } from '../enterprise/model';
import { releaseGovernance } from '../enterprise/release-api';
import { scopedEvaluationAPI } from '../enterprise/evaluation-api';
import type { IssuedCredential } from '../outbound-sessions/outbound-sessions';
import type { WorkbenchAssignment, WorkbenchRole, WorkbenchScope } from './workbench-auth';

export type ProviderKind = 'openai_compatible' | 'mcp_manager';

export interface Provider {
  id: string;
  kind: ProviderKind;
  name: string;
  endpoint: string;
  enabled: boolean;
  version: number;
  credential_configured: boolean;
  available: boolean;
  sync_status: string;
  sync_error_code?: string;
  last_sync_attempt_at?: string;
  last_sync_success_at?: string;
  manager_revision?: number;
  max_workers?: number;
  busy_workers?: number;
  available_until?: string;
  // node-sessions-v1：舊 Gateway 不回傳；省略 connection_mode 視為 inbound
  connection_mode?: ProviderConnectionMode;
  connection_state?: string | null;
  transport?: string | null;
  last_seen_at?: string | null;
  session_epoch?: number | null;
}

export type ProviderConnectionMode = 'inbound' | 'outbound';

export type ProviderSettings = Pick<Provider, 'kind' | 'name' | 'endpoint' | 'enabled'> & {
  expected_version: number;
  credential?: string;
  connection_mode?: ProviderConnectionMode;
};

export interface ProviderModelRef {
  provider_id: string;
  model_id: string;
}

interface ProviderModel extends ProviderModelRef {
  enabled: boolean;
  present: boolean;
}

interface ProviderGrant {
  workspace_id: string;
  provider_id: string;
  enabled: boolean;
}

const part = encodeURIComponent;
const providerPath = (id: string) => `/providers/${part(id)}`;
const workspacePath = (id: string) => `/workspaces/${part(id)}`;
const grantPath = (id: string) => `${workspacePath(id)}/provider-grants`;

export function providerAPI(request: AdminRequest) {
  return {
    list: async (signal: AbortSignal) =>
      (await request<{ providers: Provider[] }>('/providers', { signal })).providers,
    save: (id: string, body: ProviderSettings) => request<Provider>(providerPath(id), json('PUT', body)),
    issueCredential: (id: string) => request<IssuedCredential>(`${providerPath(id)}/credentials`, json('POST', { credential_type: 'bearer' })),
    rotateCredential: (id: string, credentialId: string, overlap_seconds: number) =>
      request<IssuedCredential>(`${providerPath(id)}/credentials/${part(credentialId)}/rotate`, json('POST', { overlap_seconds })),
    revokeCredential: async (id: string, credentialId: string) => {
      await request<void>(`${providerPath(id)}/credentials/${part(credentialId)}`, { method: 'DELETE' });
    },
    sync: (id: string) => request<Provider>(`${providerPath(id)}/sync`, { method: 'POST' }),
    models: async (id: string, signal: AbortSignal) =>
      (await request<{ models: ProviderModel[] }>(`${providerPath(id)}/models`, { signal })).models,
    setModel: (provider: string, model: string, enabled: boolean) =>
      request<ProviderModel>(`${providerPath(provider)}/models/${part(model)}`, json('PUT', { enabled })),
    grants: async (workspace: string, signal: AbortSignal) =>
      (await request<{ grants: ProviderGrant[] }>(grantPath(workspace), { signal })).grants,
    setGrant: (workspace: string, provider: string, enabled: boolean) =>
      request<ProviderGrant>(`${grantPath(workspace)}/${part(provider)}`, json('PUT', { enabled })),
    eligibleModels: async (workspace: string, signal: AbortSignal) =>
      (await request<{ models: ProviderModelRef[] }>(`${workspacePath(workspace)}/models`, { signal })).models,
  };
}

interface RoleSettings {
  role: WorkbenchRole;
  scope: WorkbenchScope;
  actor_id?: string;
  subject?: string;
  group_id?: string;
  permissions?: string[];
  reason: string;
}

interface PermissionDecision {
  action: string;
  scope: WorkbenchScope;
  assignment_ids: string[];
  reason_code: string;
}

const rolesPath = '/role-assignments';
const actorPath = (id: string) => `/actors/${part(id)}`;

export function identityAPI(request: AdminRequest) {
  return {
    list: async (signal: AbortSignal) =>
      (await request<{ assignments: WorkbenchAssignment[] }>(rolesPath, { signal })).assignments,
    save: (id: string, body: RoleSettings) => request<WorkbenchAssignment>(`${rolesPath}/${part(id)}`, json('PUT', body)),
    revoke: (id: string, reason: string) =>
      request<WorkbenchAssignment>(`${rolesPath}/${part(id)}/revoke`, json('POST', { reason })),
    setActorRevocation: (actor: string, assignment: string, revoked: boolean, reason: string) =>
      request<void>(`${actorPath(actor)}/role-assignments/${part(assignment)}/revocation`, json('PUT', { revoked, reason })),
    revokeSessions: (actor: string) => request<void>(`/actors/${part(actor)}/sessions`, { method: 'DELETE' }),
    effective: (action: string, scope: WorkbenchScope) => {
      const query = new URLSearchParams({ action });
      if (scope.workspace_id) query.set('workspace_id', scope.workspace_id);
      if (scope.workspace_id && scope.project_id) query.set('project_id', scope.project_id);
      return request<PermissionDecision>(`/effective-permissions?${query}`);
    },
  };
}

export type PublicationTarget = { type: 'agent' | 'group'; id: string };
export type PublicationMount = { ref: AgentResourceRef; private?: never } | { private: ManualAgentSkill; ref?: never };

export interface PublicationMounts {
  harness?: PublicationMount;
  skills?: PublicationMount[];
}

export interface PublicationGroup {
  allow_failover?: boolean;
  strategy: 'ordered' | 'round_robin';
  agent_ids: string[];
  disabled?: boolean;
  resources?: PublicationMounts;
}

export interface PublicationContract {
  contract_id: string;
  version: number;
  input_schema: { type: 'object'; examples?: unknown[] };
  output_schema: { type: 'object'; examples?: unknown[] };
  semantics: { capability: string };
  capabilities: Record<'streaming' | 'multi_turn' | 'input_required' | 'cancel', boolean>;
  side_effects: string;
  idempotency: string;
  timeout_seconds: number;
  retention: { mode: 'metadata_only' | 'timed' | 'persistent'; seconds?: number };
}

export interface PublicationBinding {
  target: PublicationTarget;
  alias: string;
  tool_name: string;
  contract: PublicationContract;
}

export interface EffectivePublication extends PublicationBinding {
  revision: number;
  card_path: string;
  http_path: string;
  jsonrpc_path: string;
}

export interface PublicationAgent {
  company_revision?: number;
  remote_revision?: number;
  contract?: PublicationContract;
  assignment_revision: number;
  resources?: PublicationMounts;
}

export interface PublicationSettings {
  aliases?: PublicationBinding[];
  direct_agent_ids: string[];
  groups: Record<string, PublicationGroup>;
  agents: Record<string, PublicationAgent>;
}

export interface PublicationCheck {
  target: PublicationTarget;
  agent_id: string;
  reason_code: string;
  field?: string;
  platform_case?: import('../agent-resources/platform-case-problems').PlatformCaseMountLocation;
}

export interface EffectiveResources {
  publication_revision: number;
  target: PublicationTarget;
  agent_id: string;
  company_revision: number;
  assignment_revision: number;
  agent_resource_policy?: PolicySnapshot;
  agent_resources: AgentResourceManifestMetadata | null;
}

function publicationPath(scope: ReleaseTarget) {
  return `${workspacePath(scope.workspace_id!)}/projects/${part(scope.project_id!)}/publication`;
}

export function publicationAPI(request: AdminRequest) {
  // The catalog serializer rewrites numeric strings named amount_minor or model_requests.
  // Business schemas and their examples must keep their original JSON types.
  const save: Governance<PublicationSettings>['save'] = (target, editor, draft, signal) => {
    const path = publicationPath(target) + '/drafts';
    const { settings, change_reason_code } = editor;
    const version = draft ? { expected_draft_version: draft.draft_version } : { base_revision: editor.base_revision ?? 0 };
    return request<ReleaseDraft<PublicationSettings>>(draft ? path + '/' + part(draft.draft_id) : path, {
      ...json(draft ? 'PATCH' : 'POST', { ...version, settings, change_reason_code }), signal,
    });
  };
  return {
    ...releaseGovernance<PublicationSettings>(request, publicationPath, response => response.json()),
    save,
    current: (scope: ReleaseTarget, signal: AbortSignal) =>
      request<ReleaseRevision<PublicationSettings> & { publications?: EffectivePublication[] }>(publicationPath(scope), { signal }),
    resources: (scope: ReleaseTarget, target: PublicationTarget, agentId: string) =>
      request<EffectiveResources>(`${publicationPath(scope)}/effective-resources`, json('POST', { target, agent_id: agentId })),
    evaluation: (scope: ReleaseTarget, agent: string, target: PublicationTarget) =>
      scopedEvaluationAPI(request, `${publicationPath(scope)}/agents/${part(agent)}/evaluation`, target),
  };
}

export interface AuditCheckpoint {
  checkpoint_id: string;
  cursor: string;
  scope?: AdminScope;
}

interface AuditDelivery {
  cursor: string;
  delivery_cursor?: string;
  events: DiagnosticEvent[];
}

export type AuditExportFilters = Partial<{
  action: string;
  outcome: string;
  reason_code: string;
  attempt_id: string;
  task_id: string;
  from: string;
  before: string;
}>;

export function auditExportAPI(request: AdminRequest) {
  const path = '/audit/exports';
  return {
    create: (scope: WorkbenchScope, query: AuditExportFilters) => request<AuditCheckpoint>(
      path, json('POST', {
        scope: scope.workspace_id
          ? { workspace_id: scope.workspace_id, ...(scope.project_id ? { project_id: scope.project_id } : {}) }
          : {},
        query,
      })),
    read: (id: string, signal: AbortSignal) => request<AuditDelivery>(`${path}/${part(id)}?limit=50`, { signal }),
    acknowledge: (id: string, cursor: string) =>
      request<AuditCheckpoint>(`${path}/${part(id)}/ack`, json('POST', { cursor })),
  };
}
