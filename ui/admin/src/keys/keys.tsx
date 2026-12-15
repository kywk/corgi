import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError, type AdminClient, type AdminRequest, type AdminScope, type AdminSession, type KeyEntry, type KeyEnvironment } from '../api';
import { DateTime, OneTimeToken, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from '../components';
import { projectHref, scopedHref } from '../routes';
import { expandsGrants, GrantSummary, KeyForm } from './grants';
import { canReadGovernanceSettings } from '../workbench/workbench-access';
import { KeyCostAlertDialog } from './key-cost-alerts';
import { isPendingKeyHandover, KeyHandoverDialog } from './key-handover';
import { matchesKeyLifecycle, millisecondsPerDay, projectKeyStatus, type KeyLifecycleFilter } from './key-lifecycle';
import { KeyRateLimitForm } from './key-rate-limit';
import { canActOnKeyRequest, keyRequestsHref, submitKeyRequest } from './key-requests-api';
import { canSuspendProjectKey, KeySuspensionDialog } from './key-suspension';
import { managementAction, workbenchAction } from '../workbench/workbench-auth';

const environments = { prod: '正式環境', non_prod: '非正式環境' } satisfies Record<KeyEnvironment, string>;
const keyStatuses = { active: '有效', suspended: '已暫停', expired: '已過期', revoked: '已撤銷' } as const;
type IssuedKey = Awaited<ReturnType<AdminClient['rotateKey']>>;

export function WorkspaceKeys({ client, scope: filter, session }: {
  client: AdminClient; scope: AdminScope; session: AdminSession;
}) {
  const workspaceId = filter.workspace_id!;
  const scope = { workspace_id: workspaceId };
  const [projectId, setProjectId] = useState(filter.project_id ?? '');
  const resource = useAdminRead(useCallback(signal => client.keys(workspaceId, signal), [client, workspaceId]));
  const directory = useAdminRead(useCallback(async signal => (await client.projects(workspaceId, signal))
    .filter(p => p.workspace_id === workspaceId), [client, workspaceId]));
  const projects = directory.data ?? [];
  const [conflict, setConflict] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const [search, setSearch] = useState('');
  useEffect(() => {
    const clear = () => setIssued(undefined);
    window.addEventListener('pagehide', clear);
    return () => window.removeEventListener('pagehide', clear);
  }, []);
  const [issuing, setIssuing] = useState(false);
  const [editTarget, setEditTarget] = useState<KeyEntry>();
  const [limitTarget, setLimitTarget] = useState<KeyEntry>();
  const [lifecycleFilter, setLifecycleFilter] = useState<KeyLifecycleFilter>('');
  const [handoverOnly, setHandoverOnly] = useState(false);
  const [handoverTarget, setHandoverTarget] = useState<KeyEntry>();
  const [rotationTarget, setRotationTarget] = useState<KeyEntry>();
  const [suspensionTarget, setSuspensionTarget] = useState<KeyEntry>();
  const [reason, setReason] = useState('');
  const [revokeTarget, setRevokeTarget] = useState<KeyEntry>();
  const [alertTarget, setAlertTarget] = useState<KeyEntry>();
  const [issued, setIssued] = useState<IssuedKey>();
  const [message, setMessage] = useState('');
  const [actionNotice, setActionNotice] = useState('');
  async function lifecycle<T>(operation: Promise<T>, rotating = false): Promise<T> {
    setActionNotice('');
    try {
      return await operation;
    } catch (failure) {
      const stale = failure instanceof AdminError && failure.status === 409;
      if (stale || (rotating && (!(failure instanceof AdminError) || failure.status >= 500))) {
        setActionNotice(stale ? '版本衝突，請比對最新授權後重新確認操作。' : '輪替結果不明，請先查核最新紀錄。');
        setRotationTarget(undefined);
        setSuspensionTarget(undefined);
        setLimitTarget(undefined);
        setRevokeTarget(undefined);
        resource.reload();
        directory.reload();
      }
      throw failure;
    }
  }
  const suspendRequest: AdminRequest = <T,>(path: string, options?: RequestInit, read?: (response: Response) => Promise<T>) =>
    lifecycle(client.request<T>(path, options, read));
  const { busy, error, reset, run } = useAdminAction();
  const locked = Boolean(!directory.data || directory.error || rotationTarget || suspensionTarget || issued || revokeTarget || alertTarget || issuing || editTarget ||
    limitTarget || handoverTarget || resource.loading || resource.error);
  const canIssue = canActOnKeyRequest(session, 'key.issue', scope);
  const masked = !canIssue;
  const canWriteBudget = managementAction(session, 'budget.write', scope);
  const canReadIdlePolicy = canReadGovernanceSettings(session);
  const settings = useAdminRead(client.governanceSettings, undefined, lifecycleFilter === 'idle' && canReadIdlePolicy);
  const loadingIdlePolicy = settings.loading && !settings.data;
  const now = Date.now();
  const keys = resource.data?.items;
  const filtered = keys?.filter(key => (!projectId || key.grants.some(g => g.projectId === projectId)) &&
    key.name.toLowerCase().includes(search.trim().toLowerCase()) && (!handoverOnly || isPendingKeyHandover(key)) &&
    matchesKeyLifecycle(key, lifecycleFilter, now, settings.data));
  const heading = useRef<HTMLHeadingElement>(null);
  const lifecycleSelect = useRef<HTMLSelectElement>(null);
  const handoverFilter = useRef<HTMLSelectElement>(null);
  const confirmationHeading = useRef<HTMLDialogElement>(null);
  const returnFocus = useRef<HTMLButtonElement | HTMLSelectElement | null>(null);

  useEffect(() => {
    if (revokeTarget && !confirmationHeading.current?.open) confirmationHeading.current?.showModal();
  }, [revokeTarget]);

  useEffect(() => {
    if (locked || !returnFocus.current) return;
    const trigger = returnFocus.current;
    returnFocus.current = null;
    if (trigger.isConnected && !trigger.disabled) trigger.focus();
    else heading.current?.focus();
  }, [locked]);

  return <>
    <Panel title="API Keys" headingRef={heading} flush actions={!canIssue ? undefined : <div className="ag-actions">
    <a className="button compact" href={keyRequestsHref(scope)}>檢視申請佇列</a>
    <a className="button compact" href={keyRequestsHref(scope, 'new')}>申請正式環境 Key</a>
    <Button compact variant="primary" disabled={locked}
      onClick={event => { returnFocus.current = event.currentTarget; setIssuing(true); setMessage(''); }}>核發 Key</Button>
  </div>}>
    <div className="ag-panel-body ag-stack">
      <p className="ag-hint">Workspace · {workspaceId}。專案選單只篩選清單。輪替沿用全部專案授權，舊 Key 在重疊期後撤銷。</p>
      {canIssue && <details className="key-summary">
        <summary>管理 Access Client 與核發不同用途的 Key</summary>
        <p>選擇專案進入接入精靈。直接核發新 Key 會建立獨立身分。</p>
        <div className="ag-actions">{projects.filter(p => p.status !== 'archived' &&
          workbenchAction(session, 'settings.read', { workspace_id: workspaceId, project_id: p.id })).map(p =>
          <a className="button" key={p.id} href={projectHref({ workspace_id: workspaceId, project_id: p.id }, undefined, { setup: '1' })}>
            {p.name} · {p.slug || p.id}</a>)}</div>
      </details>}
      <ReadFeedback resource={directory} label="專案" />
      <ReadFeedback resource={resource} label="API Keys" />
      {keys?.length ? <search className="admin-pool-lookup admin-key-filters">
        <TextField type="search" label="搜尋 Key 名稱" value={search} onChange={e => setSearch(e.target.value)} />
        <Field label="篩選專案">{control => <select {...control} value={projectId} onChange={e => setProjectId(e.target.value)}>
          <option value="">全部</option>{projects.map(p => <option key={p.id} value={p.id}>{p.name} · {p.slug || p.id}</option>)}
        </select>}</Field>
        <Field label="生命週期">{control => <select {...control} name="lifecycle" ref={lifecycleSelect}
          value={lifecycleFilter} onChange={event => setLifecycleFilter(event.currentTarget.value as KeyLifecycleFilter)}>
          <option value="">全部</option>
          <option value="idle">閒置</option>
          <option value="expiring">即將到期（30 天內）</option>
        </select>}</Field>
        <Field label="交接狀態">{control => <select {...control} ref={handoverFilter} name="handover"
          value={handoverOnly ? 'pending' : ''} onChange={event => setHandoverOnly(event.currentTarget.value === 'pending')}>
          <option value="">全部</option>
          <option value="pending">待交接</option>
        </select>}</Field>
      </search> : null}
      {lifecycleFilter === 'idle' && !canReadIdlePolicy ? <p className="ag-hint">目前可篩選因閒置而暫停的 Key。</p> : null}
      <ReadFeedback resource={settings} label="閒置門檻" />
      <span role="status" className="ag-sr-only">{(lifecycleFilter || handoverOnly) && !loadingIdlePolicy && filtered
        ? `符合篩選條件的 Key 共 ${filtered.length} 支` : ''}</span>
      {issued ? <OneTimeToken key={issued.key.id} title="已核發 API Key" token={issued.token} onDismiss={() => setIssued(undefined)} /> : null}
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {actionNotice && <Notice message={actionNotice} />}
      {conflict && <Notice message="版本衝突，已重新讀取清單。請比對最新授權後取消編輯並重新選取。" />}
      {uncertain && <Notice message="核發結果不明，請先查核下方最新紀錄與申請佇列，再決定是否重新建立。" />}
      {(issuing || editTarget) && resource.data && directory.data && <KeyForm entry={editTarget} projects={projects}
        revision={resource.data.revision} maxDays={resource.data.nonProdMaxDays} conflict={conflict || uncertain}
        onCancel={() => { setIssuing(false); setEditTarget(undefined); setConflict(false); setUncertain(false); }}
        onSave={async values => {
          try {
            const review = values.environment === 'prod' && (!editTarget || expandsGrants(editTarget.grants, values.grants));
            if (editTarget && !review) {
              const { environment: _environment, expiresAt, ...patch } = values;
              await client.updateKey(editTarget, expiresAt !== editTarget.expiresAt ? { ...patch, expiresAt } : patch);
              setMessage(`已更新「${editTarget.name}」。`);
            } else if (values.environment === 'prod') {
              const request = await submitKeyRequest(client.request, scope, { ...values, replacesLineageId: editTarget?.lineageId });
              return keyRequestsHref(scope, request.id);
            } else {
              setIssued(await client.issueKey(workspaceId, values));
            }
          } catch (error) {
            if (error instanceof AdminError && error.status === 409) setConflict(true);
            else if ((!editTarget || values.environment === 'prod') && (!(error instanceof AdminError) || error.status >= 500)) setUncertain(true);
            resource.reload();
            directory.reload();
            throw error;
          }
          setIssuing(false);
          setEditTarget(undefined);
          resource.reload();
          directory.reload();
        }} />}
      {limitTarget ? <KeyRateLimitForm key={limitTarget.id} entry={limitTarget}
        onCancel={() => setLimitTarget(undefined)} onSave={async limits => {
          await lifecycle(client.updateKey(limitTarget, limits));
          resource.reload();
          setMessage(`已更新「${limitTarget.name}」的流量限制。`);
          setLimitTarget(undefined);
        }} /> : null}
      {rotationTarget ? <KeyRotationDialog key={rotationTarget.id} target={rotationTarget}
        onRotate={days => lifecycle(client.rotateKey(rotationTarget, days), true)}
        onRotated={result => {
          setIssued(result);
          setRotationTarget(undefined);
          resource.reload();
        }} onDismiss={() => {
          setRotationTarget(undefined);
        }} /> : null}
      {alertTarget ? <KeyCostAlertDialog key={alertTarget.id} target={alertTarget} request={client.request}
        onDismiss={() => setAlertTarget(undefined)} /> : null}
      {suspensionTarget ? <KeySuspensionDialog key={suspensionTarget.id} entry={suspensionTarget} request={suspendRequest}
        onDismiss={() => setSuspensionTarget(undefined)} onSaved={updated => {
          resource.reload();
          setMessage(`已${updated.status === 'suspended' ? '暫停' : '恢復'}「${updated.name}」。`);
        }} /> : null}
      {handoverTarget ? <KeyHandoverDialog key={handoverTarget.id} entry={handoverTarget} request={client.request}
        onDismiss={() => setHandoverTarget(undefined)}
        onReload={() => {
          setHandoverTarget(undefined);
          resource.reload();
        }}
        onClaimed={() => {
          resource.reload();
          setMessage(`已接手「${handoverTarget.name}」。`);
          returnFocus.current = handoverFilter.current;
          setHandoverTarget(undefined);
        }} /> : null}
      {revokeTarget ? <dialog className="admin-key-dialog" ref={confirmationHeading} aria-label="撤銷 Key" onCancel={e => { e.preventDefault(); if (!busy) setRevokeTarget(undefined); }}>
        <div>
          <h3>撤銷 Key</h3>
          <TextField label="撤銷原因" value={reason} required readOnly={busy} onChange={e => setReason(e.target.value)} />
          <p><strong>{revokeTarget.name}</strong> <code>{revokeTarget.id}</code></p>
          <p>撤銷後無法恢復，將拒絕所有新請求。受影響專案 · {revokeTarget.grants.map(g => g.projectId).join("、")}</p>
        </div>
        {error ? <Notice message={error} /> : null}
        <div className="ag-actions">
          <Button variant="danger-outline" disabled={busy || !reason.trim()} onClick={() => { void run(async () => {
            await lifecycle(client.revokeKey(revokeTarget, reason.trim()));
            setMessage(`已撤銷「${revokeTarget.name}」。`);
            setRevokeTarget(undefined);
            resource.reload();
          }); }}>{busy ? '處理中…' : '確認撤銷'}</Button>
          <Button disabled={busy} onClick={() => setRevokeTarget(undefined)}>取消</Button>
        </div>
      </dialog> : null}
    </div>
    {filtered?.length ? <DataTable caption="已核發的 API Keys" className="admin-keys-table">
      <thead><tr><th scope="col">Key 與可存取專案</th><th scope="col">中繼資料</th><th scope="col">時間</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
      <tbody>{filtered.map(key => {
        const status = projectKeyStatus(key, now);
        const pendingHandover = isPendingKeyHandover(key);
        const overdueHandover = key.handoverState === 'suspended_pending';
        const canSuspend = (status === 'active' || status === 'suspended') &&
          !overdueHandover && canSuspendProjectKey(session, key);
        const suspensionLabel = status === 'suspended' ? '恢復' : '暫停';
        const canManage = status !== 'revoked' && canIssue;
        const canSetAlert = canWriteBudget && status !== 'revoked' && key.grants.some(g => g.enabled);
        return <tr key={key.id} role="row">
          <th scope="row" role="rowheader">
            {key.name}
            {!masked && key.accessClient && <span className="admin-subline">Access Client <code>{key.accessClient}</code></span>}
            {directory.loading && !directory.data ? <span className="admin-subline">正在載入專案授權…</span> :
              <GrantSummary entry={key} projects={projects} masked={masked} />}
            {!masked && workbenchAction(session, 'audit.read', scope) && <a href={scopedHref('audit', scope, undefined, undefined, { q: key.lineageId })}>稽核紀錄</a>}
            {!masked && key.maskedKey && <code className="admin-subline">{key.maskedKey}</code>}
            {!masked && <code className="admin-subline">{key.id}</code>}
            {!masked && <span className="admin-subline">譜系 ID <code>{key.lineageId}</code></span>}
            {!masked && key.supersedesKeyId ? <span className="admin-subline">前任 Key <code>{key.supersedesKeyId}</code></span> : null}
          </th>
          <td role="cell">
            <dl className="admin-key-dates admin-key-metadata">
              <div><dt>環境</dt><dd>{key.environment ? environments[key.environment] : '未指定'}</dd></div>
              <div><dt>負責人</dt><dd>{masked ? '已遮罩' : key.owner ?? '未指定'}</dd></div>
              <div><dt>所屬團隊</dt><dd>{masked ? '已遮罩' : key.owningTeam ?? '未指定'}</dd></div>
              {!masked && key.description ? <div><dt>說明</dt><dd>{key.description}</dd></div> : null}
            </dl>
          </td>
          <td role="cell"><dl className="admin-key-dates">
            <div><dt>建立時間</dt><dd><DateTime value={key.createdAt} /></dd></div>
            <div><dt>有效期限</dt><dd>{key.expiresAt ? <DateTime value={key.expiresAt} utc /> : '未設定'}</dd></div>
            <div><dt>最後使用</dt><dd>{key.lastUsedAt ? <DateTime value={key.lastUsedAt} /> : '尚未使用'}</dd></div>
            {key.revokeAfter && !key.revokedAt ? <div><dt>預定撤銷</dt><dd><DateTime value={key.revokeAfter} utc /></dd></div> : null}
          </dl></td>
          <td role="cell"><StatusBadge tone={status === 'active' ? 'success' : 'neutral'}>{keyStatuses[status]}</StatusBadge>
            {pendingHandover ? <span className="admin-subline">{overdueHandover ? '交接逾期，待接手' : '待交接'}</span> : null}
            {!masked && <dl className="admin-key-dates">
              <div><dt>每秒請求數上限</dt><dd>{key.rateLimitRps || '不限'}</dd></div>
              <div><dt>並行上限</dt><dd>{key.maxConcurrency || '不限'}</dd></div>
            </dl>}
            {!masked && key.suspendedReason ? <dl className="admin-key-dates admin-key-metadata">
              <div><dt>暫停原因</dt><dd>{key.suspendedReason}</dd></div>
            </dl> : null}
            {key.revokedAt ? <span className="admin-subline"><DateTime value={key.revokedAt} /></span> : null}</td>
          <td role="cell">{canManage || canSetAlert || canSuspend ? <div className="ag-actions">
            {canManage && pendingHandover ? <Button compact disabled={locked} aria-haspopup="dialog" aria-label={`接手 ${key.name}`}
              onClick={event => {
                returnFocus.current = event.currentTarget;
                setHandoverTarget(key);
                setMessage('');
              }}>接手</Button> : null}
            {canSuspend ? <Button compact disabled={locked} aria-haspopup="dialog" aria-label={`${suspensionLabel} ${key.name}`}
              onClick={event => {
                returnFocus.current = event.currentTarget;
                setSuspensionTarget(key);
                setMessage('');
              }}>{suspensionLabel}</Button> : null}
            {canSetAlert ? <Button compact disabled={locked} aria-label={`設定 ${key.name} 的成本警示`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setAlertTarget(key);
              setMessage('');
            }}>成本警示</Button> : null}
            {canManage ? <Button compact disabled={locked} aria-label={`編輯 ${key.name} 的授權與資料`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setEditTarget(key);
              setMessage('');
            }}>編輯授權與資料</Button> : null}
            {canManage ? <Button compact disabled={locked} aria-label={`設定 ${key.name} 的流量限制`}
              onClick={event => {
                returnFocus.current = event.currentTarget;
                setLimitTarget(key);
                setMessage('');
              }}>流量限制</Button> : null}
            {canManage && !key.revokeAfter ? <Button compact disabled={locked} aria-label={`輪替 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setRotationTarget(key);
              setMessage('');
            }}>輪替</Button> : null}
            {canManage ? <a className="button compact" href={keyRequestsHref(scope, 'new', key.lineageId)}
              aria-label={`為 ${key.name} 申請新譜系`}>申請新譜系</a> : null}
            {canManage ? <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              reset();
              setReason('');
              setRevokeTarget(key);
              setMessage('');
            }}>撤銷</Button> : null}
          </div> : <span className="ag-hint">—</span>}</td>
        </tr>;
      })}</tbody>
    </DataTable> : loadingIdlePolicy ? null : keys?.length ? <div className="ag-panel-body">
      <EmptyState title={handoverOnly && !lifecycleFilter ? '目前沒有待交接的 API Keys' : '沒有符合篩選條件的 API Keys'} heading="h3" />
      <Button compact onClick={() => {
        setProjectId(''); setSearch(''); setLifecycleFilter('');
        setHandoverOnly(false);
        lifecycleSelect.current?.focus();
      }}>清除篩選</Button>
    </div> : resource.data && !issuing && !issued ? <EmptyState title="尚無 API Keys" text="核發後，請將憑證存入對應服務的機密設定。" heading="h3" /> : null}
  </Panel>
  </>;
}

function KeyRotationDialog({ target, onRotate, onRotated, onDismiss }: {
  target: KeyEntry;
  onRotate: (days?: number) => Promise<IssuedKey>;
  onRotated: (result: IssuedKey) => void;
  onDismiss: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [openedAt] = useState(Date.now);
  const [overlap, setOverlap] = useState('');
  const { busy, error, run } = useAdminAction();
  const days = overlap ? Number(overlap) : undefined;
  const estimate = days && Number.isSafeInteger(days) && days >= 1 ? new Date(openedAt + days * millisecondsPerDay) : undefined;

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
      void run(async () => {
        const result = await onRotate(days);
        dialog.current?.close();
        onRotated(result);
      });
    }}>
      <h1 id={title}>輪替 Key</h1>
      <p><strong>{target.name}</strong> <code>{target.id}</code></p>
      <p>受影響專案 · {target.grants.map(g => g.projectId).join('、')}</p>
      <TextField name="overlapDays" label="重疊期（天）" type="number" min={1} step={1}
        hint="留空時套用平台的治理預設。" value={overlap} readOnly={busy}
        onChange={event => setOverlap(event.currentTarget.value)} />
      {estimate && Number.isFinite(estimate.valueOf())
        ? <p>舊 Key 預估撤銷時間 <output><DateTime value={estimate.toISOString()} utc /></output></p> : null}
      {error ? <Notice message={error} /> : null}
      <div className="ag-actions">
        <Button disabled={busy} onClick={dismiss}>取消</Button>
        <Button type="submit" variant="primary" disabled={busy}>{busy ? '處理中…' : '確認輪替'}</Button>
      </div>
    </form>
  </dialog>;
}
