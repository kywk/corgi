import { perLocale } from '../i18n/locale';
import { t } from '../i18n/monitoring';
import type { Level, Rate, Summary, WindowRange } from './types';
export const missing = () => t('noData');
const decimal = perLocale((locale) => new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }));
export const number = (value?: number | null, unit = '') => (value == null ? missing() : decimal().format(value) + unit);
/** 1 秒以下用毫秒，1 分鐘以下用秒，更長取最大的兩個單位。 */
export function duration(ms?: number | null) {
  if (ms == null) return missing();
  if (ms < 1000) return number(ms, ' ms');
  // 先進位再選單位，避免出現 60 秒。
  if (Math.round(ms / 10) < 6000) return number(ms / 1000, t('unit.second'));
  const seconds = Math.round(ms / 1000);
  const units: [number, string][] = [[86400, t('unit.day')], [3600, t('unit.hour')], [60, t('unit.minute')], [1, t('unit.second')]];
  const at = units.findIndex(([size]) => seconds >= size);
  const [size, name] = units[at];
  const [next, rest] = units[at + 1];
  const tail = Math.floor((seconds % size) / next);
  return number(Math.floor(seconds / size)) + name + (tail ? ' ' + tail + rest : '');
}
export const percent = (value?: number | null) => (value == null ? missing() : number(value * 100, '%'));
export const rate = (r: Rate) => (r.denominator ? percent(r.value) : missing());
export const sample = (r: Rate) => number(r.numerator) + ' / ' + number(r.denominator);
export const known = (value?: string) => (value && !value.startsWith('0001-') ? value : '');
export function clock(zone: string) {
  const format = new Intl.DateTimeFormat('sv-SE', { dateStyle: 'short', timeStyle: 'medium', timeZone: zone });
  return (value?: string) =>
    known(value) && Number.isFinite(Date.parse(value!)) ? format.format(new Date(value!)) : t('unknown');
}
export const period = (window: WindowRange, zone: string) => clock(zone)(window.start) + ' – ' + clock(zone)(window.end);
export const levels = t.group('level.') as Record<Level, string>;
export const outcomes = t.group('outcome.');
const missingReasons = t.group('missing.');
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
export const unit = (level: Level) => (level === 'agent' ? t('unit.attempt') : t('unit.call'));
export const countTitle = (level: Level) => (level === 'agent' ? t('attempts') : t('calls'));
export const basis = (level: Level) => t(`basis.${level}`);
