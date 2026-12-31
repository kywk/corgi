import type { Fields, Operation, Session } from './api';
import type { NavIconName } from './brand';
import { rebuildOnLocale } from './i18n/locale';
import { t } from './i18n/pages';

/** 第三欄是表單送出按鈕的文字，省略時與動作同名。 */
export type Action = [id: Operation, title: string, submit?: string];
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
const buildPages = (): Page[] => [
  {
    slug: 'workspaces',
    title: t('workspaces'),
    section: t('section.projects'),
    icon: 'overview',
    scope: 'global',
    list: 'listWorkspaces',
    collection: 'workspaces',
    columns: ['name', 'id', 'status', 'createdAt'],
    empty: t('workspaces.empty'),
    actions: [['createWorkspace', t('workspaces.create')]],
    row: [['updateWorkspace', t('rename')], ['putWorkspaceStatus', t('archive')]],
  },
  {
    slug: 'projects',
    title: t('projects'),
    icon: 'projects',
    scope: 'workspace',
    list: 'listProjects',
    collection: 'projects',
    columns: ['name', 'slug', 'status', 'createdAt'],
    empty: t('projects.empty'),
    actions: [['createProject', t('projects.create')]],
    row: [['updateProject', t('edit'), t('save')], ['putConsumerProjectStatus', t('archive')]],
  },
  {
    slug: 'subprojects',
    title: t('subprojects'),
    hint: t('subprojects.hint'),
    icon: 'workbench',
    scope: 'project',
    list: 'listAdminSubprojects',
    collection: 'subprojects',
    columns: ['name', 'externalProjectId', 'status', 'accessClient', 'lastUsedAt'],
    empty: t('subprojects.empty'),
    actions: [['updateSubprojectPolicy', t('subprojects.policy')]],
    row: [
      ['adminRenameSubproject', t('rename')],
      ['createSubprojectAccess', t('subprojects.grant')],
      ['adminArchiveSubproject', t('archive')],
    ],
    related: [
      {
        title: t('subprojects.access'),
        list: 'listSubprojectAccess',
        collection: 'grants',
        columns: ['accessClient', 'independent', 'denied', 'rename', 'archive'],
        row: [['updateSubprojectAccess', t('editGrant')]],
        empty: t('subprojects.access.empty'),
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
    empty: t('clients.empty'),
    keywords: '用戶端 授權 client',
    actions: [['putAccessClient', t('clients.create')]],
    row: [['putAccessClient', t('editGrant')], ['revokeAllClientKeys', t('clients.revokeAll')]],
  },
  {
    slug: 'keys',
    title: 'API Key',
    icon: 'api-keys',
    scope: 'workspace',
    list: 'listWorkspaceKeys',
    collection: 'items',
    columns: ['name', 'maskedKey', 'environment', 'status', 'expiresAt', 'lastUsedAt'],
    empty: t('keys.empty'),
    keywords: '金鑰 憑證 token',
    filters: [{ key: 'lifecycle', title: t('status'), options: { expiring: t('keys.expiring'), idle: t('keys.idle') } }],
    actions: [['issueWorkspaceKey', t('keys.issue')]],
    row: [
      ['updateGovernedWorkspaceKey', t('edit'), t('save')],
      ['rotateWorkspaceKey', t('rotate')],
      ['suspendWorkspaceKey', t('keys.suspend')],
      ['resumeWorkspaceKey', t('keys.resume')],
      ['claimWorkspaceKeyOwnership', t('keys.claim')],
      ['revokeWorkspaceKey', t('revoke')],
    ],
  },
  {
    slug: 'agents',
    title: t('agents'),
    section: t('section.ai'),
    icon: 'model',
    scope: 'project',
    list: 'listUpstreamAgents',
    collection: 'items',
    target: 'upstreamAgent',
    columns: ['name', 'status', 'connectionMode', 'role', 'availableSlots', 'modelProfile', 'lastSeenAt', 'published'],
    empty: t('agents.empty'),
    keywords: 'AI Manager 模型 供應商 provider direct outbound',
    filters: [
      { key: 'status', title: t('status'), options: { online: t('online'), busy: t('busy'), offline: t('offline') } },
      { key: 'connectionMode', title: t('connection'), options: { direct: t('direct'), outbound: t('outbound') } },
      { key: 'role', title: t('role'), options: { worker: t('worker'), manager: t('manager') } },
      { key: 'published', title: t('publication'), options: { true: t('published'), false: t('unpublished') } },
    ],
    actions: [['createUpstreamAgent', t('agents.create')]],
    row: [['updateUpstreamAgent', t('settings')], ['requestReleaseReview', t('review')], ['deleteUpstreamAgent', t('delete')]],
  },
  {
    slug: 'groups',
    title: t('groups'),
    icon: 'company-agents',
    scope: 'project',
    list: 'listAgentGroups',
    collection: 'items',
    target: 'group',
    columns: ['name', 'alias', 'agentIds', 'revision', 'published'],
    empty: t('groups.empty'),
    keywords: 'group',
    actions: [['createAgentGroup', t('groups.create')]],
    row: [['updateAgentGroup', t('edit'), t('save')], ['requestReleaseReview', t('review')]],
  },
  {
    slug: 'resources',
    title: t('skillsAndHarness'),
    hint: t('resources.hint'),
    limit: 200,
    icon: 'agent-resources',
    scope: 'project',
    list: 'listProjectAgentResources',
    collection: 'resources',
    columns: ['name', 'kind', 'slug', 'latestRevision', 'status', 'createdAt'],
    empty: t('resources.empty'),
    keywords: 'skill harness 技能 規則 掛載',
    filters: [{ key: 'kind', title: t('kind'), options: { skill: t('skill'), harness: 'Harness' } }],
    actions: [['createProjectAgentResource', t('resources.create')]],
    row: [
      ['putProjectAgentResourceDraft', t('resources.editDraft'), t('save')],
      ['publishProjectAgentResource', t('resources.publish')],
      ['archiveProjectAgentResource', t('archive')],
    ],
    related: [
      {
        title: t('resources.usage'),
        list: 'getProjectAgentResourceUsage',
        collection: 'items',
        columns: ['agentName', 'revision', 'serving', 'current'],
        row: [],
        empty: t('resources.usage.empty'),
      },
      {
        title: t('resources.versions'),
        list: 'listProjectAgentResourceVersions',
        collection: 'versions',
        columns: ['revision', 'status', 'publishedBy', 'publishedAt'],
        row: [['revokeProjectAgentResourceVersion', t('revoke')]],
        empty: t('resources.versions.empty'),
      },
    ],
  },
  {
    slug: 'reviews',
    title: t('reviews'),
    noun: t('reviews.noun'),
    hint: t('reviews.hint'),
    icon: 'release-inbox',
    scope: 'project',
    list: 'listReleaseReviews',
    collection: 'items',
    columns: ['request', 'requestedBy', 'requestedAt', 'status'],
    empty: t('reviews.empty'),
    keywords: 'review 發布 核准',
    filters: [{ key: 'decision', title: t('reviews.request'), options: { mine: t('reviews.mine'), pending: t('reviews.pending') } }],
    actions: [],
    row: [['approveReleaseReview', t('approve')], ['rejectReleaseReview', t('reject')]],
  },
  {
    slug: 'budgets',
    title: t('budgets'),
    section: t('section.monitoring'),
    icon: 'budget',
    scope: 'workspace',
    list: 'listProjects',
    collection: 'projects',
    columns: ['name', 'costBudgets', 'status'],
    empty: t('budgets.empty'),
    keywords: 'budget 額度',
    actions: [['putTaskBudget', t('budgets.workspace')], ['getTaskBudget', t('budgets.query')]],
    row: [['putCostBudget', t('budgets.cost')], ['putTaskBudget', t('budgets.task')], ['getTaskBudget', t('budgets.query')]],
  },
  {
    slug: 'costs',
    title: t('costs'),
    noun: t('costs.noun'),
    icon: 'costs',
    scope: 'filter',
    list: 'listCosts',
    collection: 'entries',
    columns: ['taskId', 'at', 'agentId', 'estimatedCostMicros'],
    empty: t('costs.empty'),
    keywords: 'cost 費用 用量',
    actions: [],
    row: [],
  },
  {
    slug: 'events',
    title: t('events'),
    section: t('section.system'),
    icon: 'event-subscriptions',
    scope: 'global',
    list: 'listEventSubscriptions',
    collection: 'items',
    columns: ['url', 'eventTypes', 'workspaceId', 'projectId', 'enabled'],
    empty: t('events.empty'),
    keywords: 'webhook event',
    actions: [['putConsumerEventSubscription', t('events.create')]],
    row: [['putConsumerEventSubscription', t('edit'), t('save')], ['rotateConsumerEventSecret', t('events.rotate')]],
    related: [
      {
        title: t('events.deliveries'),
        list: 'listConsumerEventDeliveries',
        collection: 'deliveries',
        columns: ['eventId', 'status', 'attempts', 'lastStatus', 'nextAttemptAt'],
        row: [['redeliverConsumerEvent', t('events.redeliver')]],
        empty: t('events.deliveries.empty'),
      },
    ],
  },
  {
    slug: 'members',
    title: t('members'),
    icon: 'members',
    scope: 'workspace',
    roles: ['superadmin', 'workspace admin'],
    list: 'listWorkspaceMembers',
    collection: 'members',
    columns: ['login', 'role', 'projects', 'enabled'],
    empty: t('members.empty'),
    keywords: 'member 角色 權限 role',
    actions: [['putWorkspaceMember', t('members.create')]],
    row: [['putWorkspaceMember', t('members.role')], ['deleteWorkspaceMember', t('remove')]],
  },
  {
    slug: 'users',
    title: t('users'),
    icon: 'lock',
    scope: 'global',
    roles: ['superadmin'],
    list: 'listAdminUsers',
    collection: 'users',
    columns: ['login', 'id', 'directorySubject', 'enabled', 'createdAt'],
    empty: t('users.empty'),
    keywords: 'user 使用者 LDAP 登入',
    actions: [['createAdminUser', t('users.create')]],
    row: [['updateAdminUser', t('edit'), t('save')]],
  },
  {
    slug: 'audit',
    title: t('audit'),
    noun: t('audit.noun'),
    limit: 200,
    icon: 'audit',
    scope: 'filter',
    list: 'listAuditEvents',
    collection: 'events',
    columns: ['action', 'subject', 'actor', 'outcome', 'at'],
    empty: t('audit.empty'),
    keywords: 'audit log',
    actions: [],
    row: [],
  },
];

const buildMonitors = () => [
  { slug: 'monitor-live', title: t('monitorLive'), icon: 'tasks', keywords: '槽位 佇列 排隊' },
  { slug: 'agent-performance', title: t('agentPerformance'), icon: 'nodes', keywords: '上游 發布目標 成功率 改派' },
  { slug: 'project-usage', title: t('projectUsage'), icon: 'usage', keywords: '呼叫量 容量 熱力圖' },
  { slug: 'task-history', title: t('taskHistory'), icon: 'history', keywords: '重試 失敗 派工 嘗試' },
] as const;
/** 標題與動作含文字，切換語言時重建。 */
export let pages = buildPages();
let monitors = buildMonitors();
rebuildOnLocale(() => {
  pages = buildPages();
  monitors = buildMonitors();
});
export type MonitorPage = ReturnType<typeof buildMonitors>[number];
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
  'requestReleaseReview',
  row.publishableRevision ? t('review.publish') : row.published ? t('review.disable') : t('review.enable'),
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
  if (page.list === 'listWorkspaces' && (archived(row) || !row.status)) return row.status ? [['putWorkspaceStatus', t('keys.resume')]] : [];
  if (closed.has(String(row.status))) return [];
  // 不能調整自己的角色。
  if (page.slug === 'members' && row.userId === actor) return [];
  const actions = offered(page.row, row);
  return page.target ? actions.map((action) => (action[0] === 'requestReleaseReview' ? reviewAction(row) : action)) : actions;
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
