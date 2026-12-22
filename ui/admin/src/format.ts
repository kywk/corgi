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
  requestAgent: '申請 Agent', registerSkill: '登錄技能', registerHarness: '登錄 Harness',
  publish: '發布', enable: '啟用', disable: '停用',
  upstreamAgent: '上游 Agent', group: '群組', project: '專案', workspace: '工作區', key: 'API Key',
  parent: '母專案', child: '子專案',
  direct: '直連', outbound: '外連', manager: '工頭', worker: '工班',
  day: '每日', month: '每月', hard: '達上限即停止', soft: '達上限仍放行', shadow: '只觀察', none: '無',
  normal: '正常', warning: '接近上限', hard_limit_reached: '已達上限', shadow_limit_reached: '已超過觀察上限', unpriced: '尚無定價',
  skill: '技能', harness: 'Harness', draft: '草稿', idle: '閒置',
  bearer: 'Bearer Token', api_key_header: 'API Key 標頭', oauth2_client_credentials: 'OAuth2 用戶端憑證',
  success: '成功', failure: '失敗', failed: '失敗', denied: '拒絕', succeeded: '成功', settled: '已結算',
  reserved: '已預留', released: '已釋放', started: '執行中', unknown: '未知',
  'review.submitted': '送交覆核', 'review.approved': '核准覆核', 'review.rejected': '退回覆核',
  'publication.enabled': '啟用發布', 'publication.disabled': '停用發布', 'publication.retired': '退役發布',
  updateSubprojectPolicy: '更新子專案政策',
  createWorkspace: '新增工作區', updateWorkspace: '工作區更名', putWorkspaceStatus: '變更工作區狀態',
  'budget.warning': '預算接近上限', 'budget.exhausted': '預算用盡', 'key.cost_warning': 'Key 費用警示',
  'key.expiring': 'Key 即將到期', 'key.idle': 'Key 閒置', 'key.suspended': 'Key 已暫停', 'key.resumed': 'Key 已恢復',
  'key.revoked': 'Key 已撤銷', 'key.rotation_completed': 'Key 輪替完成', 'key.leaked': 'Key 外洩',
  'key.pending_approval': 'Key 待核准', 'key.request_decided': 'Key 申請已決定', 'key.handover_pending': 'Key 待交接',
  'review.due': '覆核即將到期', 'review.overdue': '覆核逾期', 'project.status_changed': '專案狀態變更',
};

export const term = (value: unknown): string => terms[String(value)] ?? String(value);

export type Tone = 'good' | 'warn' | 'bad' | 'muted' | 'info';
const tones: Record<Tone, string[]> = {
  good: ['active', 'approved', 'online', 'AVAILABLE', 'success', 'succeeded', 'settled', 'normal', 'delivered'],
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
