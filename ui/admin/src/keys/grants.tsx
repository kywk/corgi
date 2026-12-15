import { useEffect, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import type { KeyEntry, KeyIssue, Project, ProjectGrant } from '../api';
import { AdminForm, field, identifier, TextAreaField, TextField } from '../components';
import { useUnsavedChanges } from '../unsaved-changes';
import { millisecondsPerDay, projectKeyStatus } from './key-lifecycle';
import { execution, registration, validGrant } from './access-clients';
import './grants.css';

const actions = { ...execution, ...registration };
export function matchesProject(p: Project, query: string) {
  return [p.id, p.slug, p.name].some(value => value?.toLowerCase().includes(query.trim().toLowerCase()));
}
export function expandsGrants(before: ProjectGrant[], after: ProjectGrant[]) {
  return after.some(next => {
    if (!next.enabled) return false;
    const old = before.find(g => g.projectId === next.projectId && g.enabled);
    return !old || next.actions.some(a => !old.actions.includes(a)) ||
      (!old.targets.includes('*') && next.targets.some(alias => !old.targets.includes(alias)));
  });
}

export function grantChanges(before: ProjectGrant[], after: ProjectGrant[]) {
  const ids = (rows: ProjectGrant[]) => new Set(rows.filter(g => g.enabled).map(g => g.projectId));
  const old = ids(before), next = ids(after);
  return {
    新增: [...next].filter(id => !old.has(id)),
    移除: [...old].filter(id => !next.has(id)),
    保留: [...next].filter(id => old.has(id)),
  };
}
export function GrantSummary({ entry, projects, masked }: { entry: KeyEntry; projects: Project[]; masked: boolean }) {
  const rows = entry.grants.map(g => {
    const p = projects.find(p => p.id === g.projectId);
    const reason = !g.enabled ? '未授權' : p?.status === 'archived' ? '已封存' :
      p?.status === 'suspended' ? '專案已停用' : g.reason || (!p ? '無法確認專案狀態' : '');
    return { g, p, reason };
  });
  const active = projectKeyStatus(entry, Date.now()) === 'active';
  const available = rows.filter(r => !r.reason);
  const names = active && available.length ? available : rows;
  return <details className="key-summary">
    <summary>{(!active || !available.length) && <strong>目前無法存取 · 已設定 </strong>}
      {names.slice(0, 2).map(r => r.p?.name ?? r.g.projectId).join('、') || '無專案'}
      {names.length > 2 && `，另 ${names.length - 2} 個`}
      {rows.length > names.length && `（另有 ${rows.length - names.length} 個受阻）`}</summary>
    <ul>{rows.map(({ g, p, reason }) => <li key={g.projectId}>
      {p?.name} · {p?.slug || '未設定 Slug'} · <code>{g.projectId}</code> · {reason || (active ? '可存取' : 'Key 失效或暫停')}
      {masked ? <div>操作與發布目標已遮罩</div> : <div>{g.actions.join('、')} · {g.targets.join('、')}</div>}
    </li>)}</ul>
  </details>;
}

function GrantRow({ project, grant, change }: {
  project: Project; grant?: ProjectGrant; change: (value: ProjectGrant) => void;
}) {
  const row = grant ?? { projectId: project.id, enabled: false, actions: Object.keys(execution), targets: ['*'], createSubproject: false };
  const [aliases, setAliases] = useState(row.targets.join(', '));
  return <fieldset className="grant-row" disabled={project.status === 'archived'}>
    <legend>{project.name} · {project.slug || '未設定 Slug'} · <code>{project.id}</code></legend>
    <label className="admin-check"><input type="checkbox" checked={row.enabled}
      onChange={e => change({ ...row, enabled: e.target.checked })} />允許存取 {project.name}</label>
    {project.status !== 'active' && <span>{project.status === 'archived' ? '已封存' : '專案已停用'}</span>}
    {row.enabled && <details><summary>進階授權</summary>
      <div className="ag-actions">{Object.entries(actions).map(([id, label]) =>
        <label key={id} className="admin-check"><input type="checkbox" checked={row.actions.includes(id)}
          onChange={e => change({ ...row, actions: e.target.checked ? [...row.actions, id] : row.actions.filter(a => a !== id) })} />{label}</label>)}</div>
      <TextField label="發布別名" hint="以逗號分隔。* 代表全部，包含未來發布。只申請 Agent、Skill 或 Harness 時可留空。" value={aliases}
        onChange={e => {
          setAliases(e.target.value);
          change({ ...row, targets: [...new Set(e.target.value.split(/[\s,，]+/).filter(Boolean))] });
        }} />
    </details>}
  </fieldset>;
}
function localDate(value: string) {
  const date = new Date(value);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
export function KeyForm({ bound, entry, projects, revision, production, lineage, maxDays = 30, onSave, onCancel, conflict }: {
  bound?: { accessClient: string; grant: ProjectGrant };
  entry?: KeyEntry; projects: Project[]; revision: number; production?: boolean; lineage?: string;
  maxDays?: number; onSave: (body: KeyIssue) => Promise<string | void>; onCancel: () => void; conflict?: boolean;
}) {
  const [dirty, setDirty] = useState(false);
  const [destination, setDestination] = useState('');
  useUnsavedChanges(dirty);
  // Navigate only after React has removed the unsaved-change guard.
  useEffect(() => {
    if (destination) window.location.hash = destination;
  }, [destination]);
  const [query, setQuery] = useState('');
  const [rows, setRows] = useState(entry?.grants ?? []);
  const [environment, setEnvironment] = useState(entry?.environment ?? (production ? 'prod' : 'non_prod'));
  const [problem, setProblem] = useState('');
  const grants = bound ? [bound.grant] : rows.filter(g => g.enabled);
  const changes = grantChanges(entry?.grants ?? [], grants);
  const invalid = grants.some(g => !validGrant(g));
  const prod = environment === 'prod';
  const visible = new Set(projects.filter(p => matchesProject(p, query)));
  const review = prod && entry && expandsGrants(entry.grants, grants);
  const requiresDescription = prod && (!entry || Boolean(review));
  const inactive = (!entry || review) && !grants.some(g => projects.some(p => p.id === g.projectId && p.status === 'active'));
  const initialExpiry = entry?.expiresAt ? localDate(entry.expiresAt) : '';
  return <AdminForm title={entry ? '編輯 API Key' : production ? '申請資料' : '核發 API Key'} focusOnMount
    submit={review ? '送出擴權申請' : entry ? '儲存授權與資料' : prod ? '送出申請' : '核發'} disabled={invalid || inactive || conflict}
    onCancel={onCancel} onSave={async data => {
      const name = field(data, 'name').trim();
      const description = field(data, 'description').trim();
      if (requiresDescription && !description) return setProblem('請填寫正式環境 Key 的用途說明。');
      const expiry = field(data, 'expiresAt');
      if (!name) return setProblem('請填寫名稱。');
      if (expiry && (Date.parse(expiry) <= Date.now() || (!prod && Date.parse(expiry) > Date.now() + maxDays * millisecondsPerDay))) {
        return setProblem('請確認期限符合環境政策。');
      }
      const href = await onSave({ name, owner: field(data, 'owner'), owningTeam: field(data, 'owningTeam'), environment,
        description: description || null, revision, ...(bound && { accessClient: bound.accessClient }),
        expiresAt: expiry === initialExpiry ? entry?.expiresAt ?? undefined : new Date(expiry).toISOString(),
        grants: grants.map(({ projectId, actions, targets }) => ({ projectId, actions, targets, enabled: true, createSubproject: false })) });
      setDirty(false);
      if (href) setDestination(href);
    }}>
    <div className="ag-stack" onChange={() => setDirty(true)}>
      <div className="key-fields">
        <TextField label="名稱" name="name" maxLength={256} required defaultValue={entry?.name} />
        <Field label="環境">{control => <select {...control} name="environment" disabled={!!entry || production} value={environment}
          onChange={e => setEnvironment(e.target.value as KeyIssue['environment'])}>
          <option value="non_prod">非正式環境</option><option value="prod">正式環境</option>
        </select>}</Field>
        <TextField label="負責人 ID" name="owner" {...identifier} defaultValue={entry?.owner ?? ''} required />
        <TextField label="所屬團隊" name="owningTeam" {...identifier} defaultValue={entry?.owningTeam ?? ''} required />
      </div>
      <TextAreaField label={requiresDescription ? '用途說明' : '用途說明（選填）'} required={requiresDescription}
        name="description" rows={2} maxLength={256} defaultValue={entry?.description ?? ''} />
      <TextField label="Key 到期時間（本地時間）" name="expiresAt" type="datetime-local" defaultValue={initialExpiry}
        required={!!entry} hint={prod ? '正式環境須由第二位管理者核准後領取。擴權須申請新譜系。' : `上限 ${maxDays} 天。留空套用平台預設。`} />
      {lineage && <p>替換譜系 <code>{lineage}</code></p>}
    </div>
    {bound ? <p>Access Client · <code>{bound.accessClient}</code> · {bound.grant.actions.join('、')} ·
      發布目標 {bound.grant.targets.join('、') || '無'}</p> : <>
    <TextField label="搜尋專案名稱、Slug 或 ID" type="search" value={query} onChange={e => setQuery(e.target.value)} />
    {!visible.size && <Button onClick={() => setQuery('')}>找不到專案，清除搜尋</Button>}
    {projects.map(p => <div hidden={!visible.has(p)} key={p.id}>
      <GrantRow project={p} grant={rows.find(g => g.projectId === p.id)} change={row => {
        setDirty(true);
        setRows([...rows.filter(g => g.projectId !== p.id), row]);
      }} />
    </div>)}
    </>}
    <div role="status">{Object.entries(changes).map(([label, ids]) => <p key={label}>{label} · {ids.map(id =>
      projects.find(p => p.id === id)?.name ?? id).join('、') || '無'}</p>)}</div>
    {inactive && <p>核發時請至少允許一個啟用中的專案。</p>}
    {review && <p>本次變更擴大正式環境授權，須由第二人核准並領取新譜系。</p>}
    {invalid && <p role="alert">請選取操作。探索或執行需填有效別名或單一 *。</p>}
    {problem && <p role="alert">{problem}</p>}
  </AdminForm>;
}
