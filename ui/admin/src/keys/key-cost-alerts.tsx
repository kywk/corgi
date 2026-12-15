import { useEffect, useId, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { json } from '../api';
import type { AdminRequest, KeyEntry } from '../api';
import { field, TextField, useAdminAction } from '../components';

function costAlertPath(key: KeyEntry, project: string, currency: string) {
  return `/workspaces/${encodeURIComponent(key.workspaceId)}/projects/${encodeURIComponent(project)}/api-keys/${encodeURIComponent(key.lineageId)}/cost-alerts/${currency}`;
}

export function KeyCostAlertDialog({ target, request, onDismiss }: {
  target: KeyEntry; request: AdminRequest; onDismiss: () => void;
}) {
  const title = useId();
  const grants = target.grants.filter(g => g.enabled);
  const [project, setProject] = useState(grants[0]?.projectId ?? '');
  const dialog = useRef<HTMLDialogElement>(null);
  const [message, setMessage] = useState('');
  const { busy, error, reset, run } = useAdminAction();

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  function dismiss() {
    dialog.current?.close();
    onDismiss();
  }

  return <dialog className="admin-key-dialog" ref={dialog} aria-labelledby={title}
    onCancel={event => {
      event.preventDefault();
      if (!busy) dismiss();
    }}>
    <form className="ag-stack" aria-labelledby={title} onChange={() => { reset(); setMessage(''); }} onSubmit={event => {
      event.preventDefault();
      const data = new FormData(event.currentTarget);
      const currency = field(data, 'currency');
      setMessage('');
      void run(async () => {
        await request(costAlertPath(target, project, currency), json('PUT', {
          period: field(data, 'period'), warning_micros: field(data, 'warning_micros'),
        }));
        setMessage(`已儲存 ${currency} 成本警示門檻。`);
      });
    }}>
      <h1 id={title}>Key 成本警示</h1>
      <div><strong>{target.name}</strong> <code>{target.id}</code><br />譜系 ID <code>{target.lineageId}</code></div>
      <Field label="警示專案" required>{control => <select {...control} value={project} disabled={busy}
        onChange={e => setProject(e.target.value)}>
        {grants.map(g => <option key={g.projectId}>{g.projectId}</option>)}
      </select>}</Field>
      <p className="ag-hint">同一專案內依譜系共用門檻。超過門檻時會發出警示，請求仍可繼續。</p>
      <TextField label="幣別" hint="輸入三碼幣別，例如 TWD。" name="currency" pattern="[A-Z]{3}" maxLength={3}
        required readOnly={busy} autoComplete="off" autoCapitalize="characters" spellCheck={false}
        onChange={event => { event.currentTarget.value = event.currentTarget.value.toUpperCase(); }} />
      <Field label="週期（UTC）" required>{control => <select {...control} name="period" defaultValue="month" disabled={busy}>
        <option value="month">每月</option><option value="day">每日</option>
      </select>}</Field>
      <TextField label="警示門檻（微單位）" hint="輸入非負整數，1,000,000 微單位等於 1 個最小貨幣單位。"
        name="warning_micros" inputMode="numeric" pattern="[0-9]+" required readOnly={busy} />
      {error ? <Notice message={error} /> : null}
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      <div className="ag-actions">
        <Button disabled={busy} onClick={dismiss}>關閉</Button>
        <Button variant="danger-outline" disabled={busy} onClick={event => {
          const input = event.currentTarget.form?.elements.namedItem('currency');
          if (!(input instanceof HTMLInputElement) || !input.reportValidity()) return;
          const currency = input.value;
          setMessage('');
          void run(async () => {
            await request(costAlertPath(target, project, currency), { method: 'DELETE' });
            setMessage(`已移除 ${currency} 成本警示門檻。`);
          });
        }}>移除門檻</Button>
        <Button type="submit" variant="primary" disabled={busy}>{busy ? '處理中…' : '儲存門檻'}</Button>
      </div>
    </form>
  </dialog>;
}
