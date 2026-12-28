import type { Level, Rate, Summary, WindowRange } from './types';
export const missing = '無資料';
const decimal = new Intl.NumberFormat('zh-TW', { maximumFractionDigits: 2 });
export const number = (value?: number | null, unit = '') => (value == null ? missing : decimal.format(value) + unit);
/** 1 秒以下用毫秒，1 分鐘以下用秒，更長取最大的兩個單位。 */
export function duration(ms?: number | null) {
  if (ms == null) return missing;
  if (ms < 1000) return number(ms, ' ms');
  // 先進位再選單位，避免出現 60 秒。
  if (Math.round(ms / 10) < 6000) return number(ms / 1000, ' 秒');
  const seconds = Math.round(ms / 1000);
  const units: [number, string][] = [[86400, ' 天'], [3600, ' 小時'], [60, ' 分'], [1, ' 秒']];
  const at = units.findIndex(([size]) => seconds >= size);
  const [size, name] = units[at];
  const [next, rest] = units[at + 1];
  const tail = Math.floor((seconds % size) / next);
  return number(Math.floor(seconds / size)) + name + (tail ? ' ' + tail + rest : '');
}
export const percent = (value?: number | null) => (value == null ? missing : number(value * 100, '%'));
export const rate = (r: Rate) => (r.denominator ? percent(r.value) : missing);
export const sample = (r: Rate) => number(r.numerator) + ' / ' + number(r.denominator);
export const known = (value?: string) => (value && !value.startsWith('0001-') ? value : '');
export function clock(zone: string) {
  const format = new Intl.DateTimeFormat('sv-SE', { dateStyle: 'short', timeStyle: 'medium', timeZone: zone });
  return (value?: string) =>
    known(value) && Number.isFinite(Date.parse(value!)) ? format.format(new Date(value!)) : '未知';
}
export const period = (window: WindowRange, zone: string) => clock(zone)(window.start) + ' – ' + clock(zone)(window.end);
export const levels = { service: '外部呼叫', target: '發布目標', agent: '上游 Agent' };
export const outcomes: Record<string, string> = {
  success: '成功',
  failure: '失敗',
  execution_timeout: '執行逾時',
  attributed_offline: '異常離線',
  cancelled: '使用者取消',
  gateway_error: 'Gateway 錯誤',
  awaiting_input: '等待補件',
  queue_timeout: '排隊逾時',
  unknown: '未知',
};
const missingReasons: Record<string, string> = {
  incomplete_capacity: '部分時段沒有上游容量觀測，忙碌率與槽位無法計算',
  no_online_capacity: '期間內沒有在線的上游，無法計算忙碌率',
  unknown_update_time: '期間內沒有任務紀錄',
  unknown_rollup_coverage: '採用小時彙總，更早的歷史可能不完整',
};
export const missingReason = (code: string) => missingReasons[code] ?? code;
/** 失敗原因多半沿用結果代碼。其餘由上游回報，保留原文。 */
export const reasonText = (code?: string) => (code ? (outcomes[code] ?? code) : '');
export function metrics(s: Summary, level: Level) {
  return {
    count: level === 'agent' ? s.attempts : s.externalCalls + (level === 'target' ? s.delegations : 0),
    results: s[level],
    duration: level === 'agent' ? s.attemptDuration : s.response,
  };
}
export const unit = (level: Level) => (level === 'agent' ? '嘗試' : '呼叫');
export const basis = (level: Level) =>
  level === 'agent'
    ? '派工時計嘗試，依嘗試結束時間計算可歸因結果與執行耗時。'
    : (level === 'target' ? '含內部委派。' : '僅計外部呼叫的最終結果。') + '受理時計數，依終態時間計算結果與總響應。';
