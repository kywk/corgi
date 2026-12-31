import { t } from './i18n/common';
import { perLocale } from './i18n/locale';
import { terms } from './i18n/terms';

// 列舉、時間與金額依介面語言顯示。畫面不直接輸出 API 原始值。

export const term = (value: unknown): string => terms.find(String(value)) ?? String(value);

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

const dateTime = perLocale((locale) => new Intl.DateTimeFormat(locale, {
  year: 'numeric', month: locale === 'en' ? 'short' : '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
}));
export function formatDate(iso: unknown): string {
  const time = typeof iso === 'string' ? Date.parse(iso) : NaN;
  return Number.isNaN(time) ? '—' : dateTime().format(time);
}

const minute = 60_000;
const day = 24 * 60 * minute;
const relative = perLocale((locale) => new Intl.RelativeTimeFormat(locale, { numeric: 'auto' }));
export function formatRelative(iso: unknown, now = Date.now()): string {
  const time = typeof iso === 'string' ? Date.parse(iso) : NaN;
  if (Number.isNaN(time)) return '—';
  const distance = time - now;
  const size = Math.abs(distance);
  if (size < minute) return distance < 0 ? t('time.justNow') : t('time.soon');
  if (size < 60 * minute) return relative().format(Math.trunc(distance / minute), 'minute');
  if (size < day) return relative().format(Math.trunc(distance / (60 * minute)), 'hour');
  if (size < 60 * day) return relative().format(Math.trunc(distance / day), 'day');
  return relative().format(Math.trunc(distance / (30 * day)), 'month');
}

const amount = perLocale((locale) => new Intl.NumberFormat(locale, { maximumFractionDigits: 6 }));
/** API 以字串傳回幣別一單位的百萬分之一，避免浮點誤差。 */
export function formatMicros(micros: unknown, currency?: unknown): string {
  if (micros == null || micros === '') return '—';
  return `${currency ? `${currency} ` : ''}${amount().format(Number(micros) / 1_000_000)}`;
}

export const isTimestamp = (value: unknown): value is string =>
  typeof value === 'string' && /^\d{4}-\d{2}-\d{2}T[\d:.]+(?:Z|[+-]\d{2}:\d{2})$/.test(value);

/** 搜尋用文字同時含原始值與畫面上的譯文，兩種寫法都找得到。 */
export function searchText(value: unknown): string {
  if (value == null) return '';
  if (Array.isArray(value)) return value.map(searchText).join(' ');
  if (typeof value === 'object') return Object.values(value).map(searchText).join(' ');
  const raw = String(value);
  const shown = term(raw);
  return shown === raw ? raw : `${raw} ${shown}`;
}
