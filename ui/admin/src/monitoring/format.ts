import type { Level, Rate, Summary, WindowRange } from './types';
export const missing = '無資料';
const decimal = new Intl.NumberFormat('zh-TW', { maximumFractionDigits: 2 });
export const number = (value?: number | null, unit = '') => (value == null ? missing : decimal.format(value) + unit);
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
