import { useEffect, useId, useRef } from 'react';
import { Button, Notice } from '@agent-gateway/ui';
import { AdminError, json } from '../api';
import type { AdminRequest, KeyEntry } from '../api';
import { field, identifier, TextField, useAdminAction } from '../components';

export function isPendingKeyHandover(key: KeyEntry) {
  return !key.revoked_at && key.status !== 'expired' && key.status !== 'revoked' &&
    (key.handover_state === 'pending' || key.handover_state === 'suspended_pending');
}

export function KeyHandoverDialog({ entry, request, onClaimed, onDismiss, onReload }: {
  entry: KeyEntry; request: AdminRequest; onClaimed: (updated: KeyEntry) => void;
  onDismiss: () => void; onReload: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const { busy, error, failure, run } = useAdminAction();
  const claimPath = `/workspaces/${encodeURIComponent(entry.workspace_id)}/projects/${encodeURIComponent(entry.project_id)}/keys/${encodeURIComponent(entry.id)}/claim`;

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  return <dialog className="admin-key-dialog" ref={dialog} aria-labelledby={title} onCancel={event => {
    event.preventDefault();
    if (!busy) onDismiss();
  }}>
    <form className="ag-stack" method="post" aria-labelledby={title} onSubmit={event => {
      event.preventDefault();
      const owningTeam = field(new FormData(event.currentTarget), 'owning_team');
      void run(async () => {
        const updated = await request<KeyEntry>(claimPath, json('POST', owningTeam ? { owning_team: owningTeam } : {}));
        onClaimed(updated);
      });
    }}>
      <h1 id={title}>接手 Key</h1>
      <p><strong>{entry.name}</strong> <code>{entry.id}</code></p>
      <p>確認後，你會成為這支 Key 的負責人。</p>
      {entry.status === 'suspended' ? <p>接手完成後，可由具權限的操作者恢復 Key。</p> : null}
      <TextField label="新所屬團隊" name="owning_team" {...identifier} readOnly={busy} autoFocus
        hint={entry.owning_team ? `選填，留空沿用 ${entry.owning_team}。` : '選填，留空時保留目前設定。'} />
      {error ? <Notice message={error} retryLabel="重新整理清單"
        retry={failure instanceof AdminError && failure.status === 409 ? onReload : undefined} /> : null}
      <div className="ag-actions">
        <Button disabled={busy} onClick={onDismiss}>取消</Button>
        <Button type="submit" variant="primary" disabled={busy}>{busy ? '處理中…' : '確認接手'}</Button>
      </div>
    </form>
  </dialog>;
}
