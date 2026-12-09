import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, AdminSession, KeyEntry, KeyEnvironment, KeyIssue, KeyMetadataEdit, Project, Workspace } from './api';
import { AdminForm, DateTime, field, identifier, IdentifierList, OneTimeToken, Panel, ReadFeedback,
  TextAreaField, TextField, useAdminAction, useAdminRead } from './components';
import { canReadGovernanceSettings } from './governance-settings';
import { KeyCostAlertDialog } from './key-cost-alerts';
import { isPendingKeyHandover, KeyHandoverDialog } from './key-handover';
import { matchesKeyLifecycle, millisecondsPerDay, projectKeyStatus, type KeyLifecycleFilter } from './key-lifecycle';
import { KeyRateLimitForm } from './key-rate-limit';
import { keyRequestsHref } from './key-requests-api';
import { canSuspendProjectKey, KeySuspensionDialog } from './key-suspension';

const roles = { project: '消費端服務', project_admin: 'Project 管理者' } as const;
const environments = { prod: '正式環境', non_prod: '非正式環境' } satisfies Record<KeyEnvironment, string>;
const keyStatuses = { active: '有效', suspended: '已暫停', expired: '已過期', revoked: '已撤銷' } as const;
type IssuedKey = Awaited<ReturnType<AdminClient['rotateKey']>>;

export function ProjectKeys({ client, project, platformAdmin, workspaceId, session, canWriteBudget = true, canApproveKey }: {
  client: AdminClient; project: Pick<Project, 'id' | 'status'> & Partial<Pick<Project, 'limits'>>;
  platformAdmin: boolean; workspaceId?: string; session?: AdminSession;
  canWriteBudget?: boolean; canApproveKey?: (key: KeyEntry) => boolean;
}) {
  const projectId = project.id;
  const archived = project.status === 'archived';
  const resource = useAdminRead(useCallback(signal => client.keys(projectId, signal), [client, projectId]));
  const workspaces = useAdminRead(useCallback(signal => client.workspaces(projectId, signal), [client, projectId]));
  const [issuing, setIssuing] = useState(false);
  const [editTarget, setEditTarget] = useState<KeyEntry>();
  const [limitTarget, setLimitTarget] = useState<KeyEntry>();
  const [metadataFilter, setMetadataFilter] = useState('');
  const [lifecycleFilter, setLifecycleFilter] = useState<KeyLifecycleFilter>('');
  const [handoverOnly, setHandoverOnly] = useState(false);
  const [handoverTarget, setHandoverTarget] = useState<KeyEntry>();
  const [rotationTarget, setRotationTarget] = useState<KeyEntry>();
  const [suspensionTarget, setSuspensionTarget] = useState<KeyEntry>();
  const [revokeTarget, setRevokeTarget] = useState<KeyEntry>();
  const [alertTarget, setAlertTarget] = useState<KeyEntry>();
  const [issued, setIssued] = useState<IssuedKey>();
  const [message, setMessage] = useState('');
  const { busy, error, reset, run } = useAdminAction();
  const locked = Boolean(issued || revokeTarget || alertTarget || issuing || editTarget ||
    limitTarget || handoverTarget || resource.loading || resource.error);
  const canReadIdlePolicy = session ? canReadGovernanceSettings(session) : platformAdmin;
  const settings = useAdminRead(client.governanceSettings, undefined, lifecycleFilter === 'idle' && canReadIdlePolicy);
  const loadingIdlePolicy = settings.loading && !settings.data;
  const now = Date.now();
  const keys = resource.data?.filter(key => !workspaceId || key.workspace_ids.length === 1 && key.workspace_ids[0] === workspaceId);
  const filtered = keys?.filter(key => (!handoverOnly || isPendingKeyHandover(key)) &&
    (!metadataFilter || Boolean(key.metadata_complete) === (metadataFilter === 'complete')) &&
    matchesKeyLifecycle(key, lifecycleFilter, now, settings.data));
  const heading = useRef<HTMLHeadingElement>(null);
  const lifecycleSelect = useRef<HTMLSelectElement>(null);
  const handoverFilter = useRef<HTMLSelectElement>(null);
  const confirmationHeading = useRef<HTMLHeadingElement>(null);
  const returnFocus = useRef<HTMLButtonElement | HTMLSelectElement | null>(null);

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

  const requestScope = { project_id: projectId, workspace_id: workspaceId };
  return <Panel title="API Keys" headingRef={heading} flush actions={archived ? undefined : <div className="ag-actions">
    <a className="button compact" href={keyRequestsHref(requestScope, 'new')}>申請正式環境 Key</a>
    <Button compact variant="primary" disabled={locked}
      onClick={event => { returnFocus.current = event.currentTarget; setIssuing(true); setMessage(''); }}>核發 Key</Button>
  </div>}>
    <div className="ag-panel-body ag-stack">
      <p className="ag-hint">消費端服務需在宿主後端配置 Project Key。輪替會沿用譜系，舊 Key 會在重疊期結束後自動撤銷。Key 到期後，新的請求會被拒絕，執行中的任務可完成。</p>
      <ReadFeedback resource={resource} label="API Keys" />
      {keys?.length ? <search className="admin-pool-lookup admin-key-filters">
        <Field label="中繼資料">{control => <select {...control} name="metadata"
          value={metadataFilter} onChange={event => setMetadataFilter(event.currentTarget.value)}>
          <option value="">全部</option>
          <option value="incomplete">未指定</option>
          <option value="complete">已補齊</option>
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
      <span role="status" className="ag-sr-only">{(metadataFilter || lifecycleFilter || handoverOnly) && !loadingIdlePolicy && filtered
        ? `符合篩選條件的 Key 共 ${filtered.length} 支` : ''}</span>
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
      {editTarget ? <EditKeyMetadataForm key={editTarget.id} entry={editTarget}
        canBackfillNonProd={platformAdmin || Boolean(canApproveKey?.(editTarget))}
        onCancel={() => setEditTarget(undefined)} onSave={async values => {
          await client.updateKeyMetadata(projectId, editTarget.id, values);
          setMessage(`已更新「${editTarget.name}」的中繼資料。`);
          setEditTarget(undefined);
          resource.reload();
        }} /> : null}
      {limitTarget ? <KeyRateLimitForm key={limitTarget.id} entry={limitTarget} ceiling={project.limits}
        onCancel={() => setLimitTarget(undefined)} onSave={async limits => {
          const updated = await client.updateKeyMetadata(projectId, limitTarget.id, limits);
          resource.replace((resource.data ?? []).map(key => key.id === updated.id ? updated : key));
          setMessage(`已更新「${updated.name}」的流量限制。`);
          setLimitTarget(undefined);
        }} /> : null}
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
      {suspensionTarget ? <KeySuspensionDialog key={suspensionTarget.id} entry={suspensionTarget} request={client.request}
        onDismiss={() => setSuspensionTarget(undefined)} onSaved={updated => {
          resource.replace((resource.data ?? []).map(entry => entry.id === updated.id ? updated : entry));
          setMessage(`已${updated.status === 'suspended' ? '暫停' : '恢復'}「${updated.name}」。`);
        }} /> : null}
      {handoverTarget ? <KeyHandoverDialog key={handoverTarget.id} entry={handoverTarget} request={client.request}
        onDismiss={() => setHandoverTarget(undefined)}
        onReload={() => {
          setHandoverTarget(undefined);
          resource.reload();
        }}
        onClaimed={updated => {
          resource.replace((resource.data ?? []).map(entry => entry.id === updated.id ? updated : entry));
          setMessage(`已接手「${updated.name}」。`);
          returnFocus.current = handoverFilter.current;
          setHandoverTarget(undefined);
        }} /> : null}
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
    {filtered?.length ? <DataTable caption="已核發的 API Keys" className="admin-keys-table">
      <thead><tr><th scope="col">Key</th><th scope="col">角色／範圍</th><th scope="col">中繼資料</th><th scope="col">時間</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
      <tbody>{filtered.map(key => {
        const status = projectKeyStatus(key, now);
        const pendingHandover = isPendingKeyHandover(key);
        const overdueHandover = key.handover_state === 'suspended_pending';
        const canSuspend = !archived && (status === 'active' || status === 'suspended') &&
          !overdueHandover && (session ? canSuspendProjectKey(session, key) : platformAdmin);
        const suspensionLabel = status === 'suspended' ? '恢復' : '暫停';
        const canManage = !archived && !key.revoked_at && (platformAdmin || key.role === 'project');
        const canSetAlert = !archived && canWriteBudget && key.role === 'project';
        return <tr key={key.id} role="row">
          <th scope="row" role="rowheader">
            {key.name}
            <code className="admin-subline">{key.id}</code>
            <span className="admin-subline">譜系 ID {key.lineage_id ? <code>{key.lineage_id}</code> : '—'}</span>
            {key.supersedes_key_id ? <span className="admin-subline">前任 Key <code>{key.supersedes_key_id}</code></span> : null}
          </th>
          <td role="cell">{roles[key.role]}<IdentifierList values={key.workspace_ids} /></td>
          <td role="cell">
            {!key.metadata_complete ? <StatusBadge tone="danger" dot={false}>中繼資料未指定</StatusBadge> : null}
            <dl className="admin-key-dates admin-key-metadata">
              <div><dt>環境</dt><dd>{key.environment ? environments[key.environment] : '未指定'}</dd></div>
              <div><dt>負責人</dt><dd>{key.owner_actor_id ?? '未指定'}</dd></div>
              <div><dt>所屬團隊</dt><dd>{key.owning_team ?? '未指定'}</dd></div>
              {key.description ? <div><dt>說明</dt><dd>{key.description}</dd></div> : null}
            </dl>
          </td>
          <td role="cell"><dl className="admin-key-dates">
            <div><dt>建立時間</dt><dd><DateTime value={key.created_at} /></dd></div>
            <div><dt>有效期限</dt><dd>{key.expires_at ? <DateTime value={key.expires_at} utc /> : '未設定'}</dd></div>
            <div><dt>最後使用</dt><dd>{key.last_used_at ? <DateTime value={key.last_used_at} /> : '尚未使用'}</dd></div>
            {key.revoke_after && !key.revoked_at ? <div><dt>預定撤銷</dt><dd><DateTime value={key.revoke_after} utc /></dd></div> : null}
          </dl></td>
          <td role="cell"><StatusBadge tone={status === 'active' ? 'success' : 'neutral'}>{keyStatuses[status]}</StatusBadge>
            {pendingHandover ? <span className="admin-subline">{overdueHandover ? '交接逾期，待接手' : '待交接'}</span> : null}
            {key.role === 'project' ? <dl className="admin-key-dates">
              <div><dt>每秒請求數上限</dt><dd>{key.rate_limit_rps || '不限'}</dd></div>
              <div><dt>並行上限</dt><dd>{key.max_concurrency || '不限'}</dd></div>
            </dl> : null}
            {key.suspended_reason ? <dl className="admin-key-dates admin-key-metadata">
              <div><dt>暫停原因</dt><dd>{key.suspended_reason}</dd></div>
            </dl> : null}
            {key.revoked_at ? <span className="admin-subline"><DateTime value={key.revoked_at} /></span> : null}</td>
          <td role="cell">{canManage || canSetAlert || canSuspend ? <div className="ag-actions">
            {canManage && pendingHandover ? <Button compact disabled={locked} aria-haspopup="dialog" aria-label={`接手 ${key.name}`}
              onClick={event => {
                returnFocus.current = event.currentTarget;
                setHandoverTarget(key);
                setMessage('');
              }}>接手</Button> : null}
            {canSuspend ? <Button compact disabled={locked} aria-haspopup="dialog" aria-label={`${suspensionLabel} ${key.name}`}
              onClick={() => {
                setSuspensionTarget(key);
                setMessage('');
              }}>{suspensionLabel}</Button> : null}
            {canSetAlert ? <Button compact disabled={locked} aria-label={`設定 ${key.name} 的成本警示`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setAlertTarget(key);
              setMessage('');
            }}>成本警示</Button> : null}
            {canManage ? <Button compact disabled={locked} aria-label={`編輯 ${key.name} 的中繼資料`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setEditTarget(key);
              setMessage('');
            }}>編輯中繼資料</Button> : null}
            {canManage && key.role === 'project' ? <Button compact disabled={locked} aria-label={`設定 ${key.name} 的流量限制`}
              onClick={event => {
                returnFocus.current = event.currentTarget;
                setLimitTarget(key);
                setMessage('');
              }}>流量限制</Button> : null}
            {canManage && !key.revoke_after && key.metadata_complete ? <Button compact disabled={locked} aria-label={`輪替 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              setRotationTarget(key);
              setMessage('');
            }}>輪替</Button> : null}
            {canManage && key.role === 'project' ? <a className="button compact" href={keyRequestsHref(requestScope, 'new', key.lineage_id ?? key.id)}
              aria-label={`為 ${key.name} 申請新譜系`}>申請新譜系</a> : null}
            {canManage ? <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${key.name}`} onClick={event => {
              returnFocus.current = event.currentTarget;
              reset();
              setRevokeTarget(key);
              setMessage('');
            }}>撤銷</Button> : null}
          </div> : <span className="ag-hint">—</span>}</td>
        </tr>;
      })}</tbody>
    </DataTable> : loadingIdlePolicy ? null : keys?.length ? <div className="ag-panel-body">
      <EmptyState title={handoverOnly && !metadataFilter && !lifecycleFilter ? '目前沒有待交接的 API Keys' : '沒有符合篩選條件的 API Keys'} heading="h3" />
      <Button compact onClick={() => {
        setMetadataFilter('');
        setLifecycleFilter('');
        setHandoverOnly(false);
        lifecycleSelect.current?.focus();
      }}>清除篩選</Button>
    </div> : resource.data && !issuing && !issued ? <EmptyState title="尚無 API Keys" text="核發後，請將憑證存入對應服務的機密設定。" heading="h3" /> : null}
  </Panel>;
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
      <TextField name="overlap_days" label="重疊期（天）" type="number" min={1} step={1}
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

function IssueKeyForm({ workspaces, platformAdmin, singleWorkspace, onCancel, onSave }: {
  workspaces: Workspace[]; platformAdmin: boolean; singleWorkspace: boolean; onCancel: () => void;
  onSave: (data: KeyIssue) => Promise<void>;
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
    const metadata = readMetadata(data, form);
    if (!metadata || field(data, 'environment') !== 'non_prod') return;
    await onSave({ ...metadata, environment: 'non_prod', name: field(data, 'name').trim(), role, workspace_ids: workspaceIds });
  }}>
    <TextField label="名稱" name="name" maxLength={256} required />
    <Field label="環境" required hint="正式環境 Key 需經申請單核發。">{control => <select {...control} name="environment" defaultValue="">
      <option value="" disabled>請選擇環境</option>
      <option value="non_prod">{environments.non_prod}</option>
    </select>}</Field>
    <KeyMetadataFields />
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

export function KeyMetadataFields({ entry }: { entry?: KeyEntry }) {
  return <>
    <TextField label="負責人 ID" name="owner_actor_id" {...identifier} defaultValue={entry?.owner_actor_id ?? ''} required />
    <TextField label="所屬團隊" name="owning_team" {...identifier} defaultValue={entry?.owning_team ?? ''} required />
    <TextAreaField label="用途說明" name="description" rows={2} maxLength={256} defaultValue={entry?.description ?? ''} required
      onInput={event => event.currentTarget.setCustomValidity('')} />
  </>;
}

export function readMetadata(data: FormData, form: HTMLFormElement) {
  const description = field(data, 'description').trim();
  if (!description) {
    const control = form.elements.namedItem('description') as HTMLTextAreaElement;
    control.setCustomValidity('請填寫用途說明。');
    control.reportValidity();
    return;
  }
  return { owner_actor_id: field(data, 'owner_actor_id'), owning_team: field(data, 'owning_team'), description };
}

function EditKeyMetadataForm({ entry, canBackfillNonProd, onSave, onCancel }: {
  entry: KeyEntry; canBackfillNonProd: boolean; onSave: (data: KeyMetadataEdit) => Promise<void>; onCancel: () => void;
}) {
  return <AdminForm title="編輯 Key 中繼資料" submit="儲存中繼資料" focusOnMount onCancel={onCancel} onSave={async (data, form) => {
    const metadata = readMetadata(data, form);
    if (!metadata) return;
    const environment = field(data, 'environment');
    await onSave({ ...metadata, environment: environment === 'prod' || environment === 'non_prod' ? environment : undefined });
  }}>
    <p><strong>{entry.name}</strong> <code>{entry.id}</code></p>
    {entry.environment ? <p>環境 {environments[entry.environment]}</p> :
      <Field label="補登環境" hint="環境只能補登一次。已指定的環境如需變更，請走申請單。">{control =>
        <select {...control} name="environment" defaultValue="">
          <option value="">稍後補登</option>
          <option value="prod">{environments.prod}</option>
          {canBackfillNonProd ? <option value="non_prod">{environments.non_prod}</option> : null}
        </select>}</Field>}
    <KeyMetadataFields entry={entry} />
  </AdminForm>;
}
