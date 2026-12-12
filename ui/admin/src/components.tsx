import { useEffect, useId, useRef, useState } from 'react';
import type { InputHTMLAttributes, ReactNode, Ref, TextareaHTMLAttributes } from 'react';
import { Button, Field, Loading, Notice } from '@agent-gateway/ui';
import { AdminError, describeAdminError } from './api';

type Reader<T> = (signal: AbortSignal) => Promise<T>;
type Snapshot<T> = { read: Reader<T>; version: number; data?: T; failure?: unknown; updatedAt?: string };

export function useAdminRead<T>(read: Reader<T>, pollMs?: number, enabled = true) {
  const [snapshot, setSnapshot] = useState<Snapshot<T>>();
  const [version, setVersion] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    let active: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const refresh = async () => {
      if (active || (pollMs !== undefined && document.hidden)) return;
      clearTimeout(timer);
      const controller = new AbortController();
      active = controller;
      try {
        const data = await read(controller.signal);
        if (!controller.signal.aborted) setSnapshot({ read, version, data, updatedAt: new Date().toISOString() });
      } catch (error) {
        if (!controller.signal.aborted) setSnapshot(previous => {
          const accessLost = error instanceof AdminError && [401, 403, 404].includes(error.status);
          const last = !accessLost && previous?.read === read ? previous : undefined;
          return { read, version, data: last?.data, updatedAt: last?.updatedAt, failure: error };
        });
      } finally {
        if (!controller.signal.aborted) {
          active = undefined;
          if (pollMs !== undefined && !document.hidden) timer = setTimeout(refresh, pollMs);
        }
      }
    };
    function stop() {
      clearTimeout(timer);
      active?.abort();
      active = undefined;
    }
    function onVisibilityChange() {
      if (document.hidden) stop();
      else void refresh();
    }
    if (pollMs !== undefined) document.addEventListener('visibilitychange', onVisibilityChange);
    void refresh();
    return () => {
      if (pollMs !== undefined) document.removeEventListener('visibilitychange', onVisibilityChange);
      stop();
    };
  }, [read, version, pollMs, enabled]);

  const current = enabled && snapshot?.read === read ? snapshot : undefined;
  const failure = current?.version === version ? current.failure : undefined;
  return {
    data: current?.data,
    failure,
    error: failure ? describeAdminError(failure) : undefined,
    updatedAt: current?.updatedAt,
    loading: enabled && current?.version !== version,
    reload: () => setVersion(value => value + 1),
    replace: (data: T) => setSnapshot({ read, version, data, updatedAt: new Date().toISOString() }),
  };
}

export function ReadFeedback({ resource, label }: {
  resource: { loading: boolean; data?: unknown; error?: string; reload: () => void }; label: string;
}) {
  if (resource.error) return <Notice message={resource.error} retry={resource.reload} />;
  return resource.loading && !resource.data ? <Loading text={`正在載入${label}…`} /> : null;
}

export function useAdminAction() {
  const lock = useRef(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<unknown>();
  const reset = () => setFailure(undefined);
  async function run(action: () => Promise<void>) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    reset();
    try {
      await action();
    } catch (cause) {
      setFailure(cause);
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }
  return { busy, failure, error: failure ? describeAdminError(failure) : undefined, reset, run };
}

export function Panel({ title, actions, flush, heading: Heading = 'h2', headingRef, children }: {
  title: string; actions?: ReactNode; flush?: boolean; heading?: 'h2' | 'h3';
  headingRef?: Ref<HTMLHeadingElement>; children: ReactNode;
}) {
  const id = useId();
  return <section className="ag-panel" aria-labelledby={id}>
    <header className="ag-panel-header"><Heading id={id} ref={headingRef} tabIndex={headingRef ? -1 : undefined}>{title}</Heading>{actions}</header>
    {flush ? children : <div className="ag-panel-body">{children}</div>}
  </section>;
}

export function AdminForm({ title, submit, children, onSave, onCancel, onConflictReload, failureDetails, success, className, danger, focusOnMount, disabled }: {
  title: string; submit: string; children: ReactNode;
  onSave: (data: FormData, element: HTMLFormElement) => Promise<void>;
  onCancel?: () => void; success?: string; className?: string; danger?: boolean; focusOnMount?: boolean;
  onConflictReload?: () => void; disabled?: boolean; failureDetails?: (failure: unknown) => ReactNode;
}) {
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const { busy, error, failure, run } = useAdminAction();
  useEffect(() => {
    if (focusOnMount) heading.current?.focus();
  }, [focusOnMount]);
  return <form method="post" className={`ag-stack admin-form${className ? ` ${className}` : ''}`} aria-labelledby={id}
    onSubmit={event => {
      event.preventDefault();
      if (disabled) return;
      const form = event.currentTarget;
      const values = new FormData(form);
      void run(() => onSave(values, form));
    }}>
    <h3 id={id} ref={heading} tabIndex={focusOnMount ? -1 : undefined}>{title}</h3>
    {error ? <Notice message={error}
      retry={failure instanceof AdminError && failure.code === 'version_conflict' ? onConflictReload : undefined}
      retryLabel="查閱伺服器版本" /> : null}
    {failure ? failureDetails?.(failure) : null}
    <fieldset className="ag-stack admin-fields" disabled={busy} aria-labelledby={id}>
      {children}
      <div className="ag-actions">
        <Button type="submit" disabled={disabled} variant={danger ? 'danger-outline' : 'primary'}>{busy ? '送出中…' : submit}</Button>
        {onCancel ? <Button onClick={onCancel}>取消</Button> : null}
      </div>
    </fieldset>
    {success ? <p className="admin-success" role="status">{success}</p> : null}
  </form>;
}

export function TextField({ label, hint, required, ...props }: InputHTMLAttributes<HTMLInputElement> & {
  label: string; hint?: string;
}) {
  return <Field label={label} hint={hint} required={required}>{control => <input {...control} {...props} />}</Field>;
}

export function TextAreaField({ label, hint, required, ...props }: TextareaHTMLAttributes<HTMLTextAreaElement> & {
  label: string; hint?: string;
}) {
  return <Field label={label} hint={hint} required={required}>{control => <textarea {...control} {...props} />}</Field>;
}

export const identifier = {
  pattern: '[A-Za-z0-9][A-Za-z0-9._:\\-]{0,127}',
  maxLength: 128,
  autoCapitalize: 'none',
  spellCheck: false,
};
const identifierExpression = new RegExp('^' + identifier.pattern + '$');
export const isIdentifier = (value: string) => identifierExpression.test(value);
export const idHint = '使用英數開頭，可含英數、點、底線、冒號及連字號。';

export function field(data: FormData, name: string) {
  return String(data.get(name) ?? '');
}

export function ids(data: FormData, name: string) {
  return [...new Set(field(data, name).split(/[\s,]+/).filter(Boolean))];
}

const timestamp = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'medium' });
const utcTimestamp = new Intl.DateTimeFormat('zh-TW', { dateStyle: 'short', timeStyle: 'medium', timeZone: 'UTC' });
export function DateTime({ value, utc = false }: { value?: string | null; utc?: boolean }) {
  const parsed = value ? Date.parse(value) : Number.NaN;
  return Number.isNaN(parsed) ? <span className="ag-hint">—</span>
    : <time dateTime={value ?? undefined}>{utc ? `${utcTimestamp.format(parsed)} UTC` : timestamp.format(parsed)}</time>;
}

export function IdentifierList({ values }: { values: string[] }) {
  return values?.length ? <ul className="admin-identifiers">{values.map(value => <li key={value}><code>{value}</code></li>)}</ul> : <span className="ag-hint">—</span>;
}

export function OneTimeToken({ title, token, onDismiss }: { title: string; token: string; onDismiss: () => void }) {
  const heading = useRef<HTMLHeadingElement>(null);
  const [feedback, setFeedback] = useState('');
  useEffect(() => { heading.current?.focus(); }, [token]);
  async function copy() {
    try {
      await navigator.clipboard.writeText(token);
      setFeedback('已複製。');
    } catch {
      setFeedback('瀏覽器無法寫入剪貼簿，請選取並手動複製。');
    }
  }
  return <section className="admin-token ag-stack">
    <h3 ref={heading} tabIndex={-1}>{title}</h3>
    <p>此憑證只顯示一次。請複製到部署環境的機密設定。</p>
    <code className="admin-token-value">{token}</code>
    <div className="ag-actions"><Button compact onClick={() => { void copy(); }}>複製憑證</Button><Button compact onClick={onDismiss}>關閉憑證</Button></div>
    {feedback ? <p role="status">{feedback}</p> : null}
  </section>;
}

export { ChangeSummary, SortableList, Status, Stepper } from '@agent-gateway/ui';
export type { Change, Step } from '@agent-gateway/ui';
