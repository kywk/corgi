import { useId, useSyncExternalStore } from 'react';
import { NavIcon } from './brand';
import { useLocale, type Locale } from './i18n/locale';
import { Switch } from './components/Switch';
import { t } from './i18n/shell';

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

/** 語言名稱固定以該語言書寫。 */
const languages: { id: Locale; title: string }[] = [
  { id: 'zh-TW', title: '繁體中文' },
  { id: 'en', title: 'English' },
];

function subscribe(notify: () => void) {
  window.addEventListener('dogstack:theme', notify);
  return () => window.removeEventListener('dogstack:theme', notify);
}

/** 顯示設定的各列。登入頁與「更多功能」共用，主題在上、語言在下。 */
export function Preferences() {
  const id = useId();
  const language = useLocale();
  const theme = useSyncExternalStore(subscribe, () => window.dogstackTheme?.choice ?? 'system', () => 'system' as const);
  return (
    <>
      <div className="ds-pref">
        <span id={id}>{t('theme')}</span>
        <Switch labelledBy={id} options={themes} value={theme} onChange={(value) => window.dogstackTheme?.set(value)} />
      </div>
      <div className="ds-pref">
        <span id={`${id}-language`}>{t('language')}</span>
        <Switch labelledBy={`${id}-language`} options={languages} value={language} onChange={(value) => window.dogstackLocale?.set(value)} />
      </div>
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
