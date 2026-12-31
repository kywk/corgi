import { useId, useSyncExternalStore } from 'react';
import { NavIcon } from './brand';
import { Switch } from './components/Switch';
import { changeLocale, i18n, scope, useFailedLocale, useLocale } from './i18n';

const t = scope('shell');

type ThemeChoice = 'system' | 'light' | 'dark';
declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，負責儲存與套用。 */
    dogstackTheme?: { readonly choice: ThemeChoice; readonly dark: boolean; set(value: ThemeChoice): void };
  }
}

const themes: { id: ThemeChoice; title: string }[] = [
  { id: 'system', get title() { return t('theme.system'); } },
  { id: 'light', get title() { return t('theme.light'); } },
  { id: 'dark', get title() { return t('theme.dark'); } },
];

function subscribe(notify: () => void) {
  window.addEventListener('dogstack:theme', notify);
  return () => window.removeEventListener('dogstack:theme', notify);
}

/** 語言由語言包的 manifest.json 列出。超過三種時切換鈕放不下，改用下拉選單。 */
function Languages({ labelledBy }: { labelledBy: string }) {
  const language = useLocale();
  if (i18n.locales.length <= 3) {
    const options = i18n.locales.map(({ tag, name }) => ({ id: tag, title: name }));
    return <Switch labelledBy={labelledBy} options={options} value={language} onChange={changeLocale} />;
  }
  return (
    <select aria-labelledby={labelledBy} value={language} onChange={(event) => changeLocale(event.target.value)}>
      {i18n.locales.map(({ tag, name }) => <option key={tag} value={tag}>{name}</option>)}
    </select>
  );
}

/**
 * 語言包下載失敗時的提示，畫面維持目前語言。從選單切換時顯示在選單內，手機側欄是對話框，框外無法點選。
 * 開啟頁面時就失敗則顯示在頁面下方。
 */
export function LocaleNotice({ menu = false }: { menu?: boolean }) {
  const failed = useFailedLocale();
  if (!failed || failed.chosen !== menu) return null;
  return (
    <div role="alert" className={menu ? 'alert' : 'locale-notice alert'}>
      <span>{t('language.failed')}</span>
      <button type="button" onClick={() => changeLocale(failed.tag)}>{t('retry')}</button>
    </div>
  );
}

/** 顯示設定的各列。登入頁與「更多功能」共用，主題在上、語言在下。 */
export function Preferences() {
  const id = useId();
  const theme = useSyncExternalStore(subscribe, () => window.dogstackTheme?.choice ?? 'system', () => 'system' as const);
  return (
    <>
      <div className="ds-pref">
        <span id={id}>{t('theme')}</span>
        <Switch labelledBy={id} options={themes} value={theme} onChange={(value) => window.dogstackTheme?.set(value)} />
      </div>
      <div className="ds-pref">
        <span id={`${id}-language`}>{t('language')}</span>
        <Languages labelledBy={`${id}-language`} />
      </div>
      <LocaleNotice menu />
    </>
  );
}

/** 登入頁右上角的入口。 */
export function PreferencesButton() {
  const id = useId();
  return (
    <>
      <button type="button" className="ds-prefs-button" popoverTarget={id}>
        <NavIcon name="settings" />
        {t('display')}
      </button>
      <div className="ds-prefs" id={id} popover="auto">
        <Preferences />
      </div>
    </>
  );
}
