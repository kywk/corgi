import type { LeaveGuard } from '../unsaved-changes';
import { scope } from '../i18n';

const t = scope('form');

/** 表單底部：平時是取消與送出，有未儲存內容要離開時改為確認。 */
export function FormFooter({
  guard,
  busy,
  submit,
  busyText = t('working'),
  cancel = t('cancel'),
  danger = false,
  onLeave,
}: {
  guard: LeaveGuard;
  busy: boolean;
  submit: string;
  busyText?: string;
  cancel?: string;
  danger?: boolean;
  onLeave: () => void;
}) {
  if (guard.leaving)
    return (
      <footer className="modal-foot" role="alert">
        <span>{t('unsaved')}</span>
        <button type="button" className="danger" onClick={onLeave}>
          {t('discard')}
        </button>
        <button type="button" className="primary" autoFocus onClick={guard.stay}>
          {t('keepEditing')}
        </button>
      </footer>
    );
  return (
    <footer className="modal-foot">
      <button type="button" disabled={busy} onClick={guard.dismiss}>
        {cancel}
      </button>
      <button className={danger ? 'primary danger' : 'primary'} disabled={busy}>
        {busy ? busyText : submit}
      </button>
    </footer>
  );
}
