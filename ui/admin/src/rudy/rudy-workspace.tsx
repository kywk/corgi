import { useCallback, useState } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError, json } from '../api';
import type { AdminRequest } from '../api';
import { DateTime, field, isIdentifier, Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { adminHref, useRoute } from '../routes';

interface WorkspacePreflight {
  preflight_id: string;
  workspace_id: string;
  requested_by: string;
  expires_at: string;
  applied_at?: string;
  checks: {
    scope_available: boolean;
    budget_ready: boolean;
    validation_limit_tokens: number;
    quota: { limit_tokens: number; remaining_tokens: number; resets_at: string };
  };
}

const preflightPath = '/rudy/workspaces/preflights';

export function RudyWorkspace({ request, visible, inline = false }: { inline?: boolean; request: AdminRequest; visible: readonly { id: string }[] }) {
  const { query } = useRoute();
  const [localID, setLocalID] = useState('');
  const [suggested] = useState(() => inline ? 'ws-' + crypto.randomUUID() : '');
  const id = inline ? localID : query.get('workspace_preflight') ?? '';
  const valid = isIdentifier(id);
  const read = useCallback((signal: AbortSignal) => request<WorkspacePreflight>(`${preflightPath}/${encodeURIComponent(id)}`, { signal }), [id, request]);
  const snapshot = useAdminRead(read, undefined, valid);
  const action = useAdminAction();
  const receipt = snapshot.data;
  const checks = receipt?.checks;
  const expired = receipt && Date.parse(receipt.expires_at) <= Date.now();
  const ready = receipt && checks?.scope_available && checks.budget_ready && !expired && !receipt.applied_at && !snapshot.failure;
  const failure = action.failure instanceof AdminError ? action.failure.code : undefined;

  return <Panel title="建立空 Workspace">
    <div className="ag-stack">
      <ReadFeedback resource={snapshot} label="Workspace 預檢" />
      {id && !valid ? <Notice message="Workspace 預檢編號格式有誤。" /> : null}
      {action.error ? <Notice message={failure === 'rudy_quota_exhausted'
        ? '目前的平台驗證配額低於預檢上限，請重新預檢。'
        : failure === 'version_conflict' ? '預檢後範圍或有效期限已變更，請重新預檢。' : action.error} /> : null}
      {!id ? <form className="ag-stack" onSubmit={event => {
        event.preventDefault();
        const input = new FormData(event.currentTarget);
        void action.run(async () => {
          const next = await request<WorkspacePreflight>(preflightPath, json('POST', {
            workspace_id: field(input, 'workspace'), validation_limit_tokens: Number(field(input, 'limit')),
          }));
          if (inline) setLocalID(next.preflight_id);
          else window.location.hash = adminHref('rudy', { query: { workspace_preflight: next.preflight_id } });
        });
      }}>
        {inline && <p>將在全平台建立空工作區，初始名稱與識別碼相同，之後可調整名稱。</p>}
        <div className={inline ? 'ag-stack' : 'rudy-fields'}>
          <Field label="Workspace ID" required>{control => <input {...control} disabled={action.busy} name="workspace" defaultValue={suggested} maxLength={128}
            pattern={'[A-Za-z0-9][A-Za-z0-9._:\\-]{0,127}'} />}</Field>
          <Field label="驗證預算上限（Token）" required hint="檢查平台配額是否足夠，建立空 Workspace 不會扣除配額。">
            {control => <input {...control} disabled={action.busy} name="limit" type="number" min={0} step={1} defaultValue={128} />}
          </Field>
        </div>
        <div><Button type="submit" variant="primary" disabled={action.busy}>預檢 Workspace</Button></div>
      </form> : null}
      {receipt && checks ? <>
        <p role="status">{receipt.applied_at ? '已建立空 Workspace。' : expired ? '預檢已過期。'
          : ready ? '範圍與預算預檢已通過。' : 'Workspace 預檢有阻擋項目。'}</p>
        <dl className="rudy-facts">
          <div><dt>Workspace</dt><dd><code>{receipt.workspace_id}</code></dd></div>
          <div><dt>範圍</dt><dd><StatusBadge tone={checks.scope_available ? 'success' : 'danger'}>
            {checks.scope_available ? 'ID 可用' : 'ID 已存在'}</StatusBadge></dd></div>
          <div><dt>平台驗證配額</dt><dd><StatusBadge tone={checks.budget_ready ? 'success' : 'danger'}>
            {checks.budget_ready ? '配額足夠' : '配額不足'}</StatusBadge>
            {' '}上限 {checks.validation_limit_tokens}／預檢時剩餘 {checks.quota.remaining_tokens} Token</dd></div>
          <div><dt>{receipt.applied_at ? '建立時間' : '預檢有效期限'}</dt><dd><DateTime value={receipt.applied_at ?? receipt.expires_at} /></dd></div>
          <div><dt>{receipt.applied_at ? '確認者' : '預檢人員'}</dt><dd><code>{receipt.requested_by}</code></dd></div>
        </dl>
        {ready ? <form onSubmit={event => {
          event.preventDefault();
          void action.run(async () => snapshot.replace(await request<WorkspacePreflight>(
            `${preflightPath}/${encodeURIComponent(id)}/apply`, json('POST', { confirmed: true }),
          )));
        }}>
          <label className="rudy-confirm"><input type="checkbox" required disabled={action.busy} />確認建立此 Workspace。</label>
          <Button type="submit" variant="primary" disabled={action.busy}>確認建立 Workspace</Button>
        </form> : null}
        {receipt.applied_at ? <div>
          <a href={adminHref('projects', { query: { workspace_id: receipt.workspace_id } })} onClick={event => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || visible.some(item => item.id === receipt.workspace_id)) return;
            event.preventDefault();
            window.history.replaceState(window.history.state, '', event.currentTarget.href);
            window.location.reload();
          }}>前往 Workspace</a>
        </div> : null}
      </> : null}
      {id && inline ? <Button disabled={action.busy} onClick={() => { action.reset(); setLocalID(''); }}>重新填寫預檢</Button> :
        id ? <div><a href={adminHref('rudy')} onClick={action.reset}>{receipt?.applied_at ? '預檢其他 Workspace' : '重新填寫預檢'}</a></div> : null}
    </div>
  </Panel>;
}
