import type { Fields, Operation } from './api';
import type { NavIconName } from './brand';

export type Action = [Operation, string];
export interface Page {
  title: string;
  section?: string;
  hint?: string;
  icon: NavIconName;
  scope: 'global' | 'workspace' | 'project' | 'filter';
  list: Operation;
  collection?: string;
  columns: string[];
  actions: Action[];
  row: Action[];
  target?: 'managedAgent' | 'remoteAgent' | 'group' | 'project';
}
const review: Action = ['requestReleaseReview', '送交覆核'];
export const pages: Page[] = [
  {
    title: '工作區',
    section: 'Control Plane · 專案與授權',
    icon: 'overview',
    scope: 'global',
    list: 'listWorkspaces',
    collection: 'workspaces',
    columns: ['name', 'id', 'status'],
    actions: [['createWorkspace', '新增工作區']],
    row: [
      ['updateWorkspace', '編輯'],
      ['putWorkspaceStatus', '變更狀態'],
    ],
  },
  {
    title: '專案',
    icon: 'projects',
    scope: 'workspace',
    list: 'listProjects',
    collection: 'projects',
    target: 'project',
    columns: ['name', 'id', 'slug', 'status'],
    actions: [['createProject', '新增專案']],
    row: [['updateProject', '編輯'], ['putConsumerProjectStatus', '封存'], review],
  },
  {
    title: '子專案',
    hint: 'Subproject 持續繼承母專案的 Agent 需求與 Skill 清單。請在子專案確認配置與授權。',
    icon: 'workbench',
    scope: 'project',
    list: 'listAdminSubprojects',
    collection: 'subprojects',
    columns: ['name', 'id', 'externalProjectId', 'status'],
    actions: [
      ['updateSubprojectPolicy', '設定建立政策'],
      ['listSubprojectTransfer', '移轉紀錄'],
      ['acceptSubprojectTransfer', '接受移轉'],
      ['rejectSubprojectTransfer', '拒絕移轉'],
      ['cancelSubprojectTransfer', '取消移轉'],
    ],
    row: [
      ['adminRenameSubproject', '更名'],
      ['adminArchiveSubproject', '封存'],
      ['listSubprojectAccess', '授權清單'],
      ['createSubprojectAccess', '新增授權'],
      ['updateSubprojectAccess', '調整授權'],
      ['requestSubprojectTransfer', '移轉'],
    ],
  },
  {
    title: 'Access Client',
    icon: 'access',
    scope: 'workspace',
    list: 'listAccessClients',
    collection: 'items',
    columns: ['name', 'accessClient', 'enabled', 'grants'],
    actions: [['putAccessClient', '新增用戶端']],
    row: [
      ['putAccessClient', '調整授權'],
      ['updateSubprojectRateLimit', '子專案限流'],
      ['revokeAllClientKeys', '撤銷全部 Key'],
    ],
  },
  {
    title: 'API Key',
    icon: 'api-keys',
    scope: 'workspace',
    list: 'listWorkspaceKeys',
    collection: 'items',
    columns: ['name', 'maskedKey', 'environment', 'status', 'expiresAt'],
    actions: [['issueWorkspaceKey', '核發 Key']],
    row: [
      ['getWorkspaceKey', '詳細資料'],
      ['updateGovernedWorkspaceKey', '編輯'],
      ['rotateWorkspaceKey', '輪替'],
      ['suspendWorkspaceKey', '暫停'],
      ['resumeWorkspaceKey', '恢復'],
      ['claimWorkspaceKeyOwnership', '認領'],
      ['revokeWorkspaceKey', '撤銷'],
    ],
  },
  {
    title: '託管 Agent',
    section: '發布目標與覆核',
    icon: 'model',
    scope: 'project',
    list: 'listManagedAgents',
    target: 'managedAgent',
    columns: ['name', 'alias', 'modelId', 'enabled', 'revision'],
    actions: [['createManagedAgent', '新增 Agent']],
    row: [['updateManagedAgent', '編輯草稿'], review],
  },
  {
    title: '遠端 Agent',
    icon: 'model',
    scope: 'project',
    list: 'listRemoteAgents',
    target: 'remoteAgent',
    columns: ['name', 'alias', 'cardUrl', 'enabled', 'revision'],
    actions: [['createRemoteAgent', '新增遠端 Agent']],
    row: [['updateRemoteAgent', '編輯草稿'], review],
  },
  {
    title: '群組 Group',
    icon: 'company-agents',
    scope: 'project',
    list: 'listAgentGroups',
    target: 'group',
    columns: ['name', 'alias', 'agentIds', 'enabled', 'revision'],
    actions: [['createAgentGroup', '新增群組']],
    row: [['updateAgentGroup', '編輯草稿'], review],
  },
  {
    title: '技能 Skill',
    icon: 'agent-resources',
    scope: 'project',
    list: 'listProjectAgentResources',
    collection: 'resources',
    columns: ['name', 'slug', 'latestRevision', 'status'],
    actions: [['createProjectAgentResource', '新增技能']],
    row: [
      ['getProjectAgentResourceDraft', '檢視草稿'],
      ['putProjectAgentResourceDraft', '儲存草稿'],
      ['preflightProjectAgentResourceDraft', '預檢'],
      ['approveProjectAgentResourceDraft', '核准'],
      ['rejectProjectAgentResourceDraft', '退回'],
      ['publishProjectAgentResource', '發布'],
      ['listProjectAgentResourceVersions', '版本紀錄'],
      ['archiveProjectAgentResource', '封存'],
    ],
  },
  {
    title: '雙人覆核',
    hint: '送審人不能核准或退回自己的申請。請核對目標、版本與操作原因。',
    icon: 'release-inbox',
    scope: 'project',
    list: 'listReleaseReviews',
    columns: ['request', 'requestedBy', 'status'],
    actions: [review],
    row: [
      ['approveReleaseReview', '核准'],
      ['rejectReleaseReview', '退回'],
    ],
  },
  {
    title: '節點 Node',
    hint: 'Node 健康狀態涵蓋全平台。請搭配最近心跳與可用槽位判斷能否接收新任務。',
    section: '節點與用量',
    icon: 'nodes',
    scope: 'global',
    list: 'listNodes',
    collection: 'nodes',
    columns: ['name', 'nodeId', 'status', 'availableSlots', 'capacity', 'lastHeartbeatAt', 'enabled'],
    actions: [['createNode', '新增節點']],
    row: [
      ['updateNode', '編輯'],
      ['listNodeCredentials', '憑證清單'],
      ['issueNodeCredential', '核發憑證'],
      ['rotateNodeCredential', '輪替憑證'],
      ['revokeNodeCredential', '撤銷憑證'],
    ],
  },
  {
    title: '供應商 Provider',
    icon: 'providers',
    scope: 'global',
    list: 'listWorkbenchProviders',
    collection: 'providers',
    columns: ['name', 'id', 'kind', 'available'],
    actions: [['putWorkbenchProvider', '新增供應商']],
    row: [
      ['putWorkbenchProvider', '編輯'],
      ['listWorkbenchProviderModels', '模型'],
      ['putWorkbenchProviderModel', '模型設定'],
      ['createModelPrice', '新增費率'],
      ['syncWorkbenchProvider', '同步'],
      ['issueWorkbenchProviderCredential', '核發憑證'],
      ['rotateWorkbenchProviderCredential', '輪替憑證'],
      ['revokeWorkbenchProviderCredential', '撤銷憑證'],
    ],
  },
  {
    title: '預算',
    icon: 'shield',
    scope: 'workspace',
    list: 'listProjects',
    collection: 'projects',
    columns: ['name', 'id', 'status'],
    actions: [
      ['getTaskBudget', '查詢任務預算'],
      ['putTaskBudget', '設定任務預算'],
    ],
    row: [['putCostBudget', '設定成本預算']],
  },
  {
    title: '成本',
    icon: 'costs',
    scope: 'filter',
    list: 'listCosts',
    collection: 'entries',
    columns: ['projectId', 'currency', 'estimatedCostMicros', 'at'],
    actions: [
      ['reconcileProjectModel', '模型對帳'],
      ['reconcileRemoteUsage', '遠端用量對帳'],
    ],
    row: [],
  },
  {
    title: '事件訂閱',
    hint: 'Event Subscriptions 依授權範圍列出。可查詢投遞紀錄、重新投遞或輪替簽章金鑰。',
    section: '事件與稽核',
    icon: 'event-subscriptions',
    scope: 'global',
    list: 'listEventSubscriptions',
    columns: ['id', 'workspaceId', 'projectId', 'url', 'eventTypes', 'enabled'],
    actions: [['putConsumerEventSubscription', '新增訂閱']],
    row: [
      ['putConsumerEventSubscription', '編輯'],
      ['listConsumerEventDeliveries', '投遞紀錄'],
      ['redeliverConsumerEvent', '重新投遞'],
      ['rotateConsumerEventSecret', '輪替簽章金鑰'],
    ],
  },
  {
    title: '稽核',
    icon: 'audit',
    scope: 'filter',
    list: 'listAuditEvents',
    collection: 'events',
    columns: ['at', 'userId', 'action', 'outcome'],
    actions: [
      ['listEnterpriseAuditEvents', '搜尋事件'],
      ['createAuditCheckpoint', '建立匯出'],
      ['getAuditDelivery', '讀取匯出'],
      ['acknowledgeAuditDelivery', '確認匯出'],
    ],
    row: [],
  },
];

export function context(page: Page, scope: Fields, row: Fields): Fields {
  const values = { ...scope, ...row };
  if (page.list === 'listWorkspaces') values.workspaceId = row.id;
  if (page.list === 'listProjects' || page.list === 'listAdminSubprojects') values.projectId = row.id;
  if (page.target)
    Object.assign(values, {
      targetType: page.target,
      targetId: row.id,
      draft: row,
      agentId: row.id,
      groupId: row.id,
      expectedRevision: row.revision,
    });
  if (page.list === 'listNodes') values.id = row.nodeId;
  if (page.list === 'listWorkbenchProviders')
    Object.assign(values, { providerId: row.id, expectedVersion: row.version });
  if (page.list === 'listAccessClients') values.id = row.accessClient;
  if (page.list === 'listWorkspaceKeys') values.lineage = row.lineageId;
  if (page.list === 'listProjectAgentResources')
    Object.assign(values, { kind: 'skill', baseRevision: row.latestRevision });
  return values;
}
