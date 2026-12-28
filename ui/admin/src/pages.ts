import type { Fields, Operation, Session } from './api';
import type { NavIconName } from './brand';

export type Action = [Operation, string];
/** 詳情抽屜內附屬於單筆資料的清單。 */
export interface Related {
  title: string;
  list: Operation;
  collection: string;
  columns: string[];
  row: Action[];
  empty: string;
}
export type Role = Session['assignments'][number]['role'];
export interface Page {
  slug: string;
  title: string;
  section?: string;
  hint?: string;
  /** 首次使用時說明怎麼開始。 */
  empty: string;
  icon: NavIconName;
  scope: 'global' | 'workspace' | 'project' | 'filter';
  list: Operation;
  collection: string;
  /** 第一欄是可開啟詳情的名稱。 */
  columns: string[];
  actions: Action[];
  row: Action[];
  target?: 'upstreamAgent' | 'group';
  related?: Related[];
  /** 只有這些角色看得到這一頁。實際權限仍由 Gateway 驗證。 */
  roles?: Role[];
  keywords?: string;
  /** 清單內容的名稱，與頁名不同時使用。 */
  noun?: string;
  /** 清單一次最多回傳的筆數。 */
  limit?: number;
  filters?: Filter[];
}
/** 可放進網址的篩選條件。 */
export interface Filter {
  key: string;
  title: string;
  options: Record<string, string>;
}
const review: Action = ['requestReleaseReview', '送交覆核'];

export const pages: Page[] = [
  {
    slug: 'workspaces',
    title: '工作區',
    section: '專案管理',
    icon: 'overview',
    scope: 'global',
    list: 'listWorkspaces',
    collection: 'workspaces',
    columns: ['name', 'id', 'status', 'createdAt'],
    empty: '你的帳號還沒有加入任何工作區。請聯絡平台管理員授權。',
    actions: [['createWorkspace', '新增工作區']],
    row: [['updateWorkspace', '更名'], ['putWorkspaceStatus', '封存']],
  },
  {
    slug: 'projects',
    title: '專案',
    icon: 'projects',
    scope: 'workspace',
    list: 'listProjects',
    collection: 'projects',
    columns: ['name', 'slug', 'status', 'createdAt'],
    empty: '新增第一個專案後，就能加入上游 Agent 並授權用戶端呼叫。',
    actions: [['createProject', '新增專案']],
    row: [['updateProject', '編輯'], ['putConsumerProjectStatus', '封存']],
  },
  {
    slug: 'subprojects',
    title: '子專案',
    hint: '子專案沿用母專案的 Agent 需求與技能清單，授權則各自管理。',
    icon: 'workbench',
    scope: 'project',
    list: 'listAdminSubprojects',
    collection: 'subprojects',
    columns: ['name', 'externalProjectId', 'status', 'accessClient', 'lastUsedAt'],
    empty: '子專案由用戶端透過 API 建立。先設定建立政策，允許指定的用戶端建立。',
    actions: [['updateSubprojectPolicy', '設定建立政策']],
    row: [
      ['adminRenameSubproject', '更名'],
      ['createSubprojectAccess', '新增授權'],
      ['adminArchiveSubproject', '封存'],
    ],
    related: [
      {
        title: '用戶端授權',
        list: 'listSubprojectAccess',
        collection: 'grants',
        columns: ['accessClient', 'independent', 'denied', 'rename', 'archive'],
        row: [['updateSubprojectAccess', '調整授權']],
        empty: '沒有另外設定授權，目前沿用母專案的授權。',
      },
    ],
  },
  {
    slug: 'clients',
    title: 'Access Client',
    icon: 'access',
    scope: 'workspace',
    list: 'listAccessClients',
    collection: 'items',
    columns: ['name', 'accessClient', 'enabled', 'grants'],
    empty: '新增用戶端並授權專案後，就能替它核發 API Key。',
    keywords: '用戶端 授權 client',
    actions: [['putAccessClient', '新增用戶端']],
    row: [['putAccessClient', '調整授權'], ['revokeAllClientKeys', '撤銷全部 Key']],
  },
  {
    slug: 'keys',
    title: 'API Key',
    icon: 'api-keys',
    scope: 'workspace',
    list: 'listWorkspaceKeys',
    collection: 'items',
    columns: ['name', 'maskedKey', 'environment', 'status', 'expiresAt', 'lastUsedAt'],
    empty: '核發第一把 Key 後，用戶端就能呼叫已授權的專案。',
    keywords: '金鑰 憑證 token',
    filters: [{ key: 'lifecycle', title: '狀態', options: { expiring: '30 天內到期', idle: '閒置暫停' } }],
    actions: [['issueWorkspaceKey', '核發 Key']],
    row: [
      ['updateGovernedWorkspaceKey', '編輯'],
      ['rotateWorkspaceKey', '輪替'],
      ['suspendWorkspaceKey', '暫停'],
      ['resumeWorkspaceKey', '恢復'],
      ['claimWorkspaceKeyOwnership', '認領'],
      ['revokeWorkspaceKey', '撤銷'],
    ],
  },
  {
    slug: 'agents',
    title: '上游 Agent',
    section: 'AI 管理',
    icon: 'model',
    scope: 'project',
    list: 'listUpstreamAgents',
    collection: 'items',
    target: 'upstreamAgent',
    columns: ['name', 'status', 'connectionMode', 'role', 'availableSlots', 'modelProfile', 'lastSeenAt', 'published'],
    empty: '新增上游 Agent，再送交另一位管理者覆核，用戶端就能呼叫。',
    keywords: 'AI Manager 模型 供應商 provider direct outbound',
    filters: [
      { key: 'status', title: '狀態', options: { online: '在線', busy: '忙碌', offline: '離線' } },
      { key: 'connectionMode', title: '連線方式', options: { direct: '直連', outbound: '外連' } },
      { key: 'role', title: '角色', options: { worker: '工班', manager: '工頭' } },
      { key: 'published', title: '發布狀態', options: { true: '已發布', false: '未發布' } },
    ],
    actions: [['createUpstreamAgent', '新增上游 Agent']],
    row: [['updateUpstreamAgent', '設定'], review, ['deleteUpstreamAgent', '刪除']],
  },
  {
    slug: 'groups',
    title: '群組',
    icon: 'company-agents',
    scope: 'project',
    list: 'listAgentGroups',
    collection: 'items',
    target: 'group',
    columns: ['name', 'alias', 'agentIds', 'revision', 'published'],
    empty: '把多個上游 Agent 組成群組，用戶端以同一個別名呼叫。',
    keywords: 'group',
    actions: [['createAgentGroup', '新增群組']],
    row: [['updateAgentGroup', '編輯'], review],
  },
  {
    slug: 'resources',
    title: '技能與 Harness',
    hint: '技能說明能力，Harness 規定執行方式。發布後，到上游 Agent 掛載指定的版本。',
    limit: 200,
    icon: 'agent-resources',
    scope: 'project',
    list: 'listProjectAgentResources',
    collection: 'resources',
    columns: ['name', 'kind', 'slug', 'latestRevision', 'status', 'createdAt'],
    empty: '新增並發布後，就能掛載到上游 Agent，派工時一併送出。',
    keywords: 'skill harness 技能 規則 掛載',
    filters: [{ key: 'kind', title: '類型', options: { skill: '技能', harness: 'Harness' } }],
    actions: [['createProjectAgentResource', '新增技能或 Harness']],
    row: [
      ['putProjectAgentResourceDraft', '編輯草稿'],
      ['publishProjectAgentResource', '發布草稿'],
      ['archiveProjectAgentResource', '封存'],
    ],
    related: [
      {
        title: '使用中的 Agent',
        list: 'getProjectAgentResourceUsage',
        collection: 'items',
        columns: ['agentName', 'revision', 'serving', 'current'],
        row: [],
        empty: '還沒有 Agent 掛載。',
      },
      {
        title: '已發布版本',
        list: 'listProjectAgentResourceVersions',
        collection: 'versions',
        columns: ['revision', 'status', 'publishedBy', 'publishedAt'],
        row: [['revokeProjectAgentResourceVersion', '撤銷']],
        empty: '尚未發布任何版本。',
      },
    ],
  },
  {
    slug: 'reviews',
    title: '雙人覆核',
    noun: '覆核申請',
    hint: '發布與啟停需要另一位管理者決定，送審人不能覆核自己的申請。',
    icon: 'release-inbox',
    scope: 'project',
    list: 'listReleaseReviews',
    collection: 'items',
    columns: ['request', 'requestedBy', 'requestedAt', 'status'],
    empty: '從上游 Agent 或群組送交覆核後，申請會出現在這裡。',
    keywords: 'review 發布 核准',
    filters: [{ key: 'decision', title: '申請', options: { mine: '待我決定', pending: '所有待覆核' } }],
    actions: [],
    row: [['approveReleaseReview', '核准'], ['rejectReleaseReview', '退回']],
  },
  {
    slug: 'budgets',
    title: '預算',
    section: '監控與分析',
    icon: 'budget',
    scope: 'workspace',
    list: 'listProjects',
    collection: 'projects',
    columns: ['name', 'costBudgets', 'status'],
    empty: '新增專案後，就能設定成本上限。',
    keywords: 'budget 額度',
    actions: [['putTaskBudget', '設定工作區預算'], ['getTaskBudget', '查詢任務預算']],
    row: [['putCostBudget', '設定成本預算'], ['putTaskBudget', '設定任務預算'], ['getTaskBudget', '查詢任務預算']],
  },
  {
    slug: 'costs',
    title: '成本',
    noun: '費用紀錄',
    icon: 'costs',
    scope: 'filter',
    list: 'listCosts',
    collection: 'entries',
    columns: ['taskId', 'at', 'agentId', 'estimatedCostMicros'],
    empty: '這段期間沒有費用紀錄。任務執行後，費用會列在這裡。',
    keywords: 'cost 費用 用量',
    actions: [],
    row: [],
  },
  {
    slug: 'events',
    title: '事件訂閱',
    section: '系統管理',
    icon: 'event-subscriptions',
    scope: 'global',
    list: 'listEventSubscriptions',
    collection: 'items',
    columns: ['url', 'eventTypes', 'workspaceId', 'projectId', 'enabled'],
    empty: '新增訂閱後，Gateway 會把任務狀態與發布變更送到指定網址。',
    keywords: 'webhook event',
    actions: [['putConsumerEventSubscription', '新增訂閱']],
    row: [['putConsumerEventSubscription', '編輯'], ['rotateConsumerEventSecret', '輪替簽章金鑰']],
    related: [
      {
        title: '最近的投遞',
        list: 'listConsumerEventDeliveries',
        collection: 'deliveries',
        columns: ['eventId', 'status', 'attempts', 'lastStatus', 'nextAttemptAt'],
        row: [['redeliverConsumerEvent', '重新投遞']],
        empty: '還沒有事件送到這個訂閱。',
      },
    ],
  },
  {
    slug: 'members',
    title: '成員',
    icon: 'members',
    scope: 'workspace',
    roles: ['superadmin', 'workspace admin'],
    list: 'listWorkspaceMembers',
    collection: 'members',
    columns: ['login', 'role', 'projects', 'enabled'],
    empty: '加入成員並指定角色後，對方就能管理這個工作區。',
    keywords: 'member 角色 權限 role',
    actions: [['putWorkspaceMember', '加入成員']],
    row: [['putWorkspaceMember', '調整角色'], ['deleteWorkspaceMember', '移除']],
  },
  {
    slug: 'users',
    title: '管理者帳號',
    icon: 'lock',
    scope: 'global',
    roles: ['superadmin'],
    list: 'listAdminUsers',
    collection: 'users',
    columns: ['login', 'id', 'directorySubject', 'enabled', 'createdAt'],
    empty: '建立帳號後，再到各工作區的「成員」指定角色。',
    keywords: 'user 使用者 LDAP 登入',
    actions: [['createAdminUser', '新增帳號']],
    row: [['updateAdminUser', '編輯']],
  },
  {
    slug: 'audit',
    title: '稽核',
    noun: '稽核紀錄',
    limit: 200,
    icon: 'audit',
    scope: 'filter',
    list: 'listAuditEvents',
    collection: 'events',
    columns: ['action', 'subject', 'actor', 'outcome', 'at'],
    empty: '這個範圍還沒有稽核事件。管理變更、送審與覆核都會留下紀錄。',
    keywords: 'audit log',
    actions: [],
    row: [],
  },
];

const monitors = [
  { slug: 'monitor-live', title: '即時監控', icon: 'tasks', keywords: '槽位 佇列 排隊' },
  { slug: 'agent-performance', title: 'Agent 效能', icon: 'nodes', keywords: '上游 發布目標 成功率 改派' },
  { slug: 'project-usage', title: '專案使用分析', icon: 'usage', keywords: '呼叫量 容量 熱力圖' },
  { slug: 'task-history', title: '任務歷程', icon: 'history', keywords: '重試 失敗 派工 嘗試' },
] as const;
export type MonitorPage = typeof monitors[number];
export type NavigationPage = Page | (MonitorPage & { section?: string });

/** 依登入者的角色列出看得到的頁面。 */
export const pagesFor = ({ assignments }: Pick<Session, 'assignments'>) =>
  pages.filter(({ roles }) => !roles || assignments.some(({ role }) => roles.includes(role)))
    .flatMap<NavigationPage>((page) => page.slug === 'costs' ? [page, ...monitors] : [page]);

/** 每筆資料的識別碼，用於網址定位與 React key。 */
export function rowId(page: Page, row: Fields): string {
  const key = { clients: 'accessClient', keys: 'lineageId', resources: 'resourceId', reviews: 'reviewId', members: 'userId' }[page.slug];
  return String(row[key ?? 'id'] ?? `${row.taskId}:${row.attemptId ?? ''}:${row.at}`);
}

const archived = (row: Fields) => row.status === 'archived';

export function context(page: Page, scope: Fields, row: Fields): Fields {
  const values = { ...scope, ...row };
  if (page.list === 'listProjects' || page.list === 'listAdminSubprojects') values.projectId = row.id;
  // 狀態欄帶入要切換成的狀態。
  if (page.list === 'listWorkspaces') Object.assign(values, { workspaceId: row.id, status: archived(row) ? 'active' : 'archived' });
  if (page.slug === 'budgets')
    Object.assign(values, row.id ? { scope: 'parent', subjectId: row.id } : { scope: 'workspace', subjectId: scope.workspaceId });
  if (page.target)
    Object.assign(values, {
      targetType: page.target,
      targetId: row.id,
      action: row.publishableRevision ? 'publish' : row.published ? 'disable' : 'enable',
      revision: row.publishableRevision ?? row.publicationRevision,
      draft: row,
      agentId: row.id,
      groupId: row.id,
      expectedRevision: row.revision,
    });
  if (page.list === 'listWorkspaceKeys') values.lineage = row.lineageId;
  if (page.list === 'listProjectAgentResources')
    values.baseRevision = row.latestRevision ?? 0;
  if (page.slug === 'users') values.userId = row.id;
  return values;
}

/** 送審按鈕直接寫明會申請什麼，與 context() 帶入的動作一致。 */
export const reviewAction = (row: { published?: unknown; publishableRevision?: unknown }): Action => [
  review[0],
  row.publishableRevision ? '送審發布' : row.published ? '申請停用' : '申請啟用',
];

const offeredWhen: Partial<Record<Operation, (row: Fields) => boolean>> = {
  rotateWorkspaceKey: (row) => row.status === 'active',
  suspendWorkspaceKey: (row) => row.status === 'active',
  resumeWorkspaceKey: (row) => row.status === 'suspended',
  revokeProjectAgentResourceVersion: (row) => row.status === 'published',
};
const offered = (actions: Action[], row: Fields) => actions.filter(([id]) => offeredWhen[id]?.(row) ?? true);
export const relatedActions = ({ row: actions }: Related, row: Fields) => offered(actions, row);
const closed = new Set(['archived', 'ARCHIVED', 'revoked']);

/** 只列出這筆資料此刻做得到的動作。實際權限仍由 Gateway 驗證。 */
export function availableActions(page: Page, row: Fields, actor: string): Action[] {
  if (page.list === 'listReleaseReviews')
    return row.status === 'pending' && row.requestedBy !== actor ? page.row : [];
  // 只有管理角色拿得到工作區狀態，其他人沒有可用的動作。
  if (page.list === 'listWorkspaces' && (archived(row) || !row.status)) return row.status ? [['putWorkspaceStatus', '恢復']] : [];
  if (closed.has(String(row.status))) return [];
  // 不能調整自己的角色。
  if (page.slug === 'members' && row.userId === actor) return [];
  const actions = offered(page.row, row);
  return page.target ? actions.map((action) => (action === review ? reviewAction(row) : action)) : actions;
}

/** 對話框、抽屜與選單標示單筆資料時使用的名稱。 */
export const rowTitle = (row: Fields) => {
  const request = row.request as Fields | undefined;
  return String(row.name ?? row.login ?? request?.targetId ?? row.accessClient ?? row.url ?? row.taskId ?? row.subject ?? row.id);
};

const dangerous = new Set([
  'putConsumerProjectStatus', 'adminArchiveSubproject', 'revokeAllClientKeys', 'revokeWorkspaceKey',
  'archiveProjectAgentResource', 'revokeProjectAgentResourceVersion', 'deleteUpstreamAgent', 'deleteWorkspaceMember',
]);
export const isDanger = ([id]: Action) => dangerous.has(id);
