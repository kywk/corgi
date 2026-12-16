import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, EmptyState, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError, type AdminRequest, type AdminSession } from '../api';
import { DateTime, Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { useUnsavedChanges } from '../unsaved-changes';
import { canEditSubprojects, patchPolicy, readSubprojects, type Change, type ParentScope, type Subproject } from './subproject-policy';
import { SubprojectEditor } from './subproject-editor';
import { subprojectAdmin } from './subproject-admin';
import { BatchDialog } from './subproject-batch-dialog';
import { GrantsDialog, ImpactDialog, ManageDialog } from './subproject-management';
import { TransferDialog } from './transfer-dialog';
import { scopedHref } from '../routes';
import './subprojects.css';

type Dialog = { kind: 'manage' | 'access' | 'configure' | 'transfer' | 'impact'; id: string } |
  { kind: 'batch'; ids: string[] };

export function Subprojects({ request, scope, session, archived, onAccessLost }: {
  request: AdminRequest; scope: ParentScope; session: AdminSession; archived: boolean; onAccessLost: () => void;
}) {
  const { workspace_id, project_id } = scope;
  const parent = useMemo(() => ({ workspace_id, project_id }), [workspace_id, project_id]);
  const directory = useAdminRead(useCallback(signal => readSubprojects(request, parent, signal), [request, parent]));
  const { data, reload } = directory;
  const action = useAdminAction();
  const denied = useAccessRecovery(directory.failure ?? action.failure, onAccessLost);
  const editable = !archived && canEditSubprojects(session, scope);
  const [draft, setDraft] = useState<{ client?: string; value: string }>();
  const [receipt, setReceipt] = useState('');
  const [dialog, setDialog] = useState<Dialog>();
  const api = useMemo(() => subprojectAdmin(request, parent), [request, parent]);
  const [result, setResult] = useState('');
  const canConfigure = !archived && canEditSubprojects(session, scope, 'binding.manage');
  const child = dialog && dialog.kind !== 'batch' && dialog.kind !== 'impact'
    ? data?.subprojects.find(row => row.id === dialog.id && (dialog.kind === 'access' || row.status !== 'ARCHIVED')) : undefined;
  const hide = useCallback((ids: string[]) => {
    if (data?.subprojects.some(row => ids.includes(row.id))) {
      directory.replace({ ...data, subprojects: data.subprojects.filter(row => !ids.includes(row.id)) });
    }
  }, [data]);
  const trigger = useRef<HTMLElement | null>(null);
  const locked = directory.loading || action.busy;
  useEffect(() => {
    if (!locked && dialog && dialog.kind !== 'batch' && dialog.kind !== 'impact' && !child) setDialog(undefined);
    if (!locked && !dialog && trigger.current) {
      if (trigger.current.isConnected && !trigger.current.matches(':disabled')) trigger.current.focus();
      else document.querySelector<HTMLInputElement>('.subproject-filters input')?.focus();
      trigger.current = null;
    }
  }, [locked, child, dialog]);
  useUnsavedChanges(editable && !denied && !!draft);
  if (denied) return null;
  if (!data || directory.error) return <ReadFeedback resource={directory} label="子專案清單" />;

  function open(next: Dialog, origin: HTMLElement) {
    trigger.current = origin;
    setDialog(next);
    setResult('');
  }
  function close(message?: string) {
    setDialog(undefined);
    if (message) setResult(message);
    if (message || dialog?.kind === 'batch') reload();
  }
  const shared = { api, close, onAccessLost, loading: locked, reload };
  const conflict = action.failure instanceof AdminError && action.failure.status === 409;
  function save(change: Change, origin: HTMLElement) {
    if (!editable || !data || locked) return;
    trigger.current = origin;
    setReceipt('');
    void action.run(async () => {
      try {
        const result = await patchPolicy(request, scope, data, change);
        setDraft(undefined);
        setReceipt(result.auditId);
        reload();
      } catch (error) {
        if (error instanceof AdminError && error.status === 409) reload();
        throw error;
      }
    });
  }

  function limitField(current: number, client?: string) {
    const label = client ? `${client} 每分鐘新增上限` : '母案未封存上限';
    const editing = draft?.client === client;
    const value = editing && draft ? draft.value : String(current);
    const valid = /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value));
    return <form className="subproject-limit" onSubmit={event => {
      event.preventDefault();
      const input = event.currentTarget.querySelector('input');
      if (draft && editing && valid && input) {
        save(client ? { accessClient: client, rateLimit: Number(value) } : { limit: Number(value) }, input);
      }
    }}>
      <Field label={label} error={valid ? undefined : '請輸入正整數。'}>{control =>
        <input {...control} inputMode="numeric" value={value} disabled={locked || (!!draft && !editing)}
          onChange={event => {
            const next = event.currentTarget.value;
            action.reset();
            setReceipt('');
            setDraft(next === String(current) ? undefined : { client, value: next });
          }} />}</Field>
      <Button type="submit" disabled={locked || !draft || !editing || !valid}>{client ? '儲存速率' : '儲存上限'}</Button>
      {draft && editing && <Button disabled={locked} onClick={() => { setDraft(undefined); action.reset(); }}>取消</Button>}
    </form>;
  }

  return <div className="ag-stack subprojects">
    <dl className="project-summary">
      <div><dt>未封存／上限</dt><dd>{data.activeCount} / {data.limit}</dd></div>
      <div><dt>待配置</dt><dd>{data.pendingCount}</dd></div>
    </dl>
    <Panel title="子專案建立權" actions={<Button disabled={locked || !!draft} onClick={() => {
      action.reset(); setReceipt(''); reload();
    }}>重新整理</Button>}>
      <div className="ag-stack">
        <p>建立需使用有探索權（discover）的母案 Key。每個 Access Client 的新增速率由所有 Key 和母案共用。關閉建立權會保留既有子專案的存取權。</p>
        {editable && data.latestRejection && <p>最近建立遭拒　<DateTime value={data.latestRejection.at} utc /> · <code>{data.latestRejection.code}</code></p>}
        {data.activeCount >= data.limit && <p role="status">已達未封存上限，暫時無法新增子專案。</p>}
        {editable ? limitField(data.limit) : <p>僅供查閱</p>}
        {editable && draft?.client && !data.clients.some(c => c.accessClient === draft.client) &&
          <Notice message="原本編輯的 Access Client 已不在清單中。" retryLabel="捨棄變更"
            retry={() => { setDraft(undefined); action.reset(); }} />}
        {action.error && <Notice message={conflict ? '設定版本已變更。請核對最新值後再送出。' : action.error} />}
        {receipt && <p role="status">已儲存，稽核 ID <code>{receipt}</code></p>}
        {!data.clients.length && <p>目前沒有可授權的 Access Client。</p>}
        {data.clients.map(({ accessClient, name, createSubproject, rateLimit }) =>
          <div className="subproject-client" key={accessClient}>
            <div><strong>{name}</strong><div><code>{accessClient}</code></div>
              <p>每分鐘最多新增 {rateLimit} 個</p></div>
            <Button disabled={locked || !!draft} aria-haspopup="dialog"
              onClick={event => open({ kind: 'impact', id: accessClient }, event.currentTarget)}>撤母影響</Button>
            {editable ? <>
              <Button variant={createSubproject ? "primary" : "secondary"} role="switch" aria-label={name + '（' + accessClient + '）建立子專案'} aria-checked={createSubproject}
                disabled={locked || !!draft} onClick={event => {
                  const prompt = createSubproject ? '關閉建立權？既有子專案的存取權會保留。'
                    : `開放建立子專案？母案上限 ${data.limit} 個，每分鐘最多新增 ${rateLimit} 個。`;
                  if (window.confirm(`${name}（${accessClient}）\n${prompt}`)) save({ accessClient, createSubproject: !createSubproject }, event.currentTarget);
                }}>{createSubproject ? '建立權已開啟' : '建立權已關閉'}</Button>
              {limitField(rateLimit, accessClient)}
            </> : <span>{createSubproject ? '建立權已開啟' : '建立權已關閉'}</span>}
          </div>)}
      </div>
    </Panel>
    {editable && <a href={scopedHref('transfers', { workspace_id })}>子專案移轉收件匣</a>}
    {result && <p role="status">{result}</p>}
    <SubprojectList rows={data.subprojects} locked={locked || !!draft}
      transfer={editable ? (id, origin) => open({ kind: 'transfer', id }, origin) : undefined}
      configure={canConfigure ? (id, origin) => open({ kind: 'configure', id }, origin) : undefined}
      manage={editable ? (id, origin) => open({ kind: 'manage', id }, origin) : undefined}
      access={(id, origin) => open({ kind: 'access', id }, origin)}
      batch={canConfigure ? (rows, origin) => open({ kind: 'batch', ids: rows.map(row => row.id) }, origin) : undefined} />
    {child && dialog?.kind === 'configure' && canConfigure && <SubprojectEditor api={api} key={child.id} request={request}
      child={child} canToggle={editable} reload={reload} onAccessLost={onAccessLost} close={close} />}
    {child && dialog?.kind === 'transfer' && editable && <TransferDialog request={request} workspace={workspace_id}
      project={child.id} close={close} onAccessLost={onAccessLost} />}
    {child && dialog?.kind === 'manage' && editable && <ManageDialog {...shared} child={child} />}
    {child && dialog?.kind === 'access' && <GrantsDialog {...shared} child={child} editable={canEditSubprojects(session, scope)} />}
    {dialog?.kind === 'impact' && <ImpactDialog {...shared} client={dialog.id} />}
    {dialog?.kind === 'batch' && canConfigure && <BatchDialog {...shared} actor={session.actor.id} hide={hide}
      workspace={workspace_id} rows={data.subprojects.filter(row => dialog.ids.includes(row.id))} />}
  </div>;
}

const statusLabel: Record<string, string> = {
  PENDING_CONFIGURATION: '待配置', SUSPENDED: '已暫停', UNAVAILABLE: '不可用',
  PARTIALLY_AVAILABLE: '部分可用', AVAILABLE: '全部可用', ARCHIVED: '已封存',
};

const pageSize = 10;
type OpenAction = (id: string, origin: HTMLElement) => void;

export function SubprojectList({ rows, configure, locked, manage, access, transfer, batch }: {
  transfer?: OpenAction; manage?: OpenAction; access?: OpenAction; batch?: (rows: Subproject[], origin: HTMLElement) => void;
  rows: Subproject[]; configure?: (id: string, origin: HTMLElement) => void; locked: boolean;
}) {
  const [query, setQuery] = useState('');
  const [status, setStatus] = useState('');
  const [workspace, setWorkspace] = useState('');
  const [creator, setCreator] = useState('');
  const [lastUse, setLastUse] = useState('');
  const [page, setPage] = useState(1);
  const [ids, setIds] = useState<string[]>([]);
  const selected = rows.filter(row => row.status !== 'ARCHIVED' && ids.includes(row.id));
  useEffect(() => { setIds([]); }, [rows, !!batch]);
  const term = query.trim().toLowerCase();
  const visible = rows.filter(row => (!status || status === row.status) && (!workspace || workspace === row.workspaceId) &&
    (!creator || creator === row.accessClient) && (!lastUse || (lastUse === 'never' ? !row.lastUsedAt :
      row.lastUsedAt && Date.parse(row.lastUsedAt) >= Date.now() - Number(lastUse) * 86400000)) &&
    [row.id, row.externalProjectId, row.name].some(text => text.toLowerCase().includes(term)));
  const pages = Math.max(1, Math.ceil(visible.length / pageSize));
  const current = Math.min(page, pages);
  const slice = visible.slice((current - 1) * pageSize, current * pageSize);
  const onPage = slice.filter(row => ids.includes(row.id)).length;
  function filter(label: string, value: string, set: (value: string) => void, options: string[], labels: Record<string, string> = {}) {
    return <Field label={label}>{control => <select {...control} value={value} onChange={event => { setPage(1); set(event.currentTarget.value); }}>
      <option value="">全部</option>
      {[...new Set(options)].map(option => <option key={option} value={option}>{Object.hasOwn(labels, option) ? labels[option] : option}</option>)}
    </select>}</Field>;
  }
  return <Panel title="子專案清單">
    {!rows.length ? <EmptyState heading="h3" title="尚無子專案" text="消費端建立後會列在這裡，初始狀態為待配置。"/> :
      <div className="ag-stack">
        <div className="subproject-filters">
          <Field label="名稱、外部或內部 ID">{control =>
            <input {...control} type="search" value={query} onChange={event => { setPage(1); setQuery(event.currentTarget.value); }} />}</Field>
          {filter('狀態', status, setStatus, rows.map(row => row.status), statusLabel)}
          {filter('Workspace', workspace, setWorkspace, rows.map(row => row.workspaceId))}
          {filter('建立者', creator, setCreator, rows.map(row => row.accessClient))}
          {filter('最近使用', lastUse, setLastUse, ['never', '7', '30'], { never: '尚未使用', 7: '近 7 天', 30: '近 30 天' })}
        </div>
        <div className="ag-actions"><span role="status">符合 {visible.length} / {rows.length} 筆</span>
          <Button compact onClick={() => { setPage(1); setQuery(''); setStatus(''); setWorkspace(''); setCreator(''); setLastUse(''); }}>清除篩選</Button></div>
        {!visible.length && <EmptyState heading="h3" title="找不到符合條件的子專案" text="請調整搜尋內容或清除篩選。" />}
        {pages > 1 && <nav aria-label="子專案分頁" className="ag-actions">
          <Button disabled={current === 1} onClick={() => setPage(current - 1)}>上一頁</Button>
          <span role="status">第 {current} / {pages} 頁</span>
          <Button disabled={current === pages} onClick={() => setPage(current + 1)}>下一頁</Button>
        </nav>}
        {batch && <div className="ag-actions">
          <span role="status">跨頁已選 {selected.length} / 100 案（本頁 {onPage} 案，其他頁或篩選外 {selected.length - onPage} 案）</span>
          <Button disabled={!selected.length || locked} variant="primary" aria-haspopup="dialog"
            onClick={event => batch(selected, event.currentTarget)}>批次配置</Button>
          <Button disabled={!selected.length || locked} onClick={() => setIds([])}>清除選取</Button>
        </div>}
        {slice.map(row => <div key={row.id} className="subproject-entry">
          {batch && row.status !== 'ARCHIVED' && <label className="admin-check">
            <input type="checkbox" aria-label={'選取 ' + row.externalProjectId} checked={ids.includes(row.id)}
              disabled={locked || (selected.length >= 100 && !ids.includes(row.id))}
              onChange={event => setIds(event.currentTarget.checked ? [...ids, row.id] : ids.filter(id => id !== row.id))} />
          </label>}
          <details className="subproject-row">
            <summary><strong>{row.name}</strong> <code>{row.externalProjectId}</code>
              <StatusBadge>{statusLabel[row.status] ?? row.status}</StatusBadge>
              <span>已配置 {row.configured} / {row.total} · 可用 {row.available}</span></summary>
            <dl className="workbench-facts">
              <div><dt>內部 ID</dt><dd><code>{row.id}</code></dd></div>
              <div><dt>Workspace</dt><dd>{row.workspaceId}</dd></div>
              <div><dt>建立者</dt><dd>{row.accessClient}</dd></div>
              <div><dt>建立時間</dt><dd><DateTime value={row.createdAt} utc /></dd></div>
              <div><dt>最近使用</dt><dd>{row.lastUsedAt ? <DateTime value={row.lastUsedAt} utc /> : '尚未使用'}</dd></div>
            </dl>
            <div className="ag-actions">
            {access && <Button disabled={locked} aria-haspopup="dialog" onClick={event => access(row.id, event.currentTarget)}>授權管理</Button>}
            {manage && row.status !== 'ARCHIVED' && <Button disabled={locked} aria-haspopup="dialog"
              onClick={event => manage(row.id, event.currentTarget)}>管理子專案</Button>}
            {transfer && row.status !== 'ARCHIVED' && <Button disabled={locked} aria-haspopup="dialog"
              onClick={event => transfer(row.id, event.currentTarget)}>移轉子專案</Button>}
            {row.status !== 'ARCHIVED' && (configure ?
              <Button disabled={locked} aria-haspopup="dialog" onClick={event => configure(row.id, event.currentTarget)}>配置與啟停</Button> :
              <p>僅供查閱，無權配置子專案。</p>)}
            </div>
          </details>
        </div>)}
      </div>}
  </Panel>;
}
