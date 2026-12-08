import type {
  AdminActor, AdminGrant, AdminRequest, AdminRole, AdminScope, AdminSession, AgentLifecycleSettings, AgentPricing,
  CompanyAgent, CompanyAgentSettings, CompanyReleaseSettings, GatewayTask, Project, ReportScope, TaskPage, TaskPageQuery, Workspace,
  WorkspaceAgentAssignment, WorkspaceAssignmentSettings,
} from '../api';
import type { EvaluationAPI } from './evaluation-api';
import type { OverviewRead } from './overview-model';
import type { AgentResourceManifestMetadata } from '../agent-resource-metadata';
import type { AttemptTrace } from '../outbound-sessions';
import type { PublicationCheck } from '../workbench-api';
import { workbenchAction } from '../workbench-auth';

export type ScopedSession = AdminSession & { grants: AdminGrant[] };
export type ProjectOption = Pick<Project, 'id' | 'name'>;
export type ScopeWorkspace = Pick<Workspace, 'id' | 'name'>;

export const roleLabels: Record<AdminRole, string> = {
  platform_admin: '平台管理者', project_admin: 'Project 管理者', operator: '值班人員', auditor: '稽核人員',
};
export const managementRoles: readonly AdminRole[] = ['platform_admin', 'project_admin'];
export const taskRoles: readonly AdminRole[] = [...managementRoles, 'operator'];
export const auditRoles: readonly AdminRole[] = [...managementRoles, 'auditor'];
export const platformRoles: readonly AdminRole[] = ['platform_admin'];

export function hasGrant(grants: AdminGrant[], roles: readonly AdminRole[], target: AdminScope, permission?: string) {
  return grants.some(({ role, scope, permissions }) => roles.includes(role) && (!permission || permissions?.includes(permission)) &&
    (!scope.project_id || scope.project_id === target.project_id &&
      (!scope.workspace_id || scope.workspace_id === target.workspace_id)));
}

const platformBridgePermissions = [
  'audit.export', 'workflow.approve', 'agent.lifecycle.read', 'agent.lifecycle.edit', 'agent.evaluation.read', 'agent.evaluation.run',
];

export function hasSessionGrant(session: ScopedSession, roles: readonly AdminRole[], target: AdminScope, permission?: string) {
  return hasGrant(session.grants, roles, target, permission) || roles.includes('platform_admin') &&
    workbenchAction(session, 'roles.assign') && (!permission || platformBridgePermissions.includes(permission));
}

export function canList(grants: AdminGrant[], roles: readonly AdminRole[], scope: AdminScope) {
  if (!scope.project_id) return !scope.workspace_id && grants.some(grant => roles.includes(grant.role));
  if (scope.workspace_id) return hasGrant(grants, roles, scope);
  return grants.some(grant => roles.includes(grant.role) &&
    (!grant.scope.project_id || grant.scope.project_id === scope.project_id));
}

export function sessionKey(session: ScopedSession) {
  return JSON.stringify([session.actor?.kind, session.actor?.id, session.grants.map(grant => [
    grant.role, grant.scope.project_id, grant.scope.workspace_id, [...(grant.permissions ?? [])].sort(),
  ]).map(grant => JSON.stringify(grant)).sort(), session.workbench]);
}

export interface DiagnosticEvent {
  event_id: string;
  at: string;
  action: string;
  outcome: string;
  reason_code?: string;
  scope: AdminScope;
  workbench_scope?: AdminScope;
  actor?: AdminActor;
  agent_id?: string;
  task_id?: string;
  attempt_id?: string;
  node_id?: string;
  tool_id?: string;
  request_id?: string;
  model_id?: string;
  model_route?: string;
  policy_version?: number;
  decision_policy_version?: number;
  model_version?: number;
  resource_id?: string;
  credential_id?: string;
  lease_version?: number;
  agent_revision?: number;
  assignment_revision?: number;
  draft_id?: string;
  draft_version?: number;
  revision?: number;
  previous_revision?: number;
  restored_from_revision?: number;
  change_reason_code?: string;
  lifecycle_change?: { scope: AdminScope; base_revision: number; changes: ReleaseDiff[] };
  duration_ms?: number;
}

export interface TaskReadiness {
  reason_code: string;
  node_id?: string;
  node_status?: string;
  last_heartbeat_at?: string;
}

export interface DiagnosticAttempt extends AttemptTrace {
  attempt_id: string;
  node_id: string;
  lease_version: number;
  expires_at: string;
  claimed_at?: string;
  reclaimed_at?: string;
  model_version?: number;
  model_route?: string;
  effective_agent_id?: string | null;
  provider_id?: string | null;
  model_id?: string | null;
  outcome?: string | null;
  reason_code?: string | null;
  pending_reconciliation?: boolean;
  snapshot?: {
    policy_version: number | null;
    agent_revision: number | null;
    assignment_revision: number | null;
    publication_revision: number | null;
    agent_resources: AgentResourceManifestMetadata | null;
  } | null;
  readiness?: TaskReadiness;
  model_receipts?: { request_id: string; status: string; input_tokens?: number; output_tokens?: number }[];
}

export interface TaskDiagnostics {
  task: GatewayTask;
  config: Pick<DiagnosticEvent, 'policy_version' | 'decision_policy_version' | 'agent_revision' | 'assignment_revision' |
    'model_id' | 'model_route' | 'model_version'>;
  queue?: { reason_code?: string; waiting_since?: string; observed_at?: string; duration_ms?: number; readiness?: TaskReadiness };
  attempts: DiagnosticAttempt[];
  events: DiagnosticEvent[];
  partial?: boolean;
  task_fee?: { attempt_id: string | null; currency: string; amount_minor: string; charged_at: string } | null;
  next_cursor?: string;
}

export interface TaskAgentSettings {
  agent_revision?: number;
  assignment_revision?: number;
  capability: string;
  model_id: CompanyAgentSettings['model_id'];
  model_route: CompanyAgentSettings['model_route'];
  model_requests: CompanyAgentSettings['model_requests'];
  tools: string[] | null;
  skills: string[] | null;
  pricing: AgentPricing | null;
  harness_configured?: boolean;
  domain_instructions_configured?: boolean;
}

export interface TaskAgentConfiguration extends Required<AdminScope> {
  task_id: string;
  agent_id?: string;
  submitted_at: string;
  submitted_policy_version: number;
  observed_at: string;
  snapshot_purged: boolean;
  snapshot: TaskAgentSettings | null;
  current: (TaskAgentSettings & {
    policy_version: number;
    agent_published_at?: string;
    assignment_published_at?: string;
    agent_enabled: boolean;
    allow_project_customization: boolean;
    inherits_skills: boolean;
  }) | null;
}

export interface AuditSearch extends ReportScope {
  query: string;
  action?: string;
  outcome?: string;
  reason?: string;
  task?: string;
  attempt?: string;
  from?: string;
  before?: string;
  cursor?: string;
  limit: number;
}

export interface AuditResults {
  events: DiagnosticEvent[];
  next_cursor?: string;
}

export interface ReleaseTarget extends AdminScope {
  agent_id: string;
}

export interface ReleaseInboxDraft {
  target: ReleaseTarget;
  agent_name?: string;
  draft_id: string;
  draft_version: number;
  change_reason_code: string;
  updated_at: string;
}

export interface ReleaseInbox {
  scope: AdminScope;
  observed_at: string;
  assignment_count: number;
  pending_review_count: number;
  drafts: ReleaseInboxDraft[];
  next_cursor?: string;
}

export type ReleaseInboxRead = (query: AdminScope & { cursor?: string; view?: 'counts' }, signal: AbortSignal) => Promise<ReleaseInbox>;

export type AssignmentConfig = WorkspaceAssignmentSettings;

export type ReleaseConfig = CompanyReleaseSettings | AssignmentConfig;

export interface ReleaseRevision<Settings = ReleaseConfig> {
  revision: number;
  previous_revision?: number;
  restored_from_revision?: number;
  published_at?: string;
  published_by?: string;
  change_reason_code?: string;
  deleted?: boolean;
  settings?: Settings | null;
  lifecycle?: Partial<AgentLifecycleSettings>;
  preflight?: ReleasePreflight;
  review?: ReleaseReview;
}

export interface ReleaseDraft<Settings = ReleaseConfig> {
  draft_id: string;
  draft_version: number;
  base_revision: number;
  author_id?: string;
  reviewer_id?: string;
  updated_at?: string;
  state: 'draft' | 'approved' | 'rejected' | 'published';
  change_reason_code: string;
  settings: Settings | null;
  restored_from_revision?: number;
  published_revision?: number;
  preflight?: ReleasePreflight;
  review?: ReleaseReview;
}

export interface ReleaseDiff {
  field: string;
  before: unknown;
  after: unknown;
}

export interface ReleasePreflight {
  preflight_id?: string;
  draft_id: string;
  draft_version: number;
  base_revision: number;
  at?: string;
  affected_workspaces?: AdminScope[] | null;
  changes: ReleaseDiff[];
  approval_required: boolean;
  blocked?: boolean;
  workspace_checks?: (AdminScope & { before?: ReleaseAvailability | null; after?: ReleaseAvailability | null })[];
  target_checks?: PublicationCheck[];
}

interface ReleaseAvailability {
  reason_code?: string;
  model_id?: string;
  model_route?: string;
  model_version?: number;
  tools?: string[];
  pricing?: AgentPricing;
}

export function releaseAffectedWorkspaces(scopes: ReleasePreflight['affected_workspaces']) {
  if (!Array.isArray(scopes)) return undefined;
  const workspaces = new Map<string, Required<AdminScope>>();
  for (const scope of scopes) {
    if (!scope?.project_id || !scope.workspace_id) return undefined;
    workspaces.set(`${scope.project_id}/${scope.workspace_id}`, { project_id: scope.project_id, workspace_id: scope.workspace_id });
  }
  return [...workspaces.values()];
}

const releaseReadinessLabels: Record<string, string> = {
  ready: '就緒', removed: '移除', agent_disabled: 'Agent 已停用', workspace_disabled: 'Workspace 已停用',
  policy_denied: '政策未授權', model_not_ready: '模型尚未就緒', skill_not_allowed: 'Skill 未核准',
};

export function releaseReadinessLabel(code: string) {
  return Object.hasOwn(releaseReadinessLabels, code) ? releaseReadinessLabels[code] : code;
}

type EvaluationCaseResult = { passed: boolean; summary: string };

export interface AgentLifecycleFixture {
  owner: string | null;
  purpose: string | null;
  evaluation?: {
    baselineRevision: number;
    candidateRevision: number;
    cases: readonly { id: string; title: string; expectation: string; baseline: EvaluationCaseResult; candidate: EvaluationCaseResult }[];
    estimatedImpact: string;
  };
}

export interface ReleaseEditor<Settings = ReleaseConfig> {
  settings: Settings | null;
  change_reason_code: string;
  base_revision?: number;
}

export interface ReleaseReview {
  draft_id: string;
  draft_version: number;
  preflight_id?: string;
  actor_id: string;
  actor_role?: AdminRole;
  at: string;
  reason_code: 'approved' | 'rejected';
}

export interface ReleaseDrafts<Settings = ReleaseConfig> {
  drafts: ReleaseDraft<Settings>[];
  next_before_draft_id?: string;
}

export interface ReleaseVersions<Settings = ReleaseConfig> {
  revisions: ReleaseRevision<Settings>[];
  current_revision?: number;
  governance_enabled: boolean;
  next_before_revision?: number;
}

export interface Governance<Settings = ReleaseConfig> {
  agentResourceRequest?: AdminRequest;
  versions: (target: ReleaseTarget, signal: AbortSignal, options?: { before?: number; limit?: number }) => Promise<ReleaseVersions<Settings>>;
  version: (target: ReleaseTarget, revision: number, linked: boolean, signal: AbortSignal) => Promise<ReleaseRevision<Settings>>;
  drafts: (target: ReleaseTarget, signal: AbortSignal, options?: { before?: string }) => Promise<ReleaseDrafts<Settings>>;
  draft: (target: ReleaseTarget, id: string, signal: AbortSignal) => Promise<ReleaseDraft<Settings>>;
  save: (target: ReleaseTarget, editor: ReleaseEditor<Settings>, draft: ReleaseDraft<Settings> | undefined, signal: AbortSignal) => Promise<ReleaseDraft<Settings>>;
  preflight: (target: ReleaseTarget, draft: ReleaseDraft<Settings>, signal: AbortSignal) => Promise<ReleasePreflight>;
  review: (target: ReleaseTarget, draft: ReleaseDraft<Settings>, decision: 'approve' | 'reject', signal: AbortSignal) => Promise<ReleaseDraft<Settings>>;
  publish: (target: ReleaseTarget, draft: ReleaseDraft<Settings>, signal: AbortSignal) => Promise<ReleaseRevision<Settings>>;
  restore: (target: ReleaseTarget, revision: number, baseRevision: number, signal: AbortSignal) => Promise<ReleaseDraft<Settings>>;
  rebase: (target: ReleaseTarget, draft: ReleaseDraft<Settings>, baseRevision: number, signal: AbortSignal) => Promise<ReleaseDraft<Settings>>;
}

export interface CostQuery extends ReportScope {
  agent_id?: string;
  currency?: string;
  from?: string;
  before?: string;
  source?: CostEntry['source'];
  at_basis?: CostEntry['at_basis'];
  offset?: string;
  task_id?: string;
  attempt_id?: string;
  request_id?: string;
  provider_id?: string;
  execution_kind?: string;
  key_lineage_id?: string;
  group_by?: 'key_lineage';
}

export interface CostEntry {
  source: 'task_fee' | 'managed_model' | 'legacy_model' | 'external';
  at: string;
  at_basis: 'charged' | 'reserved' | 'attempt_claimed' | 'task_created';
  project_id: string;
  workspace_id: string;
  key_id?: string | null;
  key_lineage_id?: string | null;
  agent_id?: string;
  workbench_scope?: AdminScope | null;
  target?: GatewayTask['target'];
  effective_agent_id?: string | null;
  provider_id?: string | null;
  provider_model_id?: string | null;
  task_id: string;
  attempt_id?: string;
  request_id?: string;
  route_attempt?: number;
  route_key?: string;
  model_id?: string;
  model_route?: string;
  model_version?: number;
  agent_revision?: number;
  price_version?: number;
  price_effective_at?: string;
  period_start?: string;
  period_end?: string;
  state: 'reserved' | 'started' | 'pending' | 'settled' | 'released' | 'unknown';
  outcome?: string;
  reason_code: string;
  currency: string | null;
  task_fee_minor: string | null;
  input_tokens: string | null;
  output_tokens: string | null;
  estimated_cost_micros: string | null;
  held_micros: string | null;
}

export interface CostTotals {
  key_lineage_id?: string | null;
  currency: string | null;
  successful_task_fees_minor: string | null;
  input_tokens: string | null;
  output_tokens: string | null;
  estimated_cost_micros: string | null;
  held_micros: string | null;
  unresolved_model_attempts: number;
  incomplete_usage_attempts: number;
  external_attempts: number;
}

export interface CostBudgetAlert {
  project_id: string;
  currency: string;
  mode: 'shadow' | 'hard';
  period_start: string;
  period_end: string;
  status: 'normal' | 'warning' | 'shadow_limit_reached' | 'hard_limit_reached';
  warning_micros: string;
  limit_micros: string;
  estimated_cost_micros: string;
  held_micros: string;
}

export interface CostReport {
  entries: CostEntry[];
  totals: CostTotals[];
  budgets: CostBudgetAlert[];
  from: string;
  before: string;
  next_offset?: number;
  by_price_version?: CostPriceTotal[];
}

export interface CostPriceTotal extends CostTotals {
  project_id: string;
  model_id: string;
  model_route: string;
  route_key: string;
  price_version: number;
  period_start: string;
  period_end: string;
  entry_count: number;
}

export interface WorkflowStepView {
  step: 1 | 2;
  status: 'undispatched' | GatewayTask['status'];
  agent_id: string;
  agent_revision: number;
  assignment_revision: number;
  task_id?: string;
  attempt_id?: string;
}

export interface WorkflowRunView {
  run_id: string;
  scope: Required<AdminScope>;
  workflow_id: string;
  workflow_version: number;
  parent_task_id: string;
  policy_version: number;
  status: 'ready' | 'summarizing' | 'waiting_input' | 'waiting_approval' | 'approved' | 'drafting'
    | 'succeeded' | 'failed' | 'cancelled' | 'expired';
  reason_code?: string;
  approval: {
    status: 'not_ready' | 'waiting' | 'approved' | 'expired' | 'closed';
    deadline: string;
    version?: number;
    approved_at?: string;
  };
  steps: [WorkflowStepView, WorkflowStepView];
  reconciliation: 'not_dispatched' | 'pending_host' | 'unknown' | 'applied' | 'not_applied';
  created_at: string;
  updated_at: string;
}

export interface WorkflowReads {
  list: (scope: ReportScope, signal: AbortSignal, options?: { cursor?: string; taskId?: string }) =>
    Promise<{ runs: WorkflowRunView[]; next_cursor?: string }>;
  detail: (id: string, scope: ReportScope, signal: AbortSignal) => Promise<WorkflowRunView>;
}

export interface EnterpriseResources {
  projects: (signal: AbortSignal) => Promise<ProjectOption[]>;
  workspaces: (project: string, signal: AbortSignal) => Promise<ScopeWorkspace[]>;
  tasks: (query: TaskPageQuery, signal: AbortSignal) => Promise<TaskPage>;
  task: (id: string, signal: AbortSignal, scope: ReportScope) => Promise<GatewayTask>;
  diagnostics?: (task: string, scope: ReportScope, cursor: string | undefined, signal: AbortSignal) => Promise<TaskDiagnostics>;
  taskAgentConfiguration?: (task: string, scope: ReportScope, signal: AbortSignal) => Promise<TaskAgentConfiguration>;
  audit?: (query: AuditSearch, signal: AbortSignal) => Promise<AuditResults>;
  costs?: (query: CostQuery, signal: AbortSignal) => Promise<CostReport>;
  overview?: OverviewRead;
  workflows?: WorkflowReads;
  companyAgents?: (signal: AbortSignal) => Promise<CompanyAgent[]>;
  companyAgent?: (id: string, signal: AbortSignal) => Promise<CompanyAgent>;
  workspaceAgents?: (project: string, workspace: string, signal: AbortSignal) => Promise<WorkspaceAgentAssignment[]>;
  releaseInbox?: ReleaseInboxRead;
  releaseEnabled?: (project: string | undefined, signal: AbortSignal) => Promise<boolean>;
  governance?: Governance;
  evaluation?: EvaluationAPI;
  lifecycleFixtures?: ReadonlyMap<string, AgentLifecycleFixture>;
}
