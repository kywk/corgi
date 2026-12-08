import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, KeyEntry, Project, Workspace } from './api';
import { AdminForm, DateTime, field, IdentifierList, OneTimeToken, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from './components';

const roles = { project: '消費端服務', project_admin: 'Project 管理者' } as const;

export function ProjectKeys({ client, project, platformAdmin, workspaceId }: {
  client: AdminClient; project: Pick<Project, 'id'> & Partial<Pick<Project, 'limits'>>;
  platformAdmin: boolean; workspaceId?: string;
}) {
  const projectId = project.id;
  const resource = useAdminRead(useCallback(signal => client.keys(projectId, signal), [client, projectId]));
  const workspaces = useAdminRead(useCallback(signal => client.workspaces(projectId, signal), [client, projectId]));
  const [issuing, setIssuing] = useState(false);
  const [confirmation, setConfirmation] = useState<{ key: KeyEntry; kind: 'rotate' | 'revoke' }>();
  const [issued, setIssued] = useState<{ key: KeyEntry; token: string }>();
  const [message, setMessage] = useState('');
  const { busy, error, run } = useAdminAction();
  const locked = Boolean(issued || confirmation || issuing || resource.loading || resource.error);
  const keys = resource.data?.filter(key => !workspaceId || key.workspace_ids.length === 1 && key.workspace_ids[0] === workspaceId);
  const heading = useRef<HTMLHeadingElement>(null);
  const confirmationHeading = useRef<HTMLHeadingElement>(null);
  const returnFocus = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (confirmation) confirmationHeading.current?.focus();
  }, [confirmation]);

  useEffect(() => {
    if (locked || !returnFocus.current) return;
    const trigger = returnFocus.current;
    returnFocus.current = null;
    if (trigger.isConnected) trigger.focus();
    else heading.current?.focus();
  }, [locked]);

  return <Panel title="API Keys" headingRef={heading} flush actions={<Button compact variant="primary" disabled={locked}
    onClick={event => { returnFocus.current = event.currentTarget; setIssuing(true); setMessage(''); }}>核發 Key</Button>}>
    <div className="ag-panel-body ag-stack">
      <p className="ag-hint">消費端服務需在宿主後端配置 Project Key。請在到期前輪替並完成切換。Key 到期後，新的請求會被拒絕，執行中的任務可完成。</p>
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
      {confirmation ? <div className="admin-confirm ag-stack">
        <div>
          <h3 ref={confirmationHeading} tabIndex={-1}>{confirmation.kind === 'rotate' ? '輪替 Key' : '撤銷 Key'}</h3>
          <p><strong>{confirmation.key.name}</strong> <code>{confirmation.key.id}</code></p>
          <p>{confirmation.kind === 'rotate' ? '新 Key 會沿用這支 Key 的譜系與授權範圍。' : '撤銷會立即停止這支 Key 的存取權，並取消執行中的任務。'}</p>
        </div>
        {error ? <Notice message={error} /> : null}
        <div className="ag-actions">
          <Button variant={confirmation.kind === 'rotate' ? 'primary' : 'danger-outline'} disabled={busy} onClick={() => { void run(async () => {
            const { key, kind } = confirmation;
            if (kind === 'rotate') setIssued(await client.rotateKey(projectId, key.id));
            else {
              await client.revokeKey(projectId, key.id);
              setMessage(`已撤銷「${key.name}」。`);
            }
            setConfirmation(undefined);
            resource.reload();
          }); }}>{busy ? '處理中…' : confirmation.kind === 'rotate' ? '確認輪替' : '確認撤銷'}</Button>
          <Button disabled={busy} onClick={() => setConfirmation(undefined)}>取消</Button>
        </div>
      </div> : null}
    </div>
    {keys?.length ? <DataTable caption="已核發的 API Keys" className="admin-keys-table">
      <thead><tr><th scope="col">Key</th><th scope="col">角色／範圍</th><th scope="col">時間</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
      <tbody>{keys.map(key => {
        const expired = Boolean(key.expires_at && Date.parse(key.expires_at) <= Date.now());
        return <tr key={key.id} role="row">
          <th scope="row" role="rowheader">
            {key.name}
            <code className="admin-subline">{key.id}</code>
            <span className="admin-subline">譜系 ID {key.lineage_id ? <code>{key.lineage_id}</code> : '—'}</span>
          </th>
          <td role="cell">{roles[key.role]}<IdentifierList values={key.workspace_ids} /></td>
          <td role="cell"><dl className="admin-key-dates">
            <div><dt>建立時間</dt><dd><DateTime value={key.created_at} /></dd></div>
            <div><dt>有效期限</dt><dd>{key.expires_at ? <DateTime value={key.expires_at} utc /> : '未設定'}</dd></div>
            <div><dt>最後使用</dt><dd>{key.last_used_at ? <DateTime value={key.last_used_at} /> : '尚未使用'}</dd></div>
          </dl></td>
          <td role="cell"><StatusBadge tone={key.revoked_at || expired ? 'neutral' : 'success'}>
            {key.revoked_at ? '已撤銷' : expired ? '已過期' : '有效'}
          </StatusBadge>
            {key.revoked_at ? <span className="admin-subline"><DateTime value={key.revoked_at} /></span> : null}</td>
          <td role="cell">{key.revoked_at || (!platformAdmin && key.role === 'project_admin') ? <span className="ag-hint">—</span> : <div className="ag-actions">
            <Button compact disabled={locked} aria-label={`輪替 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setConfirmation({ key, kind: 'rotate' });
              setMessage('');
            }}>輪替</Button>
            <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setConfirmation({ key, kind: 'revoke' });
              setMessage('');
            }}>撤銷</Button>
          </div>}</td>
        </tr>;
      })}</tbody>
    </DataTable> : resource.data && !issuing && !issued ? <EmptyState title="尚無 API Keys" text="核發後，請將憑證存入對應服務的機密設定。" heading="h3" /> : null}
  </Panel>;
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
