import type { LeaveGuard } from '../unsaved-changes';

/** 表單底部：平時是取消與送出，有未儲存內容要離開時改為確認。 */
export function FormFooter({
  guard,
  busy,
  submit,
  busyText = '處理中…',
  cancel = '取消',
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
        <span>內容尚未儲存，要放棄嗎？</span>
        <button type="button" className="danger" onClick={onLeave}>
          放棄變更
        </button>
        <button type="button" className="primary" autoFocus onClick={guard.stay}>
          繼續編輯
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
