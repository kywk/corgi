// 列舉、時間與金額的中文顯示。畫面不直接輸出 API 原始值。
const terms: Record<string, string> = {
  active: '啟用中', suspended: '已暫停', expired: '已到期', revoked: '已撤銷', archived: '已封存',
  pending: '待覆核', approved: '已核准', rejected: '已退回',
  delivered: '已送達', dead: '已放棄',
  online: '在線', busy: '忙碌', offline: '離線',
  ARCHIVED: '已封存', SUSPENDED: '已暫停', AVAILABLE: '可使用', PARTIALLY_AVAILABLE: '部分可用',
  PENDING_CONFIGURATION: '待設定', UNAVAILABLE: '無法使用',
  prod: '正式', non_prod: '非正式',
  discover: '探索', invoke: '呼叫', read: '讀取結果', resume: '續接', cancel: '取消',
  publish: '發布', enable: '啟用', disable: '停用',
  upstreamAgent: '上游 Agent', group: '群組', project: '專案', workspace: '工作區', key: 'API Key',
  parent: '母專案', child: '子專案',
  human: '管理者', consumer: '用戶端', system: '系統',
  direct: '直連', outbound: '外連', manager: '工頭', worker: '工班',
  day: '每日', month: '每月', hard: '達上限即停止', soft: '達上限仍放行', shadow: '只觀察', none: '無',
  normal: '正常', warning: '接近上限', hard_limit_reached: '已達上限', shadow_limit_reached: '已超過觀察上限', unpriced: '尚無定價',
  superadmin: '平台管理員', 'workspace admin': '工作區管理員', audit: '稽核', member: '成員', 'project admin': '專案管理員',
  published: '已發布', skill: '技能', harness: 'Harness', draft: '草稿', idle: '閒置',
  bearer: 'Bearer Token', api_key_header: 'API Key 標頭', oauth2_client_credentials: 'OAuth2 用戶端憑證',
  success: '成功', failure: '失敗', failed: '失敗', denied: '拒絕', succeeded: '成功', settled: '已結算',
  reserved: '已預留', released: '已釋放', started: '執行中', unknown: '未知',
  'review.submitted': '送交覆核', 'review.approved': '核准覆核', 'review.rejected': '退回覆核',
  'publication.enabled': '啟用發布', 'publication.disabled': '停用發布', 'publication.retired': '退役發布',
  createWorkspace: '新增工作區', updateWorkspace: '工作區更名', putWorkspaceStatus: '變更工作區狀態',
  createProject: '新增專案', updateProject: '編輯專案', putConsumerProjectStatus: '變更專案狀態',
  createSubproject: '用戶端建立子專案', renameSubproject: '用戶端更名子專案', archiveSubproject: '用戶端封存子專案',
  adminRenameSubproject: '子專案更名', adminArchiveSubproject: '封存子專案', updateSubprojectPolicy: '更新子專案政策',
  createSubprojectAccess: '新增子專案授權', updateSubprojectAccess: '調整子專案授權',
  putAccessClient: '設定用戶端', revokeAllClientKeys: '撤銷用戶端全部 Key',
  issueWorkspaceKey: '核發 Key', updateGovernedWorkspaceKey: '編輯 Key', claimWorkspaceKeyOwnership: '認領 Key',
  rotateWorkspaceKey: '輪替 Key', suspendWorkspaceKey: '暫停 Key', resumeWorkspaceKey: '恢復 Key', revokeWorkspaceKey: '撤銷 Key',
  createUpstreamAgent: '新增上游 Agent', updateUpstreamAgent: '變更上游 Agent', deleteUpstreamAgent: '刪除上游 Agent',
  issueUpstreamAgentCredential: '核發 Agent 憑證', rotateUpstreamAgentCredential: '輪替 Agent 憑證', revokeUpstreamAgentCredential: '撤銷 Agent 憑證',
  'upstreamAgent.cardDrifted': 'Agent Card 與核准版本不同', 'upstreamAgent.cardRestored': 'Agent Card 恢復一致',
  createAgentGroup: '新增群組', updateAgentGroup: '編輯群組',
  createProjectAgentResource: '新增技能或 Harness', putProjectAgentResourceDraft: '編輯技能或 Harness 草稿', publishProjectAgentResource: '發布技能或 Harness',
  archiveProjectAgentResource: '封存技能或 Harness', revokeProjectAgentResourceVersion: '撤銷技能或 Harness 版本',
  createAdmin: '建立第一位管理者', createAdminUser: '新增管理者帳號', updateAdminUser: '變更管理者帳號',
  putWorkspaceMember: '設定成員角色', deleteWorkspaceMember: '移除成員',
  loginAdminSession: '以管理權杖登入', loginAdminLDAP: '以公司帳號登入', logoutAdminSession: '登出', 'login.blocked': '登入失敗過多，暫時封鎖',
  putTaskBudget: '設定任務預算', putCostBudget: '設定成本預算',
  putConsumerEventSubscription: '設定事件訂閱', rotateConsumerEventSecret: '輪替簽章金鑰', redeliverConsumerEvent: '重新投遞事件',
  'task.updated': '任務狀態更新', 'publication.changed': '發布版本變更',
};

export const term = (value: unknown): string => terms[String(value)] ?? String(value);

export type Tone = 'good' | 'warn' | 'bad' | 'muted' | 'info';
const tones: Record<Tone, string[]> = {
  good: ['active', 'published', 'approved', 'online', 'AVAILABLE', 'success', 'succeeded', 'settled', 'normal', 'delivered'],
  warn: ['pending', 'busy', 'suspended', 'SUSPENDED', 'PENDING_CONFIGURATION', 'PARTIALLY_AVAILABLE', 'warning', 'draft', 'shadow_limit_reached'],
  bad: ['expired', 'revoked', 'rejected', 'offline', 'UNAVAILABLE', 'failure', 'failed', 'denied', 'hard_limit_reached', 'dead'],
  info: ['direct', 'outbound', 'prod'],
  muted: [],
};
export const toneOf = (value: unknown): Tone =>
  (Object.keys(tones) as Tone[]).find((tone) => tones[tone].includes(String(value))) ?? 'muted';

const dateTime = new Intl.DateTimeFormat('zh-TW', {
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
});
export function formatDate(iso: unknown): string {
  const time = typeof iso === 'string' ? Date.parse(iso) : NaN;
  return Number.isNaN(time) ? '—' : dateTime.format(time);
}

const minute = 60_000;
const day = 24 * 60 * minute;
const relative = new Intl.RelativeTimeFormat('zh-TW', { numeric: 'auto' });
export function formatRelative(iso: unknown, now = Date.now()): string {
  const time = typeof iso === 'string' ? Date.parse(iso) : NaN;
  if (Number.isNaN(time)) return '—';
  const distance = time - now;
  const size = Math.abs(distance);
  if (size < minute) return distance < 0 ? '剛剛' : '即將';
  if (size < 60 * minute) return relative.format(Math.trunc(distance / minute), 'minute');
  if (size < day) return relative.format(Math.trunc(distance / (60 * minute)), 'hour');
  if (size < 60 * day) return relative.format(Math.trunc(distance / day), 'day');
  return relative.format(Math.trunc(distance / (30 * day)), 'month');
}

const amount = new Intl.NumberFormat('zh-TW', { maximumFractionDigits: 6 });
/** API 以字串傳回幣別一單位的百萬分之一，避免浮點誤差。 */
export function formatMicros(micros: unknown, currency?: unknown): string {
  if (micros == null || micros === '') return '—';
  return `${currency ? `${currency} ` : ''}${amount.format(Number(micros) / 1_000_000)}`;
}

export const isTimestamp = (value: unknown): value is string =>
  typeof value === 'string' && /^\d{4}-\d{2}-\d{2}T[\d:.]+(?:Z|[+-]\d{2}:\d{2})$/.test(value);

/** 搜尋用文字同時含原始值與中文，兩種寫法都找得到。 */
export function searchText(value: unknown): string {
  if (value == null) return '';
  if (Array.isArray(value)) return value.map(searchText).join(' ');
  if (typeof value === 'object') return Object.values(value).map(searchText).join(' ');
  const raw = String(value);
  const shown = term(raw);
  return shown === raw ? raw : `${raw} ${shown}`;
}
