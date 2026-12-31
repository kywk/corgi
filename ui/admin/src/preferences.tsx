import { useId, useSyncExternalStore } from 'react';
import { NavIcon } from './brand';
import { Switch } from './components/Switch';

type ThemeChoice = 'system' | 'light' | 'dark';
declare global {
  interface Window {
    /** 由 public/theme.js 在畫面出現前建立，負責儲存與套用。 */
    dogstackTheme?: { readonly choice: ThemeChoice; readonly dark: boolean; set(value: ThemeChoice): void };
  }
}

const themes: { id: ThemeChoice; title: string }[] = [
  { id: 'system', title: '系統' },
  { id: 'light', title: '淺色' },
  { id: 'dark', title: '深色' },
];

function subscribe(notify: () => void) {
  window.addEventListener('dogstack:theme', notify);
  return () => window.removeEventListener('dogstack:theme', notify);
}

/** 顯示設定的各列。登入頁與「更多功能」共用，之後的語言列接在主題之後。 */
export function Preferences() {
  const id = useId();
  const theme = useSyncExternalStore(subscribe, () => window.dogstackTheme?.choice ?? 'system', () => 'system' as const);
  return (
    <div className="ds-pref">
      <span id={id}>主題</span>
      <Switch labelledBy={id} options={themes} value={theme} onChange={(value) => window.dogstackTheme?.set(value)} />
    </div>
  );
}

/** 登入頁右上角的入口。 */
export function PreferencesButton() {
  const id = useId();
  return (
    <>
      <button type="button" className="ds-prefs-button" popoverTarget={id}>
        <NavIcon name="settings" />
        顯示設定
      </button>
      <div className="ds-prefs" id={id} popover="auto">
        <Preferences />
      </div>
    </>
  );
}
