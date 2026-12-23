import { ApiError, type Client, type Fields, type Operation } from './api';

/** 補上契約無法表達的操作知識：後果、預設值、不需要使用者處理的欄位。 */
export interface ActionRule {
  /** 對話框標題。按鈕文字隨資料狀態改變時使用。 */
  title?: string;
  /** 送出前需要知道的後果。 */
  note?: string;
  danger?: boolean;
  done?: string;
  defaults?: Fields | ((scope: Fields) => Fields);
  /** 固定值，不顯示。 */
  fixed?: Fields;
  /** Gateway 目前不處理或此處不適用的選填欄位。 */
  omit?: string[];
  /** 契約標為選填，但 Gateway 要求提供的欄位。 */
  required?: string[];
  help?: Record<string, string>;
  /** 已自動帶入，不需要使用者處理的欄位。 */
  internal?: string[];
  /** 開啟前讀取目前設定，避免使用者重填或手抄版本。 */
  prepare?: (client: Client, values: Fields) => Promise<Fields>;
  /** 送出前依使用者的選擇補上版本。 */
  finish?: (request: { values: Fields; body?: unknown }, prepared: Fields, client: Client) => void | Promise<void>;
}

const limitHelp = { rateLimitRps: '0 表示不限制。', maxConcurrency: '0 表示不限制。' };

async function draftOf(client: Client, values: Fields): Promise<Fields | undefined> {
  try {
    return (await client.execute('getProjectAgentResourceDraft', values)) as Fields;
  } catch (error) {
    if (error instanceof ApiError && error.problem.status === 404) return;
    throw error;
  }
}

async function editableDraft(client: Client, values: Fields): Promise<Fields> {
  const draft = await draftOf(client, values);
  if (draft) return { settings: draft.settings, expectedDraftVersion: draft.draftVersion };
  // 發布後草稿會清空，改從最新發布的版本接著編輯。
  const published = (await client.execute('getProjectAgentResourceVersion', { ...values, revision: values.baseRevision })) as Fields;
  return { settings: published.settings, expectedDraftVersion: 0 };
}

async function publishableDraft(client: Client, values: Fields): Promise<Fields> {
  const draft = await draftOf(client, values);
  if (!draft) throw Error('目前沒有草稿可以發布。請先編輯草稿。');
  return { expectedDraftVersion: draft.draftVersion };
}

async function currentCostBudget(client: Client, values: Fields): Promise<Fields> {
  const { workspaceId, projectId } = values;
  const { budgets } = (await client.execute('listCosts', { workspaceId, projectId })) as { budgets: Fields[] };
  const { currency = 'TWD', period, mode, warningMicros, limitMicros, version = 0 } = budgets[0] ?? {};
  return { currency, period, mode, warningMicros, limitMicros, expectedVersion: version, budgets };
}

/** 每個週期與幣別各有一份預算，版本也各自計算。 */
const costBudgetVersion: ActionRule['finish'] = ({ values, body }, { budgets }) => {
  const next = body as Fields;
  const current = (budgets as Fields[]).find((item) => item.period === next.period && item.currency === values.currency);
  next.expectedVersion = current?.version ?? 0;
};

/** 發布針對新版本，啟用與停用針對用戶端目前使用的版本。 */
const reviewedRevision: ActionRule['finish'] = ({ body }, { publishableRevision, publicationRevision }) => {
  const next = body as Fields;
  next.revision = (next.action === 'publish' && publishableRevision) || publicationRevision;
};

const taskBudgetVersion: ActionRule['finish'] = async ({ values, body }, _, client) => {
  const next = body as Fields;
  const { scope, subjectId, period, currency } = next;
  const query = { workspaceId: values.workspaceId, scope, subjectId, period, currency };
  next.expectedVersion = ((await client.execute('getTaskBudget', query)) as Fields).version;
};

const subjectHelp = '工作區、Key 或專案的識別碼，已帶入你選擇的對象。';
const amountHelp = '單位與 Agent 回報的費用相同。';

export const rules: Partial<Record<Operation, ActionRule>> = {
  createProject: {
    done: '已新增專案',
    help: { slug: '小寫英數與連字號，留白由系統產生。', ...limitHelp },
  },
  updateProject: { done: '已更新專案', help: limitHelp },
  createWorkspace: {
    done: '已新增工作區',
    note: '建立後你是唯一的成員。發布需要另一位管理者覆核，請到「成員」加入。',
    help: { id: '建立後不能更改。可用英數、點、底線、冒號與連字號。' },
  },
  updateWorkspace: { done: '已更名' },
  putWorkspaceStatus: {
    done: '已變更工作區狀態',
    internal: ['status'],
    note: '封存前要先封存所有專案。封存期間，這個工作區的 Key 都無法使用。',
  },
  putConsumerProjectStatus: {
    danger: true,
    done: '已封存專案',
    fixed: { status: 'archived' },
    note: '封存後，用戶端無法再呼叫這個專案，管理台也不提供還原。',
  },
  updateSubprojectPolicy: { done: '已更新建立政策', help: { accessClient: '選擇要調整建立權限的用戶端。' } },
  adminRenameSubproject: { done: '已更名' },
  adminArchiveSubproject: {
    danger: true,
    done: '已封存子專案',
    note: '封存後，用戶端無法再使用這個子專案，管理台也不提供還原。',
  },
  createSubprojectAccess: { done: '已新增授權', help: { denied: '選「是」會擋下這個用戶端，優先於其他授權。' } },
  updateSubprojectAccess: { done: '已調整授權', help: { denied: '選「是」會擋下這個用戶端，優先於其他授權。' } },
  putAccessClient: {
    done: '已儲存用戶端授權',
    defaults: ({ projectId }) => ({ enabled: true, revision: 0, grants: [projectId ? { projectId, enabled: true } : {}] }),
    help: { targets: '每行填一個發布別名，填 * 代表整個專案。', accessClient: '以 ac_ 開頭，建立後不能更改。' },
  },
  revokeAllClientKeys: {
    danger: true,
    done: '已撤銷全部 Key',
    note: '這個用戶端的所有 Key 會立即失效，使用中的服務會中斷，而且無法復原。',
  },
  issueWorkspaceKey: {
    done: '已核發 Key',
    defaults: ({ actor, projectId }) => ({
      revision: 0,
      owner: actor,
      grants: [projectId ? { projectId, enabled: true } : {}],
    }),
    help: {
      owningTeam: '英數、點、底線、冒號或連字號。',
      accessClient: '留白會建立新的用戶端。',
      targets: '每行填一個發布別名，填 * 代表整個專案。',
      ...limitHelp,
    },
  },
  updateGovernedWorkspaceKey: { done: '已更新 Key', help: limitHelp },
  rotateWorkspaceKey: {
    done: '已輪替 Key',
    defaults: { overlapDays: 7 },
    note: '會產生新的 Key。並用期間新舊 Key 都有效，期滿後舊 Key 自動失效。',
    help: { overlapDays: '填 0 會讓舊 Key 立即失效。' },
  },
  suspendWorkspaceKey: { done: '已暫停 Key', note: '暫停後呼叫會被拒絕，可以隨時恢復。' },
  resumeWorkspaceKey: { done: '已恢復 Key' },
  claimWorkspaceKeyOwnership: { done: '已認領 Key', note: '你會成為這把 Key 的持有人。' },
  revokeWorkspaceKey: { danger: true, done: '已撤銷 Key', note: '這把 Key 會立即失效，而且無法復原。' },
  createAgentGroup: { done: '已新增群組', help: { alias: '用戶端呼叫時使用的名稱。' } },
  updateAgentGroup: { done: '已更新群組', note: '成員或順序改變後要重新送審。核准前，用戶端仍使用目前發布的版本。' },
  requestReleaseReview: {
    title: '送交覆核',
    done: '已送交覆核',
    note: '另一位管理者核准後才會生效。原因會顯示給覆核人。',
    help: { action: '「發布」用於尚未核准的版本，核准後取代目前的版本。「啟用」用於恢復先前停用的版本。' },
    finish: reviewedRevision,
  },
  approveReleaseReview: { done: '已核准', note: '核准後立即生效。' },
  rejectReleaseReview: { done: '已退回', note: '申請會退回給送審人，原因會一併顯示。' },
  createProjectAgentResource: {
    done: '已建立草稿',
    note: '先存成草稿，發布後才能掛載到上游 Agent。',
    defaults: { changeReasonCode: 'initial-draft' },
    help: { slug: '小寫英數與連字號。', changeReasonCode: '英數、點、底線、冒號或連字號。' },
  },
  putProjectAgentResourceDraft: {
    done: '已儲存草稿',
    defaults: { changeReasonCode: 'content-update' },
    help: { changeReasonCode: '英數、點、底線、冒號或連字號。' },
    prepare: editableDraft,
  },
  publishProjectAgentResource: {
    done: '已發布新版本',
    note: '會把目前的草稿發布成新版本。已掛載的 Agent 沿用原本的版本，要到 Agent 的「技能與 Harness」改用新版本並送交覆核。',
    prepare: publishableDraft,
  },
  archiveProjectAgentResource: {
    danger: true,
    done: '已封存',
    defaults: { changeReasonCode: 'retired' },
    note: '封存後不能再掛載到其他 Agent，管理台也不提供還原。已掛載的 Agent 不受影響，要停止使用內容請撤銷版本。',
  },
  revokeProjectAgentResourceVersion: {
    title: '撤銷版本',
    danger: true,
    done: '已撤銷版本',
    defaults: { changeReasonCode: 'content-withdrawn' },
    help: { changeReasonCode: '英數、點、底線、冒號或連字號。' },
    note: '撤銷後無法復原。掛載這個版本的 Agent 會停止接收新任務，直到改用其他版本並通過覆核。執行中的任務會做完。',
  },
  putWorkspaceMember: {
    done: '已儲存成員',
    note: '「成員」角色只能管理下方指派的專案，其他角色涵蓋整個工作區。',
    help: { userId: '管理者帳號的識別碼，由平台管理員在「管理者帳號」建立。' },
  },
  deleteWorkspaceMember: { danger: true, done: '已移除成員', note: '對方會立即失去這個工作區與其中所有專案的權限。帳號仍保留。' },
  createAdminUser: {
    done: '已新增帳號',
    note: '建立後還沒有任何權限，請到工作區的「成員」指定角色。',
    help: { id: '會記錄在稽核中，建立後不能更改。', directorySubject: '以公司帳號登入時，用來對應這個帳號。需要先設定 LDAP。' },
  },
  updateAdminUser: {
    done: '已更新帳號',
    note: '停用會立即結束這個帳號的所有登入。',
    help: { directorySubject: '以公司帳號登入時，用來對應這個帳號。' },
  },
  putTaskBudget: {
    done: '已設定任務預算',
    note: '同一個對象、週期與幣別只有一份預算，送出後會取代原本的設定。',
    defaults: { expectedVersion: 0, currency: 'TWD' },
    internal: ['expectedVersion'],
    help: { subjectId: subjectHelp, currency: '三碼大寫幣別，例如 TWD。', limitMicros: `預算每天或每月自動重新計算，${amountHelp}` },
    finish: taskBudgetVersion,
  },
  getTaskBudget: { defaults: { currency: 'TWD' }, help: { subjectId: subjectHelp } },
  putCostBudget: {
    done: '已設定成本預算',
    internal: ['expectedVersion'],
    help: { warningMicros: `費用達到這個金額時提醒，${amountHelp}`, limitMicros: `達到後依上方設定處理，${amountHelp}` },
    prepare: currentCostBudget,
    finish: costBudgetVersion,
  },
  rotateConsumerEventSecret: {
    done: '已輪替簽章金鑰',
    note: '新金鑰只顯示一次。接下來 24 小時，每次投遞會同時附上新、舊金鑰的簽章，請在期限內讓接收端換用新金鑰。',
  },
  redeliverConsumerEvent: { done: '已排入投遞', note: '同一個事件會再送一次，事件 ID 不變。' },
  putConsumerEventSubscription: {
    done: '已儲存訂閱',
    defaults: { enabled: true },
    required: ['workspaceId', 'projectId'],
    // 所屬專案是訂閱的識別，換掉會另建一筆，因此只在新增時選擇。
    internal: ['workspaceId', 'projectId'],
    help: { url: '必須是網際網路上連得到的 HTTPS 網址，啟用時會實際連線檢查。', id: '自訂識別碼，建立後不能更改。' },
  },
};

export const internalFields = new Set([
  'revision', 'expectedRevision', 'expectedDraftVersion', 'baseRevision', 'idempotencyKey', 'targetType', 'targetId', 'kind',
]);
