import { AdminError, describeAdminError, json } from '../api';
import type { AdminActor, AdminRequest, AdminScope } from '../api';
import type { ResourceKind } from '../agent-resources/agent-resources-api';
import type { AgentResourceDelivery, AgentResourceEntryMetadata } from '../agent-resources/agent-resource-metadata';
import type { ProjectOption } from '../enterprise/model';

export type PolicyState = 'blocked' | 'optional' | 'default_on' | 'required';
export type ProjectSelection = 'inherit' | 'on' | 'off';

export interface RequiredStep {
  step_id: string;
  step_type: 'redact_literals';
  contract_revision: number;
  profile_id: string;
  profile_revision: number;
}

export const hostCapabilityLabels = {
  layered_load: '分層載入', gateway_tools_only: '僅透過 Gateway 使用工具',
  egress_isolation: '外連隔離', gateway_verified_finish: 'Gateway 驗證交付',
};
export type HostCapability = keyof typeof hostCapabilityLabels;

export interface ExecutionRequirements {
  tool_allowlist?: string[];
  required_host_capabilities?: HostCapability[];
  required_steps?: RequiredStep[];
  require_load?: boolean;
}

export interface PolicyRule extends Omit<ExecutionRequirements, 'require_load'> {
  state: PolicyState;
  resource_revision?: number;
  agent_ids?: string[];
  capabilities?: string[];
  order?: number;
}

export type PolicyProject = Required<AdminScope>;

export function policyProject({ id, workspace_id }: ProjectOption): PolicyProject {
  return { workspace_id, project_id: id };
}

export function policyProjectKey({ workspace_id, project_id }: PolicyProject) {
  return `${workspace_id}/${project_id}`;
}

export function policyProjectLabels(projects: ProjectOption[]) {
  return new Map(projects.map(project => [policyProjectKey(policyProject(project)), `${project.workspace_id}／${project.name}`]));
}

export interface ProjectOverride extends PolicyProject {
  rule: PolicyRule;
}

export interface PlatformAcceptanceCase {
  case_id: string;
  title: string;
  input: Record<string, unknown>;
  assertions: { kind: 'output_contains' | 'output_equals'; expected: string }[];
}

export interface PolicyRules {
  baseline: PolicyRule;
  project_overrides: ProjectOverride[];
  clear_emergency_disable_ids: string[];
  platform_cases?: PlatformAcceptanceCase[];
}

export interface PolicyProblem {
  code: string;
  field?: string;
  resource_revision?: number;
}

export interface PolicyImpactRow extends PolicyProject {
  agent_id?: string;
  kind: string;
  field?: string;
  problem?: PolicyProblem;
  resource_revision?: number;
}

export interface PolicyImpactPage {
  impacts: PolicyImpactRow[];
  next_cursor?: string;
}

export interface PolicyImpact {
  added: number;
  removed: number;
  required: number;
  conflicts: number;
  stale_configurations: number;
}

export interface PublishedPolicy {
  revision: number;
  previous_revision: number;
  etag?: string;
  settings: PolicyRules;
  author?: AdminActor;
  published_by?: AdminActor;
  published_at?: string;
  reason?: string;
  review?: PolicyReview;
}

export interface PolicyPreflight {
  base_revision: number;
  draft_version: number;
  preflight_id: string;
  preflight_digest: string;
  at?: string;
  blockers: PolicyProblem[];
  impact: PolicyImpact;
}

export interface PolicyReview {
  decision: 'approved' | 'rejected';
  base_revision: number;
  draft_version: number;
  preflight_id: string;
  preflight_digest: string;
  actor: AdminActor;
  at?: string;
  reason?: string;
}

export interface PolicyDraft {
  etag?: string;
  base_revision: number;
  draft_version: number;
  settings: PolicyRules;
  state: 'draft' | 'approved' | 'rejected';
  author?: AdminActor;
  reason?: string;
  preflight?: PolicyPreflight;
  review?: PolicyReview;
}

export type DisableScope = { kind: 'all' } | { kind: 'projects'; projects: PolicyProject[] };

export interface EmergencyDisable {
  disable_id: string;
  scope: DisableScope;
  initiated_at: string;
  submitted_by: AdminActor;
  state: 'active' | 'cleared';
  cleared_by_policy_revision?: number;
  reason: string;
}

export interface DisableProgress {
  disable: EmergencyDisable;
  targets: (PolicyProject & { task_id: string; attempt_id?: string; state: string })[];
  next_cursor?: string;
}

export interface EffectiveResource {
  resource_id: string;
  name: string;
  purpose?: string;
  kind: ResourceKind;
  state?: PolicyState;
  policy_source?: 'baseline' | 'project_override';
  resource_revision?: number;
  eligible_revisions?: number[];
  effective_state?: 'blocked' | 'disabled' | 'conditional' | 'enabled';
  reason_code?: string;
  agent_ids?: string[];
  capabilities?: string[];
  selection?: ProjectSelection;
  allowed_actions: ProjectSelection[];
  policy_revision?: number;
  selection_version?: number;
}

export interface EffectiveResourcePage {
  workspace_id?: string;
  project_id?: string;
  resources: EffectiveResource[];
  next_cursor?: string;
}

export interface PolicyLayer {
  layer: 'platform_required' | 'standard';
  entries: (AgentResourceEntryMetadata & {
    name?: string;
    policy_revision?: number;
    policy_source?: 'baseline' | 'project_override';
  })[];
}

export interface ResolvedStep extends RequiredStep {
  resource_id: string;
  policy_revision: number;
  profile_sha256: string;
}

export interface PolicySnapshot {
  policy_format_version: 2;
  policy_snapshot_digest: string;
  decisions: {
    resource_id: string;
    policy_revision: number;
    resource_revision: number;
    policy_source: 'baseline' | 'project_override';
    state: Exclude<PolicyState, 'blocked'>;
    selection: ProjectSelection;
    included: boolean;
    hard_controls: boolean;
    reason_code: string;
  }[];
  resolution: {
    manifest_version: 2;
    resolver_version: 2;
    resolved_text_size_bytes: number;
    attachments_size_bytes: number;
    agent_revision: number;
    assignment_revision: number;
    instruction_layers: PolicyLayer[];
    tool_allowlist: string[];
    required_host_capabilities: HostCapability[];
    required_steps: ResolvedStep[];
    result_mode: 'host_reference' | 'gateway_verified';
  };
}

export interface PolicyDelivery extends AgentResourceDelivery {
  lease_version: number;
  loaded_event?: NonNullable<AgentResourceDelivery['loaded_event']> & { policy_snapshot_digest: string };
  step_evidence: (ResolvedStep & {
    task_id: string;
    attempt_id: string;
    lease_version: number;
    policy_snapshot_digest: string;
    verified_at: string;
  })[];
}

export async function readPolicyProjects(request: AdminRequest, signal: AbortSignal): Promise<ProjectOption[]> {
  const { workspaces } = await request<{ workspaces: { id: string }[] }>('/workspaces?view=menu', { signal });
  const pages = await Promise.all(workspaces.map(ws =>
    request<{ projects: ProjectOption[] }>(`/workspaces/${encodeURIComponent(ws.id)}/projects?view=menu`, { signal }),
  ));
  return pages.flatMap(page => page.projects);
}

export function resourcePolicyAPI(request: AdminRequest, resourceId: string) {
  const path = `/agent-resources/${encodeURIComponent(resourceId)}/policy`;
  const draftPath = `${path}/draft`;
  const expected = (draft: Pick<PolicyDraft, 'draft_version'>) => ({ expected_draft_version: draft.draft_version });
  const reviewed = ({ preflight_id, preflight_digest }: PolicyPreflight) => ({ preflight_id, preflight_digest });
  return {
    published: (signal: AbortSignal) => request<PublishedPolicy>(path, { signal }),
    async draft(signal: AbortSignal) {
      try {
        return await request<PolicyDraft>(draftPath, { signal });
      } catch (error) {
        if (error instanceof AdminError && error.status === 404 && error.code === 'not_found') return null;
        throw error;
      }
    },
    save: (draft: Pick<PolicyDraft, 'base_revision' | 'draft_version'>, settings: PolicyRules, reason: string) =>
      request<PolicyDraft>(draftPath, json('PUT', { base_revision: draft.base_revision, ...expected(draft), settings, reason })),
    preflight: (draft: PolicyDraft) => request<PolicyPreflight>(`${draftPath}/preflight`, json('POST', expected(draft))),
    impacts: (id: string, cursor: string, signal: AbortSignal) => request<PolicyImpactPage>(
      paginated(`${draftPath}/preflight/${encodeURIComponent(id)}/impacts`, { cursor }), { signal }),
    review: (draft: PolicyDraft, decision: 'approve' | 'reject', preflight: PolicyPreflight, reason: string) =>
      request<PolicyReview>(`${draftPath}/${decision}`, json('POST', { ...expected(draft), ...reviewed(preflight), reason })),
    publish: (draft: PolicyDraft, preflight: PolicyPreflight, idempotency_key: string) =>
      request<PublishedPolicy>(`${path}/publish`, json('POST', { ...expected(draft), ...reviewed(preflight), idempotency_key })),
    history: (before: number | undefined, signal: AbortSignal) => request<{ revisions: PublishedPolicy[]; next_before_revision?: number }>(
      paginated(`${path}/revisions`, { before_revision: before?.toString() }), { signal }),
    emergency: (scope: DisableScope, reason: string, idempotency_key: string) =>
      request<EmergencyDisable>(`${path}/emergency-disable`, json('POST', { scope, reason, confirm: true, idempotency_key })),
    disableProgress: (id: string, cursor: string, signal: AbortSignal) => request<DisableProgress>(
      paginated(`${path}/emergency-disables/${encodeURIComponent(id)}`, { cursor }), { signal }),
  };
}

export type ResourcePolicyAPI = ReturnType<typeof resourcePolicyAPI>;

export function projectResourcePolicyAPI(request: AdminRequest, scope: Required<AdminScope>) {
  const path = `/workspaces/${encodeURIComponent(scope.workspace_id)}/projects/${encodeURIComponent(scope.project_id)}/effective-agent-resources`;
  return {
    list(filters: { kind?: string; q?: string; cursor?: string }, signal: AbortSignal) {
      return request<EffectiveResourcePage>(paginated(path, filters), { signal });
    },
    save(resource: EffectiveResource, selection: ProjectSelection, reason: string) {
      return request<EffectiveResource>(`${path}/${encodeURIComponent(resource.resource_id)}/selection`, json('PUT', {
        selection, expected_policy_revision: resource.policy_revision, expected_selection_version: resource.selection_version, reason,
      }));
    },
  };
}

function paginated(path: string, filters: Record<string, string | undefined>) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(filters)) if (value) query.set(key, value);
  return `${path}${query.size ? `?${query}` : ''}`;
}


export function policyNeedsReload(error: unknown) {
  return error instanceof AdminError && [401, 403, 404, 409, 412].includes(error.status);
}

export function describePolicyError(error: unknown) {
  if (!(error instanceof AdminError)) return describeAdminError(error);
  if (error.code === 'resource_policy_selection_locked') return '此資源的 Project 選擇已鎖定。請重新載入目前政策。';
  if (error.code === 'invalid_state') return '目前狀態無法進行這項操作。請重新載入並檢查草稿與預檢。';
  const message = error.status === 409 || error.status === 412
    ? '版本或影響範圍已變更。請重新載入並核對目前資料。' : describeAdminError(error);
  return error.details?.field ? `${message}（${error.details.field}）` : message;
}
