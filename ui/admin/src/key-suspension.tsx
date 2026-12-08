import { useEffect, useId, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { json } from './api';
import type { AdminRequest, AdminSession, KeyEntry } from './api';
import { useAdminAction } from './components';
import { hasGrant, platformRoles } from './enterprise/model';
import { workbenchAction, workbenchScopesForLegacy } from './workbench-auth';

const suspendPermission = 'key.suspend';

export function canSuspendProjectKey(session: AdminSession, key: KeyEntry) {
  const project = { project_id: key.project_id };
  const grants = session.grants ?? [];
  if (hasGrant(grants, platformRoles, project) || workbenchAction(session, suspendPermission)) return true;
  return key.role === 'project' && key.workspace_ids.length > 0 && key.workspace_ids.every(workspace_id => {
    const scope = { ...project, workspace_id };
    return hasGrant(grants, platformRoles, scope) ||
      workbenchScopesForLegacy(session, scope).some(mapped => workbenchAction(session, suspendPermission, mapped));
  });
}

export function KeySuspensionDialog({ entry, request, onSaved, onDismiss }: {
  entry: KeyEntry; request: AdminRequest; onSaved: (updated: KeyEntry) => void; onDismiss: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const reasonInput = useRef<HTMLTextAreaElement>(null);
  const [invalidReason, setInvalidReason] = useState(false);
  const { busy, error, run } = useAdminAction();
  const paused = entry.status === 'suspended';
  const action = paused ? 'resume' : 'suspend';
  const label = paused ? '恢復' : '暫停';
  const path = `/projects/${encodeURIComponent(entry.project_id)}/keys/${encodeURIComponent(entry.id)}/${action}`;

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  function dismiss() {
    dialog.current?.close();
    onDismiss();
  }

  return <dialog className="admin-key-dialog" ref={dialog} aria-labelledby={title} onCancel={event => {
    event.preventDefault();
    if (!busy) dismiss();
  }}>
    <form className="ag-stack" method="post" onSubmit={event => {
      event.preventDefault();
      const input = reasonInput.current;
      if (!input) return;
      const reason = input.value.trim();
      if (!reason) {
        input.setCustomValidity('請填寫原因。');
        input.reportValidity();
        return;
      }
      void run(async () => {
        const updated = await request<KeyEntry>(path, json('POST', { reason }));
        dismiss();
        onSaved(updated);
      });
    }}>
      <h1 id={title}>{label} Key</h1>
      <p><strong>{entry.name}</strong> <code>{entry.id}</code></p>
      {paused ? <p>恢復後，宿主可用同一支 Key 送出請求。</p>
        : <p>暫停會拒絕這支 Key 的新請求。執行中的任務可繼續完成。</p>}
      <Field label="原因" required error={invalidReason ? '請填寫原因。' : undefined}>{control =>
        <textarea {...control} ref={reasonInput} name="reason" rows={3} autoFocus readOnly={busy}
          aria-invalid={invalidReason} onInvalid={() => setInvalidReason(true)} onInput={event => {
            event.currentTarget.setCustomValidity('');
            setInvalidReason(false);
          }} />}
      </Field>
      {error ? <Notice message={error} /> : null}
      <div className="ag-actions">
        <Button disabled={busy} onClick={dismiss}>取消</Button>
        <Button type="submit" variant="primary" disabled={busy}>{busy ? '處理中…' : `確認${label}`}</Button>
      </div>
    </form>
  </dialog>;
}
