import { Fragment, createElement, useSyncExternalStore, type ReactNode } from 'react';

export type Locale = 'zh-TW' | 'en';
declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，負責儲存語言與同步 <html lang>。 */
    dogstackLocale?: { readonly value: Locale; set(value: Locale): void };
  }
}

/** 沒有瀏覽器（測試、靜態輸出）時使用繁體中文。 */
export const locale = (): Locale => (typeof window === 'undefined' ? undefined : window.dogstackLocale?.value) ?? 'zh-TW';

const rebuilds = new Set<() => void>();
const listeners = new Set<() => void>();
if (typeof window !== 'undefined')
  window.addEventListener('dogstack:locale', () => {
    // 先重建含文字的資料，再通知畫面重繪。
    rebuilds.forEach((rebuild) => rebuild());
    listeners.forEach((notify) => notify());
  });

/** 模組載入時建立的資料若含文字，切換語言時要重建。 */
export function rebuildOnLocale(rebuild: () => void) {
  rebuilds.add(rebuild);
}

const subscribe = (notify: () => void) => {
  listeners.add(notify);
  return () => void listeners.delete(notify);
};
/** 根元件訂閱後，切換語言會重繪整棵樹，元件狀態與輸入內容保留。 */
export const useLocale = () => useSyncExternalStore(subscribe, locale, () => 'zh-TW' as const);

/** 依語言各保留一份 Intl 格式器。 */
export function perLocale<T>(create: (locale: Locale) => T): () => T {
  const made = new Map<Locale, T>();
  return () => {
    const now = locale();
    if (!made.has(now)) made.set(now, create(now));
    return made.get(now)!;
  };
}

type Plural = { one: string; other: string };
type Message = string | Plural;
/** 英文對照表的鍵必須與中文完全相同，缺漏或多出都無法編譯。數量不同寫法不同時，依參數 n 選用單複數。 */
export type English<T> = { [K in keyof T]: Message };
type Params = Record<string, unknown>;

const plural = new Intl.PluralRules('en');
const pick = (message: Message, params?: Params) =>
  typeof message === 'string' ? message : message[plural.select(Number(params?.n)) === 'one' ? 'one' : 'other'];

export function translator<T extends Record<string, string>>(zh: T, en: English<T>) {
  type Key = keyof T & string;
  const template = (key: Key, params?: Params) => pick(locale() === 'en' ? en[key] : zh[key], params);
  const t = (key: Key, params?: Params): string =>
    template(key, params).replace(/\{(\w+)\}/g, (_, name: string) => String(params?.[name] ?? ''));
  return Object.assign(t, {
    /** 句子中夾有連結、時間或狀態標籤等元件時使用。 */
    rich(key: Key, params: Record<string, ReactNode>): ReactNode {
      const parts = template(key, params).split(/\{(\w+)\}/);
      return createElement(Fragment, null, ...parts.map((part, i) => (i % 2 ? params[part] : part)));
    },
    /** 以 API 代碼查譯文，沒有收錄時回傳 undefined。 */
    find: (code: string): string | undefined => (Object.hasOwn(zh, code) ? t(code as Key) : undefined),
    /** 同一前綴的代碼對照，依目前語言取值，順序與對照表相同。 */
    group(prefix: string): Record<string, string> {
      const keys = Object.keys(zh).filter((key) => key.startsWith(prefix)) as Key[];
      return Object.defineProperties({}, Object.fromEntries(
        keys.map((key) => [key.slice(prefix.length), { enumerable: true, get: () => t(key) }]),
      )) as Record<string, string>;
    },
    zh,
    en,
  });
}

/** 名稱接在英文句中時改為小寫開頭，專有名詞與縮寫除外。 */
export const inline = (name: string) =>
  locale() === 'en' && /^[A-Z][a-z]/.test(name) && !/^(Access Client|Agent|Card|Client ID|Harness|Upstream Agent)/.test(name)
    ? name[0].toLowerCase() + name.slice(1)
    : name;
/** 列舉多個名稱。 */
export const join = (items: string[]) => items.join(locale() === 'en' ? ', ' : '、');
