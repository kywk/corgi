import { useId, useRef } from 'react';
import type { AdminScope } from '../api';
import { Button } from '@agent-gateway/ui';
import { field, idHint, identifier, isIdentifier, TextField, useAdminAction } from '../components';
import { ResourceFailure } from './agent-resource-content';
import { useResourceOperationKey } from './agent-resource-editor';
import type { ResourceOperationsAPI } from './agent-resource-operations-api';
import { resourceNeedsReload } from './agent-resources-api';
import type { ResourceVersion } from './agent-resources-api';

export function ResourceRevoke({ api, version, scope, usageTotal, disabled, reload, onRevoked }: {
  api: ResourceOperationsAPI;
  version: ResourceVersion;
  scope?: Required<AdminScope>;
  usageTotal?: number;
  disabled: boolean;
  reload: () => void;
  onRevoked: (version: ResourceVersion) => void;
}) {
  const title = useId();
  const impact = useId();
  const cancelId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const form = useRef<HTMLFormElement>(null);
  const { busy, failure, reset, run } = useAdminAction();
  const operationKey = useResourceOperationKey();
  const needsReload = resourceNeedsReload(failure);

  function open() {
    form.current?.reset();
    reset();
    dialog.current?.showModal();
    document.getElementById(cancelId)?.focus();
  }

  return <div className="ag-actions">
    <Button variant="danger-outline" disabled={disabled} onClick={open}>撤銷此版本</Button>
    <dialog className="resource-revoke-dialog" ref={dialog} aria-labelledby={title} aria-describedby={impact}
      onCancel={event => { if (busy) event.preventDefault(); }}>
      <form ref={form} method="dialog" className="ag-stack" onSubmit={event => {
        event.preventDefault();
        const reason = field(new FormData(event.currentTarget), 'change_reason_code');
        if (disabled || needsReload || !isIdentifier(reason)) return;
        void run(async () => {
          const saved = await api.revoke(version.revision, reason, operationKey(reason));
          dialog.current?.close();
          onRevoked(saved);
        });
      }}>
        <h1 id={title}>撤銷「{version.name}」v{version.revision}</h1>
        <div className="resource-operation-context">
          <span>{scope ? <>Project <code>{scope.project_id}</code></> : '平台資源庫'}</span>
          {usageTotal !== undefined ? <span>授權範圍內有 {usageTotal} 筆直接引用</span> : null}
        </div>
        <p id={impact}>引用此版本的任務將停止新送件、重試與領件。排隊中的任務會標記撤銷，執行中的任務會啟動取消流程。</p>
        <ResourceFailure failure={failure} retry={needsReload ? () => { dialog.current?.close(); reload(); } : undefined}
          retryLabel="重新載入版本" />
        <TextField label="撤銷原因代碼" name="change_reason_code" hint={idHint} required {...identifier} disabled={busy} />
        <div className="ag-actions">
          <Button id={cancelId} disabled={busy} onClick={() => dialog.current?.close()}>取消</Button>
          <Button variant="danger-outline" type="submit" disabled={busy || disabled || needsReload}>
            {busy ? '正在撤銷…' : '確認撤銷'}
          </Button>
        </div>
        <p className="ag-sr-only" role="status">{busy ? '正在撤銷版本，請等候結果。' : ''}</p>
      </form>
    </dialog>
  </div>;
}
