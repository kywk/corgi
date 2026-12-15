import type { AgentTaskStatus } from '@agent-gateway/ui';
import type { AgentResourceDelegation, AssignmentAgentResources, CatalogAgentResources } from './agent-resources/agent-resource-config';
import type { WorkbenchAssignment, WorkbenchWorkspace } from './workbench/workbench-auth';
import type { AttemptTrace, WorkerPool } from './outbound-sessions/outbound-sessions';
import type { GovernanceSettings } from './governance-settings';
import { platformCaseMessages } from './agent-resources/platform-case-problems';

export interface Policy {
  capabilities: string[];
  tools: string[];
  resource_pools: string[];
  model_ids: string[];
  max_concurrency: number;
  model_request_budget: number;
}

export type ProjectStatus = 'active' | 'suspended' | 'archived';

export interface AvailabilityState {
  enabled: boolean;
  available?: boolean;
  reason?: string | null;
}
export interface AvailabilitySnapshot {
  projectId: string;
  revision: number;
  status: ProjectStatus;
  project: AvailabilityState;
  targets: (AvailabilityState & { kind: 'agent' | 'group'; alias: string; affectedGroups: string[] })[];
}

export interface Project {
  slug?: string | null;
  revision?: number;
  workspace_id: string;
  id: string;
  name: string;
  background: string;
  policy_version: number;
  limits: Policy & { rate_limit_rps?: number };
  policy: Policy;
  model_requests_used: number;
  model_requests_reserved: number;
  status?: ProjectStatus;
  status_reason?: string | null;
  status_changed_at?: string | null;
  created_at?: string;
}

export type WorkspaceStatus = 'active' | 'archived';

export interface Workspace {
  id: string;
  name: string;
  status: WorkspaceStatus;
  created_at: string;
}

export interface KeyEntry {
  accessClient?: string;
  workspaceId: string;
  maskedKey?: string;
  id: string;
  lineageId: string;
  revision: number;
  grants: ProjectGrant[];
  supersedesKeyId?: string | null;
  revokeAfter?: string | null;
  name: string;
  createdAt: string;
  expiresAt: string | null;
  revokedAt: string | null;
  lastUsedAt: string | null;
  environment?: KeyEnvironment | null;
  owner?: string | null;
  owningTeam?: string | null;
  description?: string | null;
  status?: 'active' | 'suspended' | 'expired' | 'revoked';
  suspendedReason?: string | null;
  handoverState?: 'none' | 'pending' | 'suspended_pending';
  rateLimitRps?: number;
  maxConcurrency?: number;
}
export type KeyEnvironment = 'prod' | 'non_prod';
export interface ProjectGrant {
  projectId: string;
  enabled: boolean;
  actions: string[];
  targets: string[];
  createSubproject: boolean;
  reason?: string | null;
}
export interface KeyIssue {
  accessClient?: string;
  name: string;
  owner: string;
  owningTeam: string;
  description: string | null;
  expiresAt?: string;
  environment: KeyEnvironment;
  grants: ProjectGrant[];
  revision: number;
}
export interface KeyList {
  revision: number;
  items: KeyEntry[];
  next_cursor?: string;
  nonProdMaxDays?: number;
}

export interface AdminScope {
  workspace_id?: string;
  project_id?: string;
}

export interface AdminActor {
  kind: string;
  id: string;
  role?: string;
}

export interface AdminSession {
  actor: AdminActor;
  assignments: WorkbenchAssignment[];
  workspaces: WorkbenchWorkspace[];
}

export type AgentModelRoute = 'gateway' | 'node_direct' | 'external';

export interface AgentPricing {
  kind: 'free' | 'fixed';
  amount_minor: string;
  currency: string;
}

export interface CompanyAgentSettings {
  name: string;
  enabled: boolean;
  capability: string;
  provider_id: string;
  model_id: string;
  model_route: AgentModelRoute;
  model_requests: string;

  tools: string[];
  harness: string;
  skills: string[];
  pricing: AgentPricing;
  agent_resources?: CatalogAgentResources;
}

export interface AgentLifecycleSettings {
  owner_actor_id: string | null;
  purpose: string | null;
}

export type CompanyReleaseSettings = CompanyAgentSettings & { lifecycle?: Partial<AgentLifecycleSettings> };

export interface CompanyAgent extends CompanyAgentSettings {
  kind?: 'managed' | 'remote';
  id: string;
  revision?: number;
  lifecycle_supported?: boolean;
  lifecycle?: Partial<AgentLifecycleSettings>;
}

export interface AgentCustomization {
  domain_instructions: string;
  skills: string[] | null;
  agent_resources?: AssignmentAgentResources;
}

export interface WorkspaceAssignmentSettings {
  allow_project_customization: boolean;
  customization: AgentCustomization;
  agent_resource_delegation?: AgentResourceDelegation;
}

export interface WorkspaceAgentAssignment extends WorkspaceAssignmentSettings {
  kind?: 'managed' | 'remote';
  remote_revision?: number;
  grant_enabled?: boolean;
  project_id: string;
  workspace_id: string;
  agent_id: string;
  provider_id: string;
  model_id: string;
  agent: CompanyAgent;
  revision?: number;
}

export interface NodeProjectScope {
  workspace_id: string;
  project_id: string;
}

export interface GatewayNode {
  node_id: string;
  name: string;
  kind: 'manager' | 'worker';
  mode: 'managed' | 'self_managed';
  pool_id: string;
  capabilities: string[];
  ready_model_ids: string[];
  status: 'online' | 'busy' | 'draining' | 'offline';
  available_slots: number;
  last_heartbeat_at: string | null;
  capacity: number;
  projects: NodeProjectScope[];
  enabled: boolean;
  connection_state?: string | null;
  transport?: string | null;
  last_seen_at?: string | null;
  session_epoch?: number | null;
  worker_pools?: WorkerPool[] | null;
}
export type NodeSettings = Pick<GatewayNode, 'name' | 'kind' | 'mode' | 'pool_id' | 'capacity' | 'projects'>;

export interface ResourcePool {
  pool_id: string;
  capacity: number | null;
  occupied_slots: number;
  available_slots: number | null;
}

export interface GatewayTask {
  task_id: string;
  project_id: string;
  workspace_id: string;
  user_id: string;
  capability: string;
  agent_id?: string;
  agent_revision?: number;
  assignment_revision?: number;
  status: AgentTaskStatus;
  policy_version: number;
  created_at: string;
  updated_at: string;
  reason_code?: string;
  attempt?: { attempt_id: string; node_id: string; lease_version: number; expires_at: string } & AttemptTrace;
  target?: { type: 'agent' | 'group'; id: string } | null;
  effective_agent_id?: string | null;
  execution_summary?: {
    provider_id: string | null;
    model_id: string | null;
    duration_ms: number | null;
    input_tokens: string | null;
    output_tokens: string | null;
  };
  execution_kind?: 'production' | 'rehearsal' | 'evaluation';
  publication_revision?: number | null;
  workflow_run_id?: string | null;
  workflow_step?: number | null;
}

export interface TaskPageQuery {
  workspace?: string;
  project?: string;
  status: GatewayTask['status'] | '';
  query: string;
  reason?: string;
  agentId?: string;
  from?: string;
  before?: string;
  view?: 'statistics';
  cursor?: string;
  limit: number;
  targetType?: string;
  targetId?: string;
  effectiveAgentId?: string;
  executionKind?: string;
}

export interface TaskPage {
  tasks: GatewayTask[];
  next_cursor?: string;
}

export interface AuditEvent {
  id: number;
  at: string;
  action: string;
  outcome: string;
  project_id?: string;
  workspace_id?: string;
  user_id?: string;
  task_id?: string;
  attempt_id?: string;
  node_id?: string;
  tool_id?: string;
  policy_version?: number;
}

interface AdminErrorDetails {
  field?: string;
  limit_bytes?: number;
  actual_bytes?: number;
  platform_case?: import('./agent-resources/platform-case-problems').PlatformCaseMountLocation;
}

export class AdminError extends Error {
  constructor(readonly status: number, readonly code?: string, readonly details?: AdminErrorDetails) {
    super(code ?? String(status));
  }
}

const errors: Record<string, string> = {
  ...platformCaseMessages,
  unauthenticated: '管理身分無效或登入已過期。',
  forbidden: '目前身分無權執行這項操作。',
  not_found: '找不到這筆資料。請確認識別碼或重新載入。',
  invalid_request: 'Gateway 拒絕了欄位值。請檢查識別碼、欄位格式及授權範圍。',
  policy_denied: '啟用政策超過平台上限，請檢查識別碼與額度。',
  version_conflict: '版本已變更。請檢查伺服器的最新版本，再確認要套用的變更。',
  last_superadmin: '請先確認另一位具名平台管理者已取得有效授權。',
  publication_duplicate: '請確認 Agent 與 Group 的識別碼各自唯一。',
  publication_members: '每個 Group 至少需要一個不重複的成員。每個直呼 Agent 與 Group 成員都須釘選版本。',
  conflict: '此識別碼已存在或資料狀態已變更。',
  already_exists: '此識別碼已存在。請更換識別碼後再試。',
  invalid_state: '資料目前無法執行這項操作。請重新載入後再確認。',
  cursor_expired: '目前的分頁位置已失效。請回到第一頁重新查詢。',
  resource_reference_conflict: '生效設定引用了同一資源的不同版本。請檢查目前選擇與繼承的版本。',
  resource_archived: '資源已封存。請選擇目前可新增的版本。',
  resource_revoked: '選取的資源版本已撤銷。請移除該引用或改選其他版本。',
  resource_content_too_large: 'Harness 或 Skill 內容超出位元組上限。請檢查正文大小。',
  evaluation_quote_stale: '這筆預估已過期，或相關版本、政策與費率有變動。請重新預估。',
  evaluation_scope_busy: '此試跑 Workspace 已有進行中的試跑，請等候完成後重試。',
  evaluation_route_unavailable: '兩版都須啟用 Gateway 代理模型，並各允許 1 至 8 次模型請求。請檢查選定版本和隔離範圍的模型。',
  evaluation_price_unavailable: '選定的模型版本缺少已生效費率與 token 上限。',
  evaluation_tool_fixture_missing: '每個案例都需要兩版使用的所有工具替身。請儲存案例後重新預估。',
  evaluation_input_limit: '案例與 Agent 設定超過核准的模型輸入上限。',
  evaluation_case_json: '請確認案例輸入是 JSON 物件，工具替身是 JSON 陣列。',
  evaluation_same_version: '請分別選擇兩個不同的版本。',
};

export function describeAdminError(error: unknown): string {
  if (error instanceof AdminError) {
    return errors[error.code ?? ''] ?? (error.status === 409 ? errors.conflict : error.status === 401 ? errors.unauthenticated
      : error.status === 403 ? errors.forbidden : error.status === 404 ? errors.not_found
      : `Gateway 無法處理這項操作（HTTP ${error.status}）。`);
  }
  return '無法連線至 Gateway。請確認網路或服務狀態後重試。';
}

const pathPart = encodeURIComponent;
const workspacePath = (id: string) => `/workspaces/${pathPart(id)}`;
export const keyPath = (key: KeyEntry) => `${workspacePath(key.workspaceId)}/api-keys/${pathPart(key.lineageId)}`;
const projectPath = (workspace: string, project: string) => `${workspacePath(workspace)}/projects/${pathPart(project)}`;
const assignmentPath = (workspace: string, project: string, agent: string) => `${projectPath(workspace, project)}/agents/${pathPart(agent)}`;
const companyAgentPath = (id: string) => `/company-agents/${pathPart(id)}`;
export const json = (method: string, body: unknown, headers?: HeadersInit) => ({ method, body: JSON.stringify(body), headers });

// The catalog uses JSON integers with an int64 range. Keep both quantities exact in the editor.
export function agentConfigJSON(method: string, body: unknown) {
  return { method, body: JSON.stringify(body).replace(/("(?:model_requests|amount_minor)":)"(\d+)"/g, '$1$2') };
}

export async function readAgentConfig<T>(response: Response): Promise<T> {
  const body = await response.text();
  const settings = body.replace(/("(?:model_requests|amount_minor)"\s*:\s*)(\d+)(?=\s*[,}])/g, '$1"$2"');
  // Preflight uses before/after for these same int64 fields.
  const precise = settings.replace(
    /("field"\s*:\s*"(?:model_requests|pricing\.amount_minor)"\s*,\s*"before"\s*:\s*)(\d+|null)(\s*,\s*"after"\s*:\s*)(\d+|null)/g,
    (_match, first: string, before: string, second: string, after: string) =>
      first + (before === 'null' ? before : `"${before}"`) + second + (after === 'null' ? after : `"${after}"`),
  );
  return JSON.parse(precise);
}

export type AdminRequest = <T>(path: string, options?: RequestInit, read?: (response: Response) => Promise<T>) => Promise<T>;

export type KeyLeakResult = { matched: false } | { matched: true; keyId: string; lineageId: string };

export interface EventSubscriptionSettings {
  url: string;
  event_types: string[];
  workspace_id: string | null;
  project_id: string | null;
  enabled: boolean;
}

export interface EventSubscription extends EventSubscriptionSettings {
  id: string;
  secret?: string;
}

export interface EventDelivery {
  id: string;
  event_id: string;
  status: 'pending' | 'delivered' | 'dead';
  attempts: number;
  last_status: number | null;
  next_attempt_at: string | null;
}

export function createAdminClient(onUnauthorized: () => void, onAccessDenied?: () => void) {
  let sessionGeneration = 0;

  function clearSession() {
    sessionGeneration += 1;
  }

  async function request<T>(path: string, options: RequestInit = {}, read = (response: Response): Promise<T> => response.json()): Promise<T> {
    const generation = sessionGeneration;
    const headers = new Headers(options.headers);
    if (options.body !== undefined && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json');
    const response = await fetch(`./v1/admin${path}`, {
      ...options,
      credentials: 'same-origin',
      cache: 'no-store',
      headers,
    });
    if (!response.ok) {
      const failure = await response.json().catch(() => undefined);
      if (path !== '/session' && path !== '/session/ldap' && generation === sessionGeneration && !options.signal?.aborted) {
        if (response.status === 401) {
          clearSession();
          onUnauthorized();
        } else if (response.status === 403 || response.status === 404 && failure?.error?.code === 'not_found') {
          onAccessDenied?.();
        }
      }
      throw new AdminError(response.status, failure?.error?.code, failure?.error);
    }
    const data = response.status === 204 ? undefined as T : await read(response);
    options.signal?.throwIfAborted();
    return data;
  }

  return {
    ...adminResources(request),
    clearSession,
    session: (signal: AbortSignal) => request<AdminSession>('/session', { signal }),
    async loginLDAP(username: string, password: string) {
      const session = await request<AdminSession>('/session/ldap', {
        ...json('POST', { username, password }), redirect: 'error',
      });
      sessionGeneration += 1;
      return session;
    },
    async login(token: string, reason?: string) {
      const body = reason ? { admin_token: token, reason } : { admin_token: token };
      const session = await request<AdminSession>('/session', json('POST', body));
      sessionGeneration += 1;
      return session;
    },
    async logout() {
      try {
        await request<void>('/session', { method: 'DELETE' });
      } catch (error) {
        if (!(error instanceof AdminError && error.status === 401)) throw error;
      }
      clearSession();
    },
  };
}

interface ManagementAvailability extends AvailabilityState {
  projectId: string;
  status: ProjectStatus;
  revision: number;
  affectedAliases: string[];
}

// Admin reads expose one switch per URL. Never combine revisions or use a consumer credential.
async function readAvailability(request: AdminRequest, workspace: string, project: string, signal: AbortSignal): Promise<AvailabilitySnapshot> {
  const path = projectPath(workspace, project);
  const head = await request<ManagementAvailability>(path + '/availability', { signal });
  if (head.projectId !== project) throw new AdminError(404);
  const targets: AvailabilitySnapshot['targets'] = [];
  const aliases = [...new Set(head.affectedAliases)];
  for (let start = 0; start < aliases.length; start += 6) {
    const batch = await Promise.all(aliases.slice(start, start + 6).map(async alias => {
      const row = await request<ManagementAvailability & { kind: 'agent' | 'group'; alias: string }>(
        path + '/publications/' + pathPart(alias) + '/availability', { signal });
      if (row.projectId !== project || row.alias !== alias) throw new AdminError(404);
      if (row.revision !== head.revision) throw new AdminError(409);
      const reason = !head.enabled ? 'project_suspended' : !row.enabled ? 'target_disabled' : row.reason;
      return { ...row, reason, available: reason ? false : row.available,
        affectedGroups: row.affectedAliases.filter(name => name !== alias) };
    }));
    targets.push(...batch);
  }
  return { projectId: project, revision: head.revision, status: head.status, targets,
    project: { enabled: head.enabled, available: head.enabled, reason: head.enabled ? null : 'project_suspended' } };
}

export function adminResources(request: AdminRequest) {
  return {
    reportKeyLeak: (token: string, source: string) =>
      request<KeyLeakResult>('/security/leaked-tokens', json('POST', { token, source })),
    saveEventSubscription: (id: string, settings: EventSubscriptionSettings) =>
      request<EventSubscription>(`/event-subscriptions/${pathPart(id)}`, json('PUT', settings)),
    rotateEventSecret: (id: string) =>
      request<{ secret: string }>(`/event-subscriptions/${pathPart(id)}/rotate-secret`, { method: 'POST' }),
    eventDeliveries: async (id: string, signal: AbortSignal) =>
      (await request<{ deliveries: EventDelivery[] }>(`/event-subscriptions/${pathPart(id)}/deliveries`, { signal })).deliveries,
    redeliverEvent: (id: string) =>
      request<EventDelivery>(`/event-deliveries/${pathPart(id)}/redeliver`, { method: 'POST' }),
    request,
    workspaces: async (signal: AbortSignal) =>
      (await request<{ workspaces: Workspace[] }>('/workspaces', { signal })).workspaces,
    workspace: (id: string, signal: AbortSignal) => request<Workspace>(workspacePath(id), { signal }),
    createWorkspace: (body: Pick<Workspace, 'id' | 'name'>) => request<Workspace>('/workspaces', json('POST', body)),
    updateWorkspace: (id: string, body: Pick<Workspace, 'name'>) => request<Workspace>(workspacePath(id), json('PATCH', body)),
    setWorkspaceStatus: (id: string, status: WorkspaceStatus, reason: string) =>
      request<Workspace>(`${workspacePath(id)}/status`, json('PUT', { status, reason })),
    projects: async (workspace: string, signal: AbortSignal) =>
      (await request<{ projects: Project[] }>(`${workspacePath(workspace)}/projects`, { signal })).projects,
    project: (workspace: string, id: string, signal: AbortSignal) => request<Project>(projectPath(workspace, id), { signal }),
    createProject: (workspace: string, body: Pick<Project, 'slug' | 'name' | 'background'>) =>
      request<Project>(`${workspacePath(workspace)}/projects`, json('POST', body)),
    updateProject: (workspace: string, id: string, body: Pick<Project, 'name' | 'background' | 'slug'>) =>
      request<Project>(projectPath(workspace, id), json('PATCH', body)),
    availability: (workspace: string, project: string, signal: AbortSignal) =>
      readAvailability(request, workspace, project, signal),
    setAvailability: (workspace: string, project: string, enabled: boolean, revision: number, alias?: string) =>
      request<{ revision: number }>(`${projectPath(workspace, project)}${alias ? '/publications/' + pathPart(alias) : ''}/availability`,
        json('PUT', { enabled, revision })),
    setProjectStatus: (workspace: string, id: string, status: 'archived', reason: string) =>
      request<Project>(`${projectPath(workspace, id)}/status`, json('PUT', { status, reason })),
    companyAgents: async (signal: AbortSignal) =>
      (await request<{ agents: CompanyAgent[] }>('/company-agents', { signal }, readAgentConfig)).agents,
    companyAgent: (id: string, signal: AbortSignal) => request<CompanyAgent>(companyAgentPath(id), { signal }, readAgentConfig),
    createCompanyAgent: (body: CompanyAgent) => request<CompanyAgent>('/company-agents', agentConfigJSON('POST', body), readAgentConfig),
    updateCompanyAgent: (id: string, body: Partial<CompanyAgentSettings>) =>
      request<CompanyAgent>(companyAgentPath(id), agentConfigJSON('PATCH', body), readAgentConfig),
    deleteCompanyAgent: (id: string) => request<void>(companyAgentPath(id), { method: 'DELETE' }),
    workspaceAgents: async (workspace: string, project: string, signal: AbortSignal) =>
      (await request<{ assignments: WorkspaceAgentAssignment[] }>(`${projectPath(workspace, project)}/agents`, { signal }, readAgentConfig)).assignments,
    assignCompanyAgent: (workspace: string, project: string, agent: string, allow: boolean, delegation?: AgentResourceDelegation) =>
      request<WorkspaceAgentAssignment>(assignmentPath(workspace, project, agent),
        json('PUT', { allow_project_customization: allow, agent_resource_delegation: delegation }), readAgentConfig),
    customizeCompanyAgent: (workspace: string, project: string, agent: string, body: Partial<AgentCustomization>) =>
      request<WorkspaceAgentAssignment>(assignmentPath(workspace, project, agent), json('PATCH', body), readAgentConfig),
    revokeCompanyAgent: (workspace: string, project: string, agent: string) =>
      request<void>(assignmentPath(workspace, project, agent), { method: 'DELETE' }),
    savePolicy: (workspace: string, project: string, body: { expected_version: number; policy: Policy; limits?: Project['limits'] }) =>
      request<Project>(`${projectPath(workspace, project)}/policy`, json('PUT', body)),
    keys: async (workspace: string, signal: AbortSignal) => {
      const base = `${workspacePath(workspace)}/api-keys`;
      const list = await request<KeyList>(base, { signal });
      let cursor = list.next_cursor;
      const seen = new Set<string>();
      while (cursor) {
        if (seen.has(cursor)) throw new AdminError(409);
        seen.add(cursor);
        const page = await request<KeyList>(base + '?' + new URLSearchParams({ cursor }), { signal });
        if (page.revision !== list.revision) throw new AdminError(409);
        list.items.push(...page.items);
        cursor = page.next_cursor;
      }
      if (list.items.some(key => key.workspaceId !== workspace)) throw new AdminError(404);
      return { ...list, items: list.items.map(key => ({ ...key, revision: list.revision })) };
    },
    issueKey: (workspace: string, body: KeyIssue) =>
      request<{ key: KeyEntry; token: string }>(`${workspacePath(workspace)}/api-keys`, json('POST', body)),
    updateKey: (key: KeyEntry, body: Partial<KeyIssue> & Pick<KeyEntry, 'rateLimitRps' | 'maxConcurrency'>) =>
      request<KeyEntry>(keyPath(key), json('PATCH', { ...body, revision: key.revision })),
    rotateKey: (key: KeyEntry, overlapDays?: number) =>
      request<{ key: KeyEntry; token: string }>(keyPath(key) + '/rotate',
        json('POST', { revision: key.revision, overlapDays: overlapDays })),
    revokeKey: (key: KeyEntry, reason: string) =>
      request<void>(keyPath(key) + '/revoke', json('POST', { revision: key.revision, reason })),
    governanceSettings: (signal: AbortSignal) => request<GovernanceSettings>('/governance-settings', { signal }),
    saveGovernanceSettings: (body: { expected: GovernanceSettings; settings: GovernanceSettings }) => request<GovernanceSettings>('/governance-settings', json('PUT', body)),
    nodes: async (signal: AbortSignal) => (await request<{ nodes: GatewayNode[] }>('/nodes', { signal })).nodes,
    createNode: (body: NodeSettings & { id: string }) => request<{ node: GatewayNode; token: string }>('/nodes', json('POST', body)),
    updateNode: (id: string, body: NodeSettings & { enabled: boolean }) => request<GatewayNode>(`/nodes/${pathPart(id)}`, json('PUT', body)),
    resourcePool: (id: string, signal: AbortSignal) => request<ResourcePool>(`/resource-pools/${pathPart(id)}`, { signal }),
    saveResourcePool: (id: string, capacity: ResourcePool['capacity']) =>
      request<ResourcePool>(`/resource-pools/${pathPart(id)}`, json('PUT', { capacity })),
    tasks: ({ workspace, project, status, query, reason, agentId, from, before, view, cursor, limit,
      targetType, targetId, effectiveAgentId, executionKind }: TaskPageQuery, signal: AbortSignal) => {
      const params = new URLSearchParams({ limit: String(limit) });
      if (workspace) params.set('workspace_id', workspace);
      if (workspace && project) params.set('project_id', project);
      if (status) params.set('status', status);
      if (query) params.set('q', query);
      if (reason) params.set('reason_code', reason);
      if (agentId !== undefined) params.set('agent_id', agentId);
      if (from) params.set('from', from);
      if (before) params.set('before', before);
      if (view) params.set('view', view);
      if (cursor) params.set('cursor', cursor);
      if (targetType) params.set('target_type', targetType);
      if (targetId) params.set('target_id', targetId);
      if (effectiveAgentId) params.set('effective_agent_id', effectiveAgentId);
      if (executionKind) params.set('execution_kind', executionKind);
      return request<TaskPage>(`/tasks?${params}`, { signal });
    },
    task: (id: string, signal: AbortSignal, scope?: AdminScope) => {
      const params = new URLSearchParams();
      if (scope?.workspace_id) params.set('workspace_id', scope.workspace_id);
      if (scope?.workspace_id && scope.project_id) params.set('project_id', scope.project_id);
      return request<GatewayTask>(`/tasks/${pathPart(id)}${params.size ? `?${params}` : ''}`, { signal });
    },
    audit: async (after: number, limit: number, signal: AbortSignal, scope?: AdminScope) => {
      const params = new URLSearchParams({ after_id: String(after), limit: String(limit) });
      if (scope?.workspace_id) params.set('workspace_id', scope.workspace_id);
      if (scope?.workspace_id && scope.project_id) params.set('project_id', scope.project_id);
      return (await request<{ events: AuditEvent[] }>(`/audit?${params}`, { signal })).events;
    },
  };
}

export type AdminClient = ReturnType<typeof adminResources>;
export type AdminConnection = ReturnType<typeof createAdminClient>;
