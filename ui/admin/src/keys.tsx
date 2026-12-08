import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, KeyEntry, Project, Workspace } from './api';
import { AdminForm, DateTime, field, IdentifierList, OneTimeToken, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from './components';
import { KeyCostAlertDialog } from './key-cost-alerts';

const roles = { project: '消費端服務', project_admin: 'Project 管理者' } as const;
const defaultOverlapDays = 14;
const maxOverlapDays = 90;
const millisecondsPerDay = 24 * 60 * 60 * 1000;
type IssuedKey = Awaited<ReturnType<AdminClient['rotateKey']>>;

export function ProjectKeys({ client, project, platformAdmin, workspaceId, canWriteBudget = true }: {
  client: AdminClient; project: Pick<Project, 'id'> & Partial<Pick<Project, 'limits'>>;
  platformAdmin: boolean; workspaceId?: string; canWriteBudget?: boolean;
}) {
  const projectId = project.id;
  const resource = useAdminRead(useCallback(signal => client.keys(projectId, signal), [client, projectId]));
  const workspaces = useAdminRead(useCallback(signal => client.workspaces(projectId, signal), [client, projectId]));
  const [issuing, setIssuing] = useState(false);
  const [rotationTarget, setRotationTarget] = useState<KeyEntry>();
  const [revokeTarget, setRevokeTarget] = useState<KeyEntry>();
  const [alertTarget, setAlertTarget] = useState<KeyEntry>();
  const [issued, setIssued] = useState<IssuedKey>();
  const [message, setMessage] = useState('');
  const { busy, error, reset, run } = useAdminAction();
  const locked = Boolean(issued || revokeTarget || alertTarget || issuing || resource.loading || resource.error);
  const keys = resource.data?.filter(key => !workspaceId || key.workspace_ids.length === 1 && key.workspace_ids[0] === workspaceId);
  const heading = useRef<HTMLHeadingElement>(null);
  const confirmationHeading = useRef<HTMLHeadingElement>(null);
  const returnFocus = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (revokeTarget) confirmationHeading.current?.focus();
  }, [revokeTarget]);

  useEffect(() => {
    if (locked || !returnFocus.current) return;
    const trigger = returnFocus.current;
    returnFocus.current = null;
    if (trigger.isConnected && !trigger.disabled) trigger.focus();
    else heading.current?.focus();
  }, [locked]);

  return <Panel title="API Keys" headingRef={heading} flush actions={<Button compact variant="primary" disabled={locked}
    onClick={event => { returnFocus.current = event.currentTarget; setIssuing(true); setMessage(''); }}>核發 Key</Button>}>
    <div className="ag-panel-body ag-stack">
      <p className="ag-hint">消費端服務需在宿主後端配置 Project Key。輪替會沿用譜系，舊 Key 會在重疊期結束後自動撤銷。Key 到期後，新的請求會被拒絕，執行中的任務可完成。</p>
      <ReadFeedback resource={resource} label="API Keys" />
      {issued ? <OneTimeToken key={issued.key.id} title="已核發 API Key" token={issued.token} onDismiss={() => setIssued(undefined)} /> : null}
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {issuing ? <>
        <ReadFeedback resource={workspaces} label="Workspace" />
        {workspaces.data && !workspaces.error ? <IssueKeyForm platformAdmin={platformAdmin} singleWorkspace={Boolean(workspaceId)}
          workspaces={workspaces.data.filter(item => item.enabled && (!workspaceId || item.id === workspaceId) &&
            (!project.limits || project.limits.workspace_ids.includes(item.id)))}
          onCancel={() => setIssuing(false)} onSave={async values => {
            setIssued(await client.issueKey(projectId, values));
            setIssuing(false);
            resource.reload();
          }} /> : <div><Button compact onClick={() => setIssuing(false)}>取消核發</Button></div>}
      </> : null}
      {rotationTarget ? <KeyRotationDialog key={rotationTarget.id} target={rotationTarget}
        onRotate={days => client.rotateKey(projectId, rotationTarget.id, days)}
        onRotated={result => {
          setIssued(result);
          setRotationTarget(undefined);
          resource.reload();
        }} onDismiss={() => {
          returnFocus.current = null;
          setRotationTarget(undefined);
        }} /> : null}
      {alertTarget ? <KeyCostAlertDialog key={alertTarget.id} target={alertTarget} request={client.request}
        onDismiss={() => setAlertTarget(undefined)} /> : null}
      {revokeTarget ? <div className="admin-confirm ag-stack">
        <div>
          <h3 ref={confirmationHeading} tabIndex={-1}>撤銷 Key</h3>
          <p><strong>{revokeTarget.name}</strong> <code>{revokeTarget.id}</code></p>
          <p>撤銷會立即停止這支 Key 的存取權，並取消執行中的任務。</p>
        </div>
        {error ? <Notice message={error} /> : null}
        <div className="ag-actions">
          <Button variant="danger-outline" disabled={busy} onClick={() => { void run(async () => {
            await client.revokeKey(projectId, revokeTarget.id);
            setMessage(`已撤銷「${revokeTarget.name}」。`);
            setRevokeTarget(undefined);
            resource.reload();
          }); }}>{busy ? '處理中…' : '確認撤銷'}</Button>
          <Button disabled={busy} onClick={() => setRevokeTarget(undefined)}>取消</Button>
        </div>
      </div> : null}
    </div>
    {keys?.length ? <DataTable caption="已核發的 API Keys" className="admin-keys-table">
      <thead><tr><th scope="col">Key</th><th scope="col">角色／範圍</th><th scope="col">時間</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
      <tbody>{keys.map(key => {
        const expired = Boolean(key.expires_at && Date.parse(key.expires_at) <= Date.now());
        const canManage = !key.revoked_at && (platformAdmin || key.role === 'project');
        const canSetAlert = canWriteBudget && key.role === 'project';
        return <tr key={key.id} role="row">
          <th scope="row" role="rowheader">
            {key.name}
            <code className="admin-subline">{key.id}</code>
            <span className="admin-subline">譜系 ID {key.lineage_id ? <code>{key.lineage_id}</code> : '—'}</span>
            {key.supersedes_key_id ? <span className="admin-subline">前任 Key <code>{key.supersedes_key_id}</code></span> : null}
          </th>
          <td role="cell">{roles[key.role]}<IdentifierList values={key.workspace_ids} /></td>
          <td role="cell"><dl className="admin-key-dates">
            <div><dt>建立時間</dt><dd><DateTime value={key.created_at} /></dd></div>
            <div><dt>有效期限</dt><dd>{key.expires_at ? <DateTime value={key.expires_at} utc /> : '未設定'}</dd></div>
            <div><dt>最後使用</dt><dd>{key.last_used_at ? <DateTime value={key.last_used_at} /> : '尚未使用'}</dd></div>
            {key.revoke_after && !key.revoked_at ? <div><dt>預定撤銷</dt><dd><DateTime value={key.revoke_after} utc /></dd></div> : null}
          </dl></td>
          <td role="cell"><StatusBadge tone={key.revoked_at || expired ? 'neutral' : 'success'}>
            {key.revoked_at ? '已撤銷' : expired ? '已過期' : '有效'}
          </StatusBadge>
            {key.revoked_at ? <span className="admin-subline"><DateTime value={key.revoked_at} /></span> : null}</td>
          <td role="cell">{canManage || canSetAlert ? <div className="ag-actions">
            {canSetAlert ? <Button compact disabled={locked} aria-label={`設定 ${key.name} 的成本警示`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setAlertTarget(key);
              setMessage('');
            }}>成本警示</Button> : null}
            {canManage && !key.revoke_after ? <Button compact disabled={locked} aria-label={`輪替 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setRotationTarget(key);
              setMessage('');
            }}>輪替</Button> : null}
            {canManage ? <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              reset();
              setRevokeTarget(key);
              setMessage('');
            }}>撤銷</Button> : null}
          </div> : <span className="ag-hint">—</span>}</td>
        </tr>;
      })}</tbody>
    </DataTable> : resource.data && !issuing && !issued ? <EmptyState title="尚無 API Keys" text="核發後，請將憑證存入對應服務的機密設定。" heading="h3" /> : null}
  </Panel>;
}

function KeyRotationDialog({ target, onRotate, onRotated, onDismiss }: {
  target: KeyEntry;
  onRotate: (days: number) => Promise<IssuedKey>;
  onRotated: (result: IssuedKey) => void;
  onDismiss: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [openedAt] = useState(Date.now);
  const [overlap, setOverlap] = useState(String(defaultOverlapDays));
  const { busy, error, run } = useAdminAction();
  const days = Number(overlap);
  const valid = Number.isInteger(days) && days >= 1 && days <= maxOverlapDays;
  const estimate = valid ? new Date(openedAt + days * millisecondsPerDay).toISOString() : undefined;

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
    <form className="ag-stack" onSubmit={event => {
      event.preventDefault();
      if (!valid) return;
      void run(async () => {
        const result = await onRotate(days);
        dialog.current?.close();
        onRotated(result);
      });
    }}>
      <h1 id={title}>輪替 Key</h1>
      <p><strong>{target.name}</strong> <code>{target.id}</code></p>
      <TextField label="重疊期（天）" type="number" min={1} max={maxOverlapDays} step={1} required
        hint="請輸入 1 至 90 的整數。" value={overlap} readOnly={busy}
        onChange={event => setOverlap(event.currentTarget.value)} />
      <p>舊 Key 預估撤銷時間 <output><DateTime value={estimate} utc /></output></p>
      {error ? <Notice message={error} /> : null}
      <div className="ag-actions">
        <Button disabled={busy} onClick={dismiss}>取消</Button>
        <Button type="submit" variant="primary" disabled={busy}>{busy ? '處理中…' : '確認輪替'}</Button>
      </div>
    </form>
  </dialog>;
}

function IssueKeyForm({ workspaces, platformAdmin, singleWorkspace, onCancel, onSave }: {
  workspaces: Workspace[]; platformAdmin: boolean; singleWorkspace: boolean; onCancel: () => void;
  onSave: (data: Pick<KeyEntry, 'name' | 'role' | 'workspace_ids'>) => Promise<void>;
}) {
  const [role, setRole] = useState<KeyEntry['role']>('project');
  const [scopeError, setScopeError] = useState(false);
  return <AdminForm title="核發 API Key" submit="核發" focusOnMount onCancel={onCancel} onSave={async (data, form) => {
    const workspaceIds = role === 'project' ? data.getAll('workspace_ids').map(String) : [];
    if (role === 'project' && !workspaceIds.length) {
      setScopeError(true);
      form.querySelector<HTMLInputElement>('input[name="workspace_ids"]')?.focus();
      return;
    }
    await onSave({ name: field(data, 'name').trim(), role, workspace_ids: workspaceIds });
  }}>
    <TextField label="名稱" name="name" required />
    {platformAdmin ? <Field label="角色" required>{control => <select {...control} name="role" value={role} onChange={event => {
      setRole(event.currentTarget.value === 'project_admin' ? 'project_admin' : 'project');
      setScopeError(false);
    }}>
      {Object.entries(roles).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
    </select>}</Field> : null}
    {role === 'project' ? <fieldset className="admin-options" onChange={() => setScopeError(false)}>
      <legend>授權 Workspace</legend>
      {workspaces.length ? workspaces.map(workspace =>
        <label className="admin-check" key={workspace.id}><input name="workspace_ids" type={singleWorkspace ? 'radio' : 'checkbox'} value={workspace.id} />
          <span>{workspace.name} <code>{workspace.id}</code></span></label>)
        : <p className="ag-hint">請先綁定並啟用 Workspace，再將它加入平台上限。</p>}
      {scopeError ? <p className="ag-field-error" role="alert">消費端服務須選擇至少一個 Workspace。</p> : null}
    </fieldset> : <p className="ag-hint">此角色的管理權限適用於整個 Project。</p>}
  </AdminForm>;
}
