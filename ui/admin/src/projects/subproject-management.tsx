import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError } from '../api';
import { ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { SubprojectDialog } from './subproject-dialog';
import type { Subproject } from './subproject-policy';

const flags = { independent: '獨立存取', denied: '明確拒絕', rename: '允許更名', archive: '允許封存' };
type Flags = Record<keyof typeof flags, boolean>;
const keys = Object.keys(flags) as (keyof Flags)[];
const off: Flags = { independent: false, denied: false, rename: false, archive: false };
type Source = { sourceWorkspaceId: string; accessClient: string };
export type Grant = Source & Flags & { grantId: string; projectId: string; revision: number; derived: boolean };
export type Impact = Pick<Grant, 'projectId' | 'derived' | 'independent' | 'denied'>;
export type Edit = Source & Flags & { reason: string };
export type Management = {
  grants: (child: Subproject, signal: AbortSignal) => Promise<Grant[]>;
  impact: (client: string, signal: AbortSignal) => Promise<Impact[]>;
  save: (child: Subproject, edit: Edit, grant?: Grant) => Promise<void>;
  update: (child: Subproject, change: { name: string } | { reason: string }) => Promise<void>;
};
type Props = {
  api: Management; close: (message?: string) => void; onAccessLost: () => void;
};
type ChildProps = Props & { child: Subproject; reload: () => void; loading: boolean };

export function impactLabel(row: Impact) {
  if (row.denied) return '明確拒絕';
  if (row.independent) return '保留獨立存取';
  return row.derived ? '停止衍生存取' : '無有效存取';
}

export function ImpactDialog({ api, client, close, onAccessLost }: Props & { client: string }) {
  const resource = useAdminRead(useCallback(signal => api.impact(client, signal), [api, client]));
  if (useAccessRecovery(resource.failure, onAccessLost)) return null;
  return <SubprojectDialog title="撤母影響" busy={false} close={close}>
    <p>撤回 {client} 的母案存取後，所有衍生存取都會停止。單獨關閉建立權不影響既有子專案。</p>
    <ReadFeedback resource={resource} label="撤回影響" />
    {resource.data?.length === 0 && <p>沒有受影響的子專案。</p>}
    {resource.data?.map(row => <p key={row.projectId}><code>{row.projectId}</code> · {impactLabel(row)}</p>)}
  </SubprojectDialog>;
}

function useChange({ close, reload, loading }: ChildProps, refresh?: () => void) {
  const action = useAdminAction();
  const conflict = action.failure instanceof AdminError && action.failure.status === 409;
  const submit = (save: () => Promise<void>, message: string) => action.run(async () => {
    try {
      await save();
      close(message);
    } catch (error) {
      if (error instanceof AdminError && error.status === 409) {
        reload();
        refresh?.();
      }
      throw error;
    }
  });
  return { submit, busy: action.busy || loading, failure: action.failure,
    feedback: action.error && <Notice message={conflict
      ? '版本已變更。已保留輸入，請核對最新資料後再確認。' : action.error} /> };
}

export function ManageDialog(props: ChildProps) {
  const { child, api, close, onAccessLost } = props;
  const [name, setName] = useState(child.name);
  const [reason, setReason] = useState('');
  const { submit, busy, failure, feedback } = useChange(props);
  if (useAccessRecovery(failure, onAccessLost)) return null;
  return <SubprojectDialog title="管理子專案" busy={busy} dirty={name !== child.name || !!reason} close={close}>
    <p>{child.externalProjectId} · {child.name} · v{child.revision}</p>
    <Field label="新名稱">{control => <input {...control} value={name} maxLength={256} disabled={busy}
      onChange={event => setName(event.currentTarget.value)} />}</Field>
    <Button disabled={busy || !name.trim() || name.trim() === child.name}
      onClick={() => submit(() => api.update(child, { name: name.trim() }), child.externalProjectId + ' 已更名。')}>確認更名</Button>
    <section className="subproject-requirement">
      <h3>封存子專案</h3>
      <p>封存不可逆。停止接受新件，保留歷史紀錄，外部 ID 不可重用。</p>
      <Field label="封存原因">{control => <input {...control} value={reason} disabled={busy}
        onChange={event => setReason(event.currentTarget.value)} />}</Field>
      <Button variant="danger-outline" disabled={busy || !reason.trim()} onClick={() => {
        if (window.confirm('確定封存 ' + child.externalProjectId + '？此操作不可逆，外部 ID 不可重用。')) {
          void submit(() => api.update(child, { reason: reason.trim() }), child.externalProjectId + ' 已封存。');
        }
      }}>確認封存</Button>
    </section>
    {feedback}
  </SubprojectDialog>;
}

export function GrantsDialog(props: ChildProps & { editable: boolean }) {
  const { child, api, editable, close, onAccessLost } = props;
  const resource = useAdminRead(useCallback(signal => api.grants(child, signal), [api, child]));
  const [editing, setEditing] = useState<string>();
  const formTitle = useRef<HTMLLegendElement>(null);
  useLayoutEffect(() => { if (editing) formTitle.current?.focus(); }, [editing]);
  const [draft, setDraft] = useState<Edit>();
  const { submit, busy, failure, feedback } = useChange(props, resource.reload);
  const archived = child.status === 'ARCHIVED';
  const original = resource.data?.find(row => row.grantId === editing);
  const value = draft ?? { ...off, sourceWorkspaceId: child.workspaceId, accessClient: '', reason: '' };
  const locked = busy || resource.loading || !!resource.failure || (!!editing && !original);
  const valid = value.reason.trim() && value.accessClient.trim() && value.sourceWorkspaceId === child.workspaceId;
  if (useAccessRecovery(resource.failure ?? failure, onAccessLost)) return null;

  function save(revoke: boolean) {
    if (locked || !valid) return;
    const fields = revoke ? { ...off, denied: !!original?.denied } : value;
    const edit = { ...value, ...fields, accessClient: value.accessClient.trim(), reason: value.reason.trim() };
    void submit(() => api.save(child, edit, original), edit.accessClient + (revoke ? ' 已撤回獨立與操作權。' : ' 已更新授權。'));
  }

  return <SubprojectDialog title="授權管理" busy={busy} dirty={!!draft} close={close}>
    <p>{child.externalProjectId} · 建立者 {child.accessClient} · 子案 v{child.revision}</p>
    <p>僅建立者可獲更名權。明確拒絕優先於所有允許。撤回獨立與操作權會保留明拒設定，建立者仍可能透過母案存取。</p>
    <ReadFeedback resource={resource} label="子案授權" />
    {resource.data?.length === 0 && <p>目前沒有授權。</p>}
    {resource.data?.map(row => <section className="subproject-requirement" key={row.grantId}>
      <h3>{row.sourceWorkspaceId} / {row.accessClient} · v{row.revision}</h3>
      <p>{row.derived ? '母案衍生' : '無衍生授權'} · {keys.filter(key => row[key]).map(key => flags[key]).join('、') || '無其他授權'}</p>
      {editable && archived && !row.denied && <Button variant="danger-outline" disabled={busy} onClick={() => {
        const reason = window.prompt('明確拒絕後，該來源無法再讀取此案歷史。封存後無法重新授權。請輸入原因。')?.trim();
        if (reason) void submit(() => api.save(child, { ...row, ...off, denied: true, reason }, row), '已拒絕此來源的歷史存取。');
      }}>拒絕歷史存取 {row.accessClient}</Button>}
      {editable && !archived && <Button disabled={busy || !!draft} onClick={() => {
        setEditing(row.grantId);
        setDraft({ ...row, reason: '' });
      }}>修改 {row.accessClient}</Button>}
    </section>)}
    {editable && !archived && resource.data && <fieldset className="ag-stack" disabled={locked}>
      <legend ref={formTitle} tabIndex={-1}>{editing ? '修改來源授權' : '新增來源授權'}</legend>
      <Field label="來源 Workspace">{control => <input {...control} value={value.sourceWorkspaceId} readOnly />}</Field>
      <Field label="Access Client">{control => <input {...control} value={value.accessClient} readOnly={!!editing}
        onChange={event => setDraft({ ...value, accessClient: event.currentTarget.value })} />}</Field>
      <div className="ag-actions">{keys.map(key => <label className="admin-check" key={key}>
        <input type="checkbox" disabled={key === 'rename' && !original?.derived} checked={value[key]} onChange={event => setDraft({ ...value, [key]: event.currentTarget.checked })} />
        {flags[key]}</label>)}</div>
      <Field label="變更原因">{control => <input {...control} value={value.reason}
        onChange={event => setDraft({ ...value, reason: event.currentTarget.value })} />}</Field>
      <div className="ag-actions">
        <Button variant="primary" disabled={!valid} onClick={() => save(false)}>{editing ? '儲存授權' : '新增授權'}</Button>
        {editing && <Button variant="danger-outline" disabled={!valid} onClick={() => save(true)}>撤回授權</Button>}
      </div>
    </fieldset>}
    {draft && <Button disabled={busy} onClick={() => { setEditing(undefined); setDraft(undefined); }}>取消編輯</Button>}
    {feedback}
  </SubprojectDialog>;
}
