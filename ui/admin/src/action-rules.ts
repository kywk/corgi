import { ApiError, type Client, type Fields, type Operation } from './api';
import { rebuildOnLocale } from './i18n/locale';
import { t } from './i18n/rules';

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

const limitHelp = () => ({ rateLimitRps: t('zeroUnlimited'), maxConcurrency: t('zeroUnlimited') });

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
  if (!draft) throw Error(t('noDraft'));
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

const subjectHelp = () => t('subjectId');

const buildRules = (): Partial<Record<Operation, ActionRule>> => ({
  createProject: {
    done: t('createProject.done'),
    help: { slug: t('createProject.slug'), ...limitHelp() },
  },
  updateProject: { done: t('updateProject.done'), help: limitHelp() },
  createWorkspace: {
    done: t('createWorkspace.done'),
    note: t('createWorkspace.note'),
    help: { id: t('createWorkspace.id') },
  },
  updateWorkspace: { done: t('renamed') },
  putWorkspaceStatus: {
    done: t('putWorkspaceStatus.done'),
    internal: ['status'],
    note: t('putWorkspaceStatus.note'),
  },
  putConsumerProjectStatus: {
    danger: true,
    done: t('archiveProject.done'),
    fixed: { status: 'archived' },
    note: t('archiveProject.note'),
  },
  updateSubprojectPolicy: { done: t('subprojectPolicy.done'), help: { accessClient: t('subprojectPolicy.client') } },
  adminRenameSubproject: { done: t('renamed') },
  adminArchiveSubproject: {
    danger: true,
    done: t('archiveSubproject.done'),
    note: t('archiveSubproject.note'),
  },
  createSubprojectAccess: { done: t('grantAdded'), help: { denied: t('grantDenied') } },
  updateSubprojectAccess: { done: t('grantUpdated'), help: { denied: t('grantDenied') } },
  putAccessClient: {
    done: t('putAccessClient.done'),
    defaults: ({ projectId }) => ({ enabled: true, revision: 0, grants: [projectId ? { projectId, enabled: true } : {}] }),
    help: { targets: t('targets'), accessClient: t('putAccessClient.id') },
  },
  revokeAllClientKeys: {
    danger: true,
    done: t('revokeAll.done'),
    note: t('revokeAll.note'),
  },
  issueWorkspaceKey: {
    done: t('issueKey.done'),
    defaults: ({ actor, projectId }) => ({
      revision: 0,
      owner: actor,
      grants: [projectId ? { projectId, enabled: true } : {}],
    }),
    help: {
      owningTeam: t('code'),
      accessClient: t('issueKey.client'),
      targets: t('targets'),
      ...limitHelp(),
    },
  },
  updateGovernedWorkspaceKey: { done: t('updateKey.done'), help: limitHelp() },
  rotateWorkspaceKey: {
    done: t('rotateKey.done'),
    defaults: { overlapDays: 7 },
    note: t('rotateKey.note'),
    help: { overlapDays: t('rotateKey.overlap') },
  },
  suspendWorkspaceKey: { done: t('suspendKey.done'), note: t('suspendKey.note') },
  resumeWorkspaceKey: { done: t('resumeKey.done') },
  claimWorkspaceKeyOwnership: { done: t('claimKey.done'), note: t('claimKey.note') },
  revokeWorkspaceKey: { danger: true, done: t('revokeKey.done'), note: t('revokeKey.note') },
  createAgentGroup: { done: t('createGroup.done'), help: { alias: t('createGroup.alias') } },
  updateAgentGroup: { done: t('updateGroup.done'), note: t('updateGroup.note') },
  requestReleaseReview: {
    title: t('review'),
    done: t('review.done'),
    note: t('review.note'),
    help: { action: t('review.action') },
    finish: reviewedRevision,
  },
  approveReleaseReview: { done: t('approve.done'), note: t('approve.note') },
  rejectReleaseReview: { done: t('reject.done'), note: t('reject.note') },
  createProjectAgentResource: {
    done: t('createResource.done'),
    note: t('createResource.note'),
    defaults: { changeReasonCode: 'initial-draft' },
    help: { slug: t('createResource.slug'), changeReasonCode: t('code') },
  },
  putProjectAgentResourceDraft: {
    done: t('editDraft.done'),
    defaults: { changeReasonCode: 'content-update' },
    help: { changeReasonCode: t('code') },
    prepare: editableDraft,
  },
  publishProjectAgentResource: {
    done: t('publishResource.done'),
    note: t('publishResource.note'),
    prepare: publishableDraft,
  },
  archiveProjectAgentResource: {
    danger: true,
    done: t('archiveResource.done'),
    defaults: { changeReasonCode: 'retired' },
    note: t('archiveResource.note'),
  },
  revokeProjectAgentResourceVersion: {
    title: t('revokeVersion'),
    danger: true,
    done: t('revokeVersion.done'),
    defaults: { changeReasonCode: 'content-withdrawn' },
    help: { changeReasonCode: t('code') },
    note: t('revokeVersion.note'),
  },
  putWorkspaceMember: {
    done: t('putMember.done'),
    note: t('putMember.note'),
    help: { userId: t('putMember.user') },
  },
  deleteWorkspaceMember: { danger: true, done: t('deleteMember.done'), note: t('deleteMember.note') },
  createAdminUser: {
    done: t('createUser.done'),
    note: t('createUser.note'),
    help: { id: t('createUser.id'), directorySubject: t('createUser.dn') },
  },
  updateAdminUser: {
    done: t('updateUser.done'),
    note: t('updateUser.note'),
    help: { directorySubject: t('updateUser.dn') },
  },
  putTaskBudget: {
    done: t('taskBudget.done'),
    note: t('taskBudget.note'),
    defaults: { expectedVersion: 0, currency: 'TWD' },
    internal: ['expectedVersion'],
    help: { subjectId: subjectHelp(), currency: t('taskBudget.currency'), limitMicros: t('taskBudget.limit') },
    finish: taskBudgetVersion,
  },
  getTaskBudget: { defaults: { currency: 'TWD' }, help: { subjectId: subjectHelp() } },
  putCostBudget: {
    done: t('costBudget.done'),
    internal: ['expectedVersion'],
    help: { warningMicros: t('costBudget.warning'), limitMicros: t('costBudget.limit') },
    prepare: currentCostBudget,
    finish: costBudgetVersion,
  },
  rotateConsumerEventSecret: {
    done: t('rotateSecret.done'),
    note: t('rotateSecret.note'),
  },
  redeliverConsumerEvent: { done: t('redeliver.done'), note: t('redeliver.note') },
  putConsumerEventSubscription: {
    done: t('subscription.done'),
    defaults: { enabled: true },
    required: ['workspaceId', 'projectId'],
    // 所屬專案是訂閱的識別，換掉會另建一筆，因此只在新增時選擇。
    internal: ['workspaceId', 'projectId'],
    help: { url: t('subscription.url'), id: t('subscription.id') },
  },
});
/** 說明含文字，切換語言時重建。 */
export let rules = buildRules();
rebuildOnLocale(() => (rules = buildRules()));

export const internalFields = new Set([
  'revision', 'expectedRevision', 'expectedDraftVersion', 'baseRevision', 'idempotencyKey', 'targetType', 'targetId', 'kind',
]);
