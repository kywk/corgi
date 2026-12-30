// Demo 的合成資料。型別直接取自 OpenAPI 契約，欄位缺漏或列舉值錯誤會讓編譯失敗。
import type { components } from '../generated/api-types';
import { iso } from './clock';

type Schemas = components['schemas'];
const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;
const sha = (digit: string) => digit.repeat(64);
const admin = (id: string): Schemas['AdminActor'] => ({ kind: 'human', id });

export const workspaces: Schemas['Workspace'][] = [
  { id: 'ws_ops', name: '平台營運部', status: 'active', createdAt: '2026-08-12T08:00:00Z' },
  { id: 'ws_rd', name: '產品研發部', status: 'active', createdAt: '2026-09-04T09:30:00Z' },
];

const limits = { maxConcurrency: 20, rateLimitRps: 10 };
export const projects: Schemas['Project'][] = [
  { workspaceId: 'ws_ops', id: 'prj_alpha', name: '文件分析', slug: 'alpha', status: 'active', limits, revision: 3, statusChangedAt: null, createdAt: '2026-08-15T10:00:00Z' },
  { workspaceId: 'ws_ops', id: 'prj_qa', name: '品質檢查', slug: 'qa-suite', status: 'active', limits, revision: 1, statusChangedAt: null, createdAt: '2026-09-18T11:20:00Z' },
  { workspaceId: 'ws_rd', id: 'prj_docops', name: '技術文件助理', slug: 'doc-ops', status: 'active', limits, revision: 1, statusChangedAt: null, createdAt: '2026-10-01T07:45:00Z' },
];

export const upstreamAgents: Schemas['UpstreamAgentSummary'][] = [
  {
    id: 'agt_orch', name: '文件摘要工頭', alias: 'doc-orchestrator', status: 'online', connectionMode: 'outbound', role: 'manager',
    capacity: 8, availableSlots: 6, modelProfile: 'enterprise-llm-standard', lastSeenAt: iso(-18_000),
    enabled: true, published: true, publicationRevision: 4, publishableRevision: 5, revision: 5,
  },
  {
    id: 'agt_clause', name: '合約條款分析員', alias: 'clause-reader', status: 'online', connectionMode: 'outbound', role: 'worker',
    capacity: 6, availableSlots: 4, modelProfile: 'enterprise-llm-longctx', lastSeenAt: iso(-12_000),
    enabled: true, published: true, publicationRevision: 2, revision: 2,
  },
  {
    id: 'agt_compliance', name: '合規查核服務', alias: 'compliance-direct', status: 'online', connectionMode: 'direct', role: 'worker',
    capacity: 4, availableSlots: 3, modelProfile: 'internal-policy-checker', lastSeenAt: iso(-45_000),
    enabled: true, published: true, publicationRevision: 3, revision: 3,
    cardCheck: { status: 'matched', revision: 3, checkedAt: iso(-minute), changes: [] },
  },
  {
    id: 'agt_sum', name: '新版摘要測試', alias: 'doc-summarizer', status: 'offline', connectionMode: 'outbound', role: 'worker',
    capacity: 4, availableSlots: 0, modelProfile: 'enterprise-llm-fast', lastSeenAt: iso(-15 * minute),
    enabled: true, published: false, publicationRevision: 1, publishableRevision: 3, revision: 3,
  },
];

const mounts: Record<string, Schemas['AgentMount'][]> = {
  agt_orch: [
    {
      resourceId: 'res_pdf', kind: 'skill', slug: 'pdf-extract', name: 'PDF 擷取', revision: 2, sha256: sha('a'), latestRevision: 2,
      status: 'published', archived: false, lastAssignedAt: iso(-5 * minute), lastConfirmedAt: iso(-5 * minute),
    },
    {
      resourceId: 'res_harness', kind: 'harness', slug: 'strict-json-harness', name: '嚴格 JSON 輸出', revision: 1, sha256: sha('b'), latestRevision: 1,
      status: 'published', archived: false, lastAssignedAt: iso(-5 * minute), lastConfirmedAt: iso(-5 * minute),
    },
  ],
};

export function agentDetail(id: string): Schemas['UpstreamAgentDetail'] {
  const agent = upstreamAgents.find((item) => item.id === id) ?? upstreamAgents[0];
  const direct = agent.connectionMode === 'direct';
  return {
    ...agent,
    endpoint: direct ? 'https://agent.example.com/a2a' : '',
    ...(direct && { cardUrl: 'https://agent.example.com/.well-known/agent-card.json' }),
    authType: direct ? 'bearer' : 'none',
    authConfig: {},
    credentialConfigured: true,
    agentCard: { name: agent.name, description: '示範用的合成名片。', version: '1.0.0' },
    runtimeMeta: {
      role: agent.role, modelProfile: agent.modelProfile, skills: ['summarize', 'review'],
      maxSlots: agent.capacity, availableSlots: agent.availableSlots,
    },
    resources: mounts[agent.id] ?? [],
  };
}

export const agentCredentials: Schemas['UpstreamAgentCredential'][] = [
  { credentialId: 'cred_01', createdAt: iso(-30 * day), expiresAt: iso(60 * day), revokedAt: null },
];

export const agentGroups: Schemas['AgentGroup'][] = [
  {
    id: 'grp_review', name: '文件覆核團隊', alias: 'review-crew', agentIds: ['agt_clause', 'agt_compliance'],
    enabled: false, published: true, publicationRevision: 2, revision: 2,
  },
];

export const agentResources: Schemas['AgentResource'][] = [
  {
    resourceId: 'res_pdf', projectId: 'prj_alpha', kind: 'skill', slug: 'pdf-extract', name: 'PDF 擷取',
    description: '從 PDF 取出文字與表格，保留頁碼供引用。', latestRevision: 2, status: 'active', createdAt: '2026-10-12T04:00:00Z',
  },
  {
    resourceId: 'res_harness', projectId: 'prj_alpha', kind: 'harness', slug: 'strict-json-harness', name: '嚴格 JSON 輸出',
    description: '要求結果符合指定的 JSON 結構，不合格時重新產生。', latestRevision: 1, status: 'active', createdAt: '2026-10-20T06:30:00Z',
  },
];

const texts: Record<string, string> = {
  res_pdf: '# PDF 擷取\n\n1. 逐頁讀取文字與表格。\n2. 引用時附上頁碼。\n3. 掃描頁先標示「需要文字辨識」，不要猜測內容。\n',
  res_harness: '# 嚴格 JSON 輸出\n\n只輸出符合結構的 JSON。欄位缺漏時重新產生一次，仍不符合就回報失敗原因。\n',
};

const resourceOf = (id: string) => agentResources.find((item) => item.resourceId === id) ?? agentResources[0];

function settingsOf({ resourceId, slug, name, description }: Schemas['AgentResource']): Schemas['AgentResourceSettings'] {
  return { slug, name, description, contentFormat: 'text/plain', textBody: texts[resourceId], requiredTools: [] };
}

export function resourceVersion(id: string, revision: number): Schemas['AgentResourceVersion'] {
  const resource = resourceOf(id);
  return {
    resourceId: resource.resourceId, revision, previousRevision: revision - 1, draftVersion: revision,
    slug: resource.slug, name: resource.name, description: resource.description, status: 'published',
    contentFormat: 'text/plain', textSha256: sha('a'), textSizeBytes: new TextEncoder().encode(texts[resource.resourceId]).length,
    author: admin('alice.super'), publishedBy: admin('bob.wsadmin'), publishedAt: iso(-(20 - revision) * day),
    changeReasonCode: 'demo', settings: settingsOf(resource),
  };
}

export function resourceVersions(id: string): Schemas['AgentResourceVersionPage'] {
  const { latestRevision } = resourceOf(id);
  return {
    versions: Array.from({ length: latestRevision }, (_, i) => {
      const { settings: _settings, ...version } = resourceVersion(id, latestRevision - i);
      return version;
    }),
  };
}

export function resourceDraft(id: string): Schemas['AgentResourceDraft'] {
  const resource = resourceOf(id);
  const { textSha256, textSizeBytes, author } = resourceVersion(id, resource.latestRevision);
  return {
    resourceId: resource.resourceId, baseRevision: resource.latestRevision, draftVersion: resource.latestRevision,
    settings: settingsOf(resource), textSha256, textSizeBytes, author, updatedAt: iso(-3 * day), changeReasonCode: 'demo',
  };
}

export const resourceUsage: Schemas['AgentResourceUsage'][] = [
  { agentId: 'agt_orch', alias: 'doc-orchestrator', agentName: '文件摘要工頭', revision: 2, current: true, serving: true },
];

export const releaseReviews: Schemas['ReleaseReview'][] = [
  {
    reviewId: 'rev_01', requestedBy: 'engineer.lin', requestedAt: iso(-28 * minute), status: 'pending',
    request: { targetType: 'upstreamAgent', targetId: 'agt_sum', action: 'publish', revision: 3, reason: '改用較快的摘要模型' },
  },
  {
    reviewId: 'rev_02', requestedBy: 'lead.chen', requestedAt: iso(-2 * hour), status: 'pending',
    request: { targetType: 'group', targetId: 'grp_review', action: 'enable', revision: 2, reason: '開放給企業入口使用' },
  },
];

const grant: Schemas['WorkspaceGrant'] = {
  projectId: 'prj_alpha', enabled: true, createSubproject: true, targets: ['doc-orchestrator'], actions: ['discover', 'invoke'],
};
const keyDefaults = {
  workspaceId: 'ws_ops', revokedAt: null, supersedesKeyId: null, revokeAfter: null, description: null, suspendedReason: null,
  status: 'active' as const, rateLimitRps: 10, maxConcurrency: 5, revision: 1, grants: [grant], accessClient: 'portal-app',
};
export const workspaceKeys: Schemas['WorkspaceKey'][] = [
  {
    ...keyDefaults, id: 'key_01', lineageId: 'key_01', name: 'portal-prod-key-2026', maskedKey: 'corgi_live_••••9f2a', environment: 'prod',
    owner: '平台服務群', owningTeam: '平台服務群', createdAt: iso(-78 * day), expiresAt: iso(12 * day), lastUsedAt: iso(-5 * minute),
  },
  {
    ...keyDefaults, id: 'key_02', lineageId: 'key_02', name: 'qa-smoke-runner', maskedKey: 'corgi_test_••••3c18', environment: 'non_prod',
    owner: '品保自動化組', owningTeam: '品保自動化組', createdAt: iso(-20 * day), expiresAt: iso(90 * day), lastUsedAt: iso(-20 * minute),
  },
];

export const accessClients: Schemas['AccessClient'][] = [
  { name: '企業入口服務', accessClient: 'portal-app', enabled: true, grants: [grant] },
];

export const subprojects: Schemas['SubprojectOverview'] = {
  revision: 1, limit: 100, activeCount: 1, pendingCount: 0,
  clients: [{ accessClient: 'portal-app', name: '企業入口服務', createSubproject: true, rateLimit: 60, revision: 1 }],
  subprojects: [
    {
      id: 'prj_legal', parentProjectId: 'prj_alpha', externalProjectId: 'legal-batch-2026', name: '法務合約審查批次', status: 'AVAILABLE',
      revision: 1, configured: 1, available: 1, total: 1, workspaceId: 'ws_ops', accessClient: 'portal-app',
      permissions: { access: true, createSubproject: false, rename: true, archive: true },
      createdAt: iso(-9 * day), lastUsedAt: iso(-10 * minute),
    },
  ],
};

export const members: Schemas['WorkspaceMember'][] = [
  { userId: 'alice.super', login: 'alice.super@example.com', enabled: true, role: 'superadmin', projects: [] },
  { userId: 'bob.wsadmin', login: 'bob.wsadmin@example.com', enabled: true, role: 'workspace admin', projects: [] },
  { userId: 'carol.auditor', login: 'carol.auditor@example.com', enabled: true, role: 'audit', projects: [] },
];

export const adminUsers: Schemas['AdminUser'][] = [
  { id: 'alice.super', login: 'alice.super@example.com', directorySubject: 'cn=alice,ou=Platform,dc=example,dc=com', enabled: true, createdAt: '2026-08-01T00:00:00Z' },
  { id: 'bob.wsadmin', login: 'bob.wsadmin@example.com', directorySubject: 'cn=bob,ou=Ops,dc=example,dc=com', enabled: true, createdAt: '2026-08-10T00:00:00Z' },
  { id: 'carol.auditor', login: 'carol.auditor@example.com', directorySubject: 'cn=carol,ou=Audit,dc=example,dc=com', enabled: true, createdAt: '2026-08-15T00:00:00Z' },
];

export const auditEvents: Schemas['AuditEvent'][] = [
  { id: 'aud_01', workspaceId: 'ws_ops', projectId: 'prj_alpha', action: 'review.approved', subject: 'doc-orchestrator', actor: admin('bob.wsadmin'), outcome: 'success', at: iso(-hour) },
  { id: 'aud_02', workspaceId: 'ws_ops', action: 'issueWorkspaceKey', subject: 'portal-prod-key-2026', actor: admin('alice.super'), outcome: 'success', at: iso(-day) },
];

export const eventSubscriptions: Schemas['ConsumerEventSubscription'][] = [
  { id: 'sub_evt_01', url: 'https://events.example.com/hooks/corgi', eventTypes: ['task.updated', 'publication.changed'], workspaceId: 'ws_ops', projectId: 'prj_alpha', enabled: true },
];

export const deliveries: Schemas['ConsumerEventDelivery'][] = [
  { id: 'dlv_01', eventId: 'evt_01', status: 'delivered', attempts: 1, lastStatus: 204, nextAttemptAt: null },
];

export const costs: Schemas['AdminCostPage'] = {
  from: iso(-30 * day),
  before: iso(0),
  entries: [
    {
      at: iso(-5 * minute), workspaceId: 'ws_ops', projectId: 'prj_alpha', taskId: 'tsk_01j9x4k2', agentId: 'agt_orch',
      currency: 'USD', inputTokens: '8200', outputTokens: '1450', estimatedCostMicros: '42000',
    },
  ],
  totals: [{ currency: 'USD', entryCount: 1, inputTokens: '8200', outputTokens: '1450', estimatedCostMicros: '42000' }],
  budgets: [
    {
      workspaceId: 'ws_ops', projectId: 'prj_alpha', period: 'month', currency: 'USD', mode: 'hard', version: 1, status: 'normal',
      warningMicros: '400000000', limitMicros: '500000000', estimatedCostMicros: '128500000', heldMicros: '0',
      periodStart: iso(-20 * day), periodEnd: iso(10 * day),
    },
  ],
};

export const taskBudget: Schemas['TaskBudgetReport'] = {
  scope: 'workspace', subjectId: 'ws_ops', period: 'month', currency: 'USD', mode: 'hard', version: 1, state: 'normal',
  limitMicros: '1000000000', settledMicros: '210000000', reservedMicros: '0', from: iso(-20 * day), before: iso(10 * day),
};
