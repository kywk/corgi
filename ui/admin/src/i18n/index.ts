import { Fragment, createElement, useSyncExternalStore, type ReactNode } from 'react';
import manifest from '../../locales/manifest.json';
import type api from '../../locales/zh-TW/api.json';
import type common from '../../locales/zh-TW/common.json';
import type demo from '../../locales/zh-TW/demo.json';
import type form from '../../locales/zh-TW/form.json';
import type labels from '../../locales/zh-TW/labels.json';
import type list from '../../locales/zh-TW/list.json';
import type monitoring from '../../locales/zh-TW/monitoring.json';
import type pages from '../../locales/zh-TW/pages.json';
import type rules from '../../locales/zh-TW/rules.json';
import type shell from '../../locales/zh-TW/shell.json';
import type terms from '../../locales/zh-TW/terms.json';
import type upstream from '../../locales/zh-TW/upstream.json';
import { createI18n, type Params } from './dogstack-i18n';
import { initial, load } from './packs';

/** 原文語言包，用來檢查 t() 的鍵。 */
type Source = {
  api: typeof api; common: typeof common; demo: typeof demo; form: typeof form; labels: typeof labels; list: typeof list;
  monitoring: typeof monitoring; pages: typeof pages; rules: typeof rules; shell: typeof shell; terms: typeof terms; upstream: typeof upstream;
};
declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，負責儲存語言與同步 <html lang>。 */
    dogstackLocale?: { readonly value: string; set(value: string): void };
  }
}
type Keys<N extends keyof Source> = keyof (Source[N] & Source['common']) & string;

export const i18n = createI18n({ manifest, load, initial });
export const useLocale = () => useSyncExternalStore(i18n.subscribe, () => i18n.locale, () => i18n.locale);

/** 沒有載入成功的語言，以及是否由目前的使用者從選單選取。 */
type Failure = { tag: string; chosen: boolean };
let failed: Failure | undefined;
const watchers = new Set<() => void>();
function report(failure?: Failure) {
  failed = failure;
  watchers.forEach((notify) => notify());
}
const watch = (notify: () => void) => {
  watchers.add(notify);
  return () => void watchers.delete(notify);
};
export const useFailedLocale = () => useSyncExternalStore(watch, () => failed, () => failed);
i18n.onError = () => report({ tag: globalThis.window?.dogstackLocale?.value ?? manifest.default, chosen: false });
i18n.subscribe(() => report());

/** 失敗時留在目前語言。 */
export const changeLocale = (tag: string) => i18n.set(tag).catch(() => report({ tag, chosen: true }));

/** 一個功能的文字。鍵先查該功能的檔案，再查 common.json。 */
export function scope<N extends keyof Source>(name: N) {
  const id = (key: string) => (i18n.has(`${name}.${key}`) ? `${name}.${key}` : `common.${key}`);
  const t = (key: Keys<N>, params?: Record<string, unknown>) => i18n.t(id(key), params as Params);
  return Object.assign(t, {
    /** 句子中夾有連結、時間或狀態標籤等元件時使用。 */
    rich(key: Keys<N>, params: Record<string, ReactNode>): ReactNode {
      const names = Object.keys(params);
      const text = t(key, Object.fromEntries(names.map((param, i) => [param, `\uE000${i}\uE000`])));
      return createElement(Fragment, null, ...text.split('\uE000').map((part, i) => (i % 2 ? params[names[Number(part)]] : part)));
    },
    /** 以 API 代碼查譯文，沒有收錄時回傳 undefined。 */
    find: (code: string) => (i18n.has(`${name}.${code}`) ? i18n.t(`${name}.${code}`) : undefined),
    /** 同一前綴的代碼對照，取用時才查目前語言，順序與語言包相同。 */
    group(prefix: string): Record<string, string> {
      const keys = Object.keys(initial.pack[name]).filter((key) => key.startsWith(prefix));
      return Object.defineProperties({}, Object.fromEntries(
        keys.map((key) => [key.slice(prefix.length), { enumerable: true, get: () => i18n.t(`${name}.${key}`) }]),
      )) as Record<string, string>;
    },
  });
}

const t = scope('common');

/** 模組載入時建立的資料若含文字，切換語言時要重建。 */
export const rebuildOnLocale = (rebuild: () => void) => void i18n.subscribe(rebuild);

/** 依語言各保留一份共用核心沒有提供的 Intl 格式器。 */
export function perLocale<T>(create: (locale: string) => T): () => T {
  const made = new Map<string, T>();
  return () => {
    const now = i18n.locale;
    if (!made.has(now)) made.set(now, create(now));
    return made.get(now)!;
  };
}

/** 名稱接在句中的寫法。語言包的 format.midSentence 為 lower 時改小寫開頭，format.properNouns 與縮寫除外。 */
export const inline = (name: string) =>
  t('format.midSentence') === 'lower' && /^[A-Z][a-z]/.test(name) && !t('format.properNouns').split('|').some((noun) => name.startsWith(noun))
    ? name[0].toLowerCase() + name.slice(1)
    : name;
/** 漢字後接英文名稱時補空格。 */
export const spaced = (text: string) => text.replace(/(\p{Script=Han})(?=[A-Za-z])/gu, '$1 ');
/** 列舉多個名稱。 */
export const join = (items: string[]) => items.join(t('format.listSeparator'));
