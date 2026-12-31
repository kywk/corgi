import { useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import { message } from '../api';
import { t } from '../i18n/form';
import { term, toneOf, type Tone } from '../format';
import { inline } from '../i18n/locale';
import { Modal } from './Modal';

const statusTones: Record<Tone, string | undefined> = { good: 'success', warn: 'warning', bad: 'danger', info: 'info', muted: undefined };

export function Badge({ value, tone, children }: { value?: unknown; tone?: Tone; children?: ReactNode }) {
  return <span className="ds-status" data-tone={statusTones[tone ?? toneOf(value)]}>{children ?? term(value)}</span>;
}

export function CopyButton({ text, label = t('copy'), name }: { text: string; label?: string; name?: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  useEffect(() => {
    if (state === 'idle') return;
    const timer = setTimeout(() => setState('idle'), 2000);
    return () => clearTimeout(timer);
  }, [state]);
  const shown = { idle: label, copied: t('copied'), failed: t('copyFailed') }[state];
  return (
    <button
      type="button"
      className="copy"
      aria-label={name && state === 'idle' ? t('copyName', { name: inline(name) }) : undefined}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setState('copied');
        } catch {
          setState('failed');
        }
      }}
    >
      <span aria-live="polite">{shown}</span>
    </button>
  );
}

export function CopyLine({ label, value }: { label: string; value: string }) {
  return (
    <div className="copy-line">
      <span>{label}</span>
      <code>{value}</code>
      <CopyButton text={value} name={label} />
    </div>
  );
}

export function ErrorNotice({ error, retry }: { error: unknown; retry?: () => void }) {
  return (
    <div role="alert" className="alert">
      <span>{typeof error === 'string' ? error : message(error)}</span>
      {retry && (
        <button type="button" onClick={retry}>
          {t('retry')}
        </button>
      )}
    </div>
  );
}

export function SkeletonRows({ rows = 8 }: { rows?: number }) {
  return (
    <div className="skeleton" role="status" aria-busy="true" aria-label={t('loading')}>
      {Array.from({ length: rows }, (_, i) => (
        <span key={i} />
      ))}
    </div>
  );
}

export function Empty({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="empty ds-empty">
      <strong>{title}</strong>
      {children && <p>{children}</p>}
      {action}
    </div>
  );
}

/** 執行前確認。失敗時留在對話框顯示原因，不必重新操作。 */
export function Confirm({
  title,
  action,
  children,
  onConfirm,
  onClose,
}: {
  title: string;
  action: string;
  children: ReactNode;
  onConfirm: () => Promise<void>;
  onClose: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  return (
    <Modal title={title} onDismiss={() => !busy && onClose()}>
      <div className="modal-body">
        {children}
        {error !== undefined && <ErrorNotice error={error} />}
      </div>
      <footer className="modal-foot">
        <button type="button" data-autofocus disabled={busy} onClick={onClose}>
          {t('cancel')}
        </button>
        <button
          type="button"
          className="primary danger"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            setError(undefined);
            try {
              await onConfirm();
              onClose();
            } catch (err) {
              setError(err);
              setBusy(false);
            }
          }}
        >
          {busy ? t('working') : action}
        </button>
      </footer>
    </Modal>
  );
}

let notice = { id: 0, text: '' };
const listeners = new Set<() => void>();
export function toast(text: string) {
  notice = { id: notice.id + 1, text };
  listeners.forEach((notify) => notify());
}
const subscribe = (notify: () => void) => {
  listeners.add(notify);
  return () => void listeners.delete(notify);
};
export function Toast() {
  const { id, text } = useSyncExternalStore(subscribe, () => notice, () => notice);
  useEffect(() => {
    if (!text) return;
    const timer = setTimeout(() => toast(''), 3000);
    return () => clearTimeout(timer);
  }, [id, text]);
  return (
    <div className="toast" role="status">
      {text && <span key={id}>{text}</span>}
    </div>
  );
}
