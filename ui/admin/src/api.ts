import type { AgentTaskStatus } from '@agent-gateway/ui';
import type { AgentResourceDelegation, AssignmentAgentResources, CatalogAgentResources } from './agent-resource-config';
import type { WorkbenchSession } from './workbench-auth';
import type { AttemptTrace, WorkerPool } from './outbound-sessions';
import type { ProviderModelRef } from './workbench-api';
import type { GovernanceSettings } from './governance-settings';

export interface Policy {
  workspace_ids: string[];
  capabilities: string[];
  tools: string[];
  resource_pools: string[];
  model_ids: string[];
  max_concurrency: number;
  model_request_budget: number;
}

export type ProjectStatus = 'active' | 'suspended' | 'archived';

export interface Project {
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
}

export interface Workspace {
  id: string;
  project_id: string;
  name: string;
  enabled: boolean;
}

export interface KeyEntry {
  id: string;
  lineage_id?: string;
  supersedes_key_id?: string | null;
  revoke_after?: string | null;
  project_id: string;
  name: string;
  role: 'project' | 'project_admin';
  workspace_ids: string[];
  created_at: string;
  expires_at: string | null;
  revoked_at: string | null;
  last_used_at: string | null;
  environment?: KeyEnvironment | null;
  owner_actor_id?: string | null;
  owning_team?: string | null;
  description?: string | null;
  metadata_complete?: boolean;
  status?: 'active' | 'suspended' | 'expired' | 'revoked';
  suspended_reason?: string | null;
  handover_state?: 'none' | 'pending' | 'suspended_pending';
  rate_limit_rps?: number;
  max_concurrency?: number;
}
export type KeyEnvironment = 'prod' | 'non_prod';
export type KeyMetadataEdit = { environment?: KeyEnvironment; owner_actor_id: string; owning_team: string; description: string };
export type KeyIssue = Pick<KeyEntry, 'name' | 'role' | 'workspace_ids'> & KeyMetadataEdit & { environment: KeyEnvironment };
export type AdminRole = 'platform_admin' | 'project_admin' | 'operator' | 'auditor';
export type LoginRole = Extract<AdminRole, 'platform_admin' | 'project_admin'>;

export interface AdminScope {
  project_id?: string;
  workspace_id?: string;
}

export interface ReportScope extends AdminScope {
  workbench_workspace_id?: string;
  workbench_project_id?: string;
}

export interface AdminActor {
  kind: string;
  id: string;
  role?: string;
}

export interface AdminGrant {
  role: AdminRole;
  scope: AdminScope;
  permissions?: string[];
}

export interface AdminSession {
  role: AdminRole;
  actor?: AdminActor;
  grants?: AdminGrant[];
  workbench?: WorkbenchSession;
}

export interface Model {
  id: string;
  project_id: string;
  name: string;
  endpoint: string;
  model: string;
  enabled: boolean;
  credential_configured: boolean;
  version: number;
  provider_model?: ProviderModelRef;
}
export type ModelSettings = Pick<Model, 'name' | 'enabled'> &
  (Pick<Model, 'endpoint' | 'model'> & { credential?: string } | { provider_model: ProviderModelRef });

export type AgentModelRoute = 'none' | 'gateway' | 'node_direct' | 'external';

export interface AgentPricing {
  kind: 'free' | 'fixed';
  amount_minor: string;
  currency: string;
}

export interface CompanyAgentSettings {
  name: string;
  enabled: boolean;
  capability: string;
  model_id: string;
  model_route: AgentModelRoute;
  model_requests: string;
  external_models?: string[];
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
  project_id: string;
  workspace_id: string;
  agent_id: string;
  agent: CompanyAgent;
  revision?: number;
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
  project_ids: string[];
  enabled: boolean;
  // node-sessions-v1：舊 Gateway 不回傳以下欄位
  connection_state?: string | null;
  transport?: string | null;
  last_seen_at?: string | null;
  session_epoch?: number | null;
  worker_pools?: WorkerPool[] | null;
}
export type NodeSettings = Pick<GatewayNode, 'name' | 'kind' | 'mode' | 'pool_id' | 'capacity' | 'project_ids'>;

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
  workbench_scope?: AdminScope | null;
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
  project: string;
  workspace?: string;
  status: GatewayTask['status'] | '';
  query: string;
  reason?: string;
  agentId?: string;
  from?: string;
  before?: string;
  view?: 'statistics';
  cursor?: string;
  limit: number;
  workbenchWorkspace?: string;
  workbenchProject?: string;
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
}

export class AdminError extends Error {
  constructor(readonly status: number, readonly code?: string, readonly details?: AdminErrorDetails) {
    super(code ?? String(status));
  }
}

const errors: Record<string, string> = {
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
const projectPath = (id: string) => `/projects/${pathPart(id)}`;
const workspacePath = (project: string, workspace: string) => `${projectPath(project)}/workspaces/${pathPart(workspace)}`;
const assignmentPath = (project: string, workspace: string, agent: string) => `${workspacePath(project, workspace)}/agents/${pathPart(agent)}`;
const companyAgentPath = (id: string) => `/company-agents/${pathPart(id)}`;
export const json = (method: string, body: unknown, headers?: HeadersInit) => ({ method, body: JSON.stringify(body), headers });
const createOnlyHeaders = { 'If-None-Match': '*' };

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

export type KeyLeakResult = { matched: false } | { matched: true; key_id: string; project_id: string };

export interface EventSubscriptionSettings {
  url: string;
  event_types: string[];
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
  let projectAdminKey: string | undefined;

  function clearSession() {
    projectAdminKey = undefined;
    sessionGeneration += 1;
  }

  async function request<T>(path: string, options: RequestInit = {}, read = (response: Response): Promise<T> => response.json()): Promise<T> {
    const generation = sessionGeneration;
    const headers = new Headers(options.headers);
    if (options.body !== undefined && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json');
    if (projectAdminKey && !headers.has('Authorization')) headers.set('Authorization', `Bearer ${projectAdminKey}`);
    const response = await fetch(`./v1/admin${path}`, {
      ...options,
      credentials: 'same-origin',
      cache: 'no-store',
      headers,
    });
    if (!response.ok) {
      const failure = await response.json().catch(() => undefined);
      if (path !== '/session' && generation === sessionGeneration && !options.signal?.aborted) {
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
    async login(token: string, role: LoginRole) {
      const options = role === 'project_admin' ? { headers: { Authorization: `Bearer ${token}` } }
        : json('POST', { admin_token: token });
      const session = await request<AdminSession>('/session', options);
      if (session.role !== role) throw new AdminError(403, 'forbidden');
      projectAdminKey = role === 'project_admin' ? token : undefined;
      sessionGeneration += 1;
      // The bootstrap POST sets the cookie. PW03 exposes the current projection on GET.
      try {
        return role === 'project_admin' ? session : await request<AdminSession>('/session');
      } catch (error) {
        clearSession();
        throw error;
      }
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
    projects: async (signal: AbortSignal) => (await request<{ projects: Project[] }>('/projects', { signal })).projects,
    project: (id: string, signal: AbortSignal) => request<Project>(projectPath(id), { signal }),
    createProject: (body: Pick<Project, 'id' | 'name' | 'background'>) => request<Project>('/projects', json('POST', body)),
    updateProject: (id: string, body: Pick<Project, 'name' | 'background'>) => request<Project>(projectPath(id), json('PATCH', body)),
    setProjectStatus: (id: string, status: ProjectStatus, reason: string) =>
      request<Project>(`${projectPath(id)}/status`, json('PUT', { status, reason })),
    workspaces: async (id: string, signal: AbortSignal) =>
      (await request<{ workspaces: Workspace[] }>(`${projectPath(id)}/workspaces`, { signal })).workspaces,
    saveWorkspace: (project: string, workspace: string, body: Pick<Workspace, 'name' | 'enabled'>, createOnly = false) =>
      request<Workspace>(workspacePath(project, workspace),
        json('PUT', body, createOnly ? createOnlyHeaders : undefined)),
    companyAgents: async (signal: AbortSignal) =>
      (await request<{ agents: CompanyAgent[] }>('/company-agents', { signal }, readAgentConfig)).agents,
    companyAgent: (id: string, signal: AbortSignal) => request<CompanyAgent>(companyAgentPath(id), { signal }, readAgentConfig),
    createCompanyAgent: (body: CompanyAgent) => request<CompanyAgent>('/company-agents', agentConfigJSON('POST', body), readAgentConfig),
    updateCompanyAgent: (id: string, body: Partial<CompanyAgentSettings>) =>
      request<CompanyAgent>(companyAgentPath(id), agentConfigJSON('PATCH', body), readAgentConfig),
    deleteCompanyAgent: (id: string) => request<void>(companyAgentPath(id), { method: 'DELETE' }),
    workspaceAgents: async (project: string, workspace: string, signal: AbortSignal) =>
      (await request<{ assignments: WorkspaceAgentAssignment[] }>(`${workspacePath(project, workspace)}/agents`, { signal }, readAgentConfig)).assignments,
    assignCompanyAgent: (project: string, workspace: string, agent: string, allow: boolean, delegation?: AgentResourceDelegation) =>
      request<WorkspaceAgentAssignment>(assignmentPath(project, workspace, agent),
        json('PUT', { allow_project_customization: allow, agent_resource_delegation: delegation }), readAgentConfig),
    customizeCompanyAgent: (project: string, workspace: string, agent: string, body: AgentCustomization) =>
      request<WorkspaceAgentAssignment>(assignmentPath(project, workspace, agent), json('PATCH', body), readAgentConfig),
    revokeCompanyAgent: (project: string, workspace: string, agent: string) =>
      request<void>(assignmentPath(project, workspace, agent), { method: 'DELETE' }),
    savePolicy: (id: string, body: { expected_version: number; policy: Policy; limits?: Project['limits'] }) =>
      request<Project>(`${projectPath(id)}/policy`, json('PUT', body)),
    keys: async (id: string, signal: AbortSignal) =>
      (await request<{ keys: KeyEntry[] }>(`${projectPath(id)}/keys`, { signal })).keys,
    issueKey: (id: string, body: KeyIssue) =>
      request<{ key: KeyEntry; token: string }>(`${projectPath(id)}/keys`, json('POST', body)),
    updateKeyMetadata: (project: string, key: string, body: Partial<KeyMetadataEdit> & Pick<KeyEntry, 'rate_limit_rps' | 'max_concurrency'>) =>
      request<KeyEntry>(`${projectPath(project)}/keys/${pathPart(key)}`, json('PATCH', body)),
    rotateKey: (project: string, key: string, overlapDays?: number) =>
      request<{ key: KeyEntry; token: string }>(`${projectPath(project)}/keys/${pathPart(key)}/rotate`,
        json('POST', { overlap_days: overlapDays })),
    revokeKey: (project: string, key: string) =>
      request<void>(`${projectPath(project)}/keys/${pathPart(key)}`, { method: 'DELETE' }),
    governanceSettings: (signal: AbortSignal) => request<GovernanceSettings>('/governance-settings', { signal }),
    saveGovernanceSettings: (body: GovernanceSettings) => request<GovernanceSettings>('/governance-settings', json('PUT', body)),
    models: async (id: string, signal: AbortSignal) =>
      (await request<{ models: Model[] }>(`${projectPath(id)}/models`, { signal })).models,
    saveModel: (project: string, model: string, body: ModelSettings, createOnly = false) =>
      request<Model>(`${projectPath(project)}/models/${pathPart(model)}`,
        json('PUT', body, createOnly ? createOnlyHeaders : undefined)),
    nodes: async (signal: AbortSignal) => (await request<{ nodes: GatewayNode[] }>('/nodes', { signal })).nodes,
    createNode: (body: NodeSettings & { id: string }) => request<{ node: GatewayNode; token: string }>('/nodes', json('POST', body)),
    updateNode: (id: string, body: NodeSettings & { enabled: boolean }) => request<GatewayNode>(`/nodes/${pathPart(id)}`, json('PUT', body)),
    resourcePool: (id: string, signal: AbortSignal) => request<ResourcePool>(`/resource-pools/${pathPart(id)}`, { signal }),
    saveResourcePool: (id: string, capacity: ResourcePool['capacity']) =>
      request<ResourcePool>(`/resource-pools/${pathPart(id)}`, json('PUT', { capacity })),
    tasks: ({ project, workspace, status, query, reason, agentId, from, before, view, cursor, limit,
      workbenchWorkspace, workbenchProject, targetType, targetId, effectiveAgentId, executionKind }: TaskPageQuery, signal: AbortSignal) => {
      const params = new URLSearchParams({ limit: String(limit) });
      if (project) params.set('project_id', project);
      if (workspace) params.set('workspace_id', workspace);
      if (status) params.set('status', status);
      if (query) params.set('q', query);
      if (reason) params.set('reason_code', reason);
      if (agentId !== undefined) params.set('agent_id', agentId);
      if (from) params.set('from', from);
      if (before) params.set('before', before);
      if (view) params.set('view', view);
      if (cursor) params.set('cursor', cursor);
      if (workbenchWorkspace) params.set('workbench_workspace_id', workbenchWorkspace);
      if (workbenchProject) params.set('workbench_project_id', workbenchProject);
      if (targetType) params.set('target_type', targetType);
      if (targetId) params.set('target_id', targetId);
      if (effectiveAgentId) params.set('effective_agent_id', effectiveAgentId);
      if (executionKind) params.set('execution_kind', executionKind);
      return request<TaskPage>(`/tasks?${params}`, { signal });
    },
    task: (id: string, signal: AbortSignal, scope?: ReportScope) => {
      const params = new URLSearchParams();
      if (scope?.project_id) params.set('project_id', scope.project_id);
      if (scope?.workspace_id) params.set('workspace_id', scope.workspace_id);
      if (scope?.workbench_workspace_id) params.set('workbench_workspace_id', scope.workbench_workspace_id);
      if (scope?.workbench_project_id) params.set('workbench_project_id', scope.workbench_project_id);
      return request<GatewayTask>(`/tasks/${pathPart(id)}${params.size ? `?${params}` : ''}`, { signal });
    },
    audit: async (project: string, after: number, limit: number, signal: AbortSignal, workspace?: string) => {
      const params = new URLSearchParams({ after_id: String(after), limit: String(limit) });
      if (project) params.set('project_id', project);
      if (workspace) params.set('workspace_id', workspace);
      return (await request<{ events: AuditEvent[] }>(`/audit?${params}`, { signal })).events;
    },
  };
}

export type AdminClient = ReturnType<typeof adminResources>;
export type AdminConnection = ReturnType<typeof createAdminClient>;
