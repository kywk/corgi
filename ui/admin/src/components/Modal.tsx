import { useId, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';
import { scope } from '../i18n';

const t = scope('form');

const supportsClosedBy = typeof HTMLDialogElement !== 'undefined' && 'closedBy' in HTMLDialogElement.prototype;

/** 瀏覽器預設聚焦第一個按鈕（關閉），這裡改為第一個可填的欄位。 */
const firstField =
  '[data-autofocus], .modal-body :is(input:not([type=hidden]), select, textarea):not(:disabled), .palette input';

function clickedBackdrop(event: React.MouseEvent<HTMLDialogElement>) {
  if (event.target !== event.currentTarget) return false;
  const box = event.currentTarget.getBoundingClientRect();
  return (
    event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom
  );
}

type Variant = 'dialog' | 'drawer';

function useShown(ref: RefObject<HTMLDialogElement | null>, variant: Variant) {
  // 清理必須早於 DOM 移除：先關閉，瀏覽器才會把焦點還給開啟它的控制項。
  useLayoutEffect(() => {
    const dialog = ref.current!;
    if (!dialog.open) dialog.showModal();
    if (variant === 'dialog') dialog.querySelector<HTMLElement>(firstField)?.focus();
    return () => {
      dialog.close();
      setTimeout(() => {
        if (document.activeElement === document.body) document.getElementById('main')?.focus();
      });
    };
  }, [ref, variant]);
}

const cross = (
  <svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round">
    <path d="M6 6l12 12M18 6L6 18" />
  </svg>
);

function Heading({ id, title, subtitle, onClose }: { id: string; title: string; subtitle?: ReactNode; onClose?: () => void }) {
  return (
    <header className="modal-head">
      <div>
        <h2 id={id}>{title}</h2>
        {subtitle && <div className="modal-subtitle">{subtitle}</div>}
      </div>
      {onClose && (
        <button type="button" className="icon-button" aria-label={t('close')} onClick={onClose}>
          {cross}
        </button>
      )}
    </header>
  );
}

/**
 * 對話框與側邊抽屜共用。關閉與否由 onDismiss 決定，
 * 有未儲存內容或處理中時可以留在原處。
 */
export function Modal({
  title,
  subtitle,
  variant = 'dialog',
  wide = false,
  locked = false,
  onDismiss,
  children,
}: {
  title: string;
  subtitle?: ReactNode;
  variant?: Variant;
  wide?: boolean;
  /** 不接受 Esc 與點擊背景，例如一次性憑證尚未保存。 */
  locked?: boolean;
  onDismiss: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useShown(ref, variant);
  const dismiss = () => {
    if (!locked) onDismiss();
  };
  return (
    <dialog
      ref={ref}
      className={wide ? `${variant} wide` : variant}
      aria-labelledby={titleId}
      {...{ closedby: locked ? 'none' : 'any' }}
      onCancel={(event) => {
        if (event.target !== event.currentTarget) return;
        event.preventDefault();
        dismiss();
      }}
      onClose={(event) => {
        // 連按 Esc 時瀏覽器會強制關閉；若內容仍需保留就重新開啟。
        if (event.target !== event.currentTarget) return;
        dismiss();
        setTimeout(() => {
          if (ref.current && !ref.current.open) ref.current.showModal();
        });
      }}
      onClick={(event) => {
        if (!supportsClosedBy && clickedBackdrop(event)) dismiss();
      }}
    >
      <Heading id={titleId} title={title} subtitle={subtitle} onClose={locked ? undefined : onDismiss} />
      {children}
    </dialog>
  );
}
