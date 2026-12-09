import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, AdminScope, AdminSession } from './api';
import { AdminForm, DateTime, field, identifier, IdentifierList, OneTimeToken, Panel, ReadFeedback,
  TextAreaField, TextField, useAdminAction, useAdminRead } from './components';
import { canActOnKeyRequest, claimKeyRequest, decideKeyRequest, keyRequestsHref, keyRequestStatuses,
  readKeyRequests, submitKeyRequest } from './key-requests-api';
import type { KeyRequest, KeyRequestStatus } from './key-requests-api';
import { KeyMetadataFields, readMetadata } from './keys';
import { projectHref } from './routes';
import type { AdminRoute } from './routes';
import './key-requests.css';

const statusTones = {
  pending: 'active', approved: 'success', rejected: 'danger', expired: 'neutral', issued: 'success',
} as const;
const requestFilters = [['', '全部'], ...Object.entries(keyRequestStatuses)];

function RequestStatus({ status }: { status: KeyRequestStatus }) {
  return <StatusBadge tone={statusTones[status]}>{keyRequestStatuses[status]}</StatusBadge>;
}

export function KeyRequestsPage({ client, route, session }: { client: AdminClient; route: AdminRoute; session: AdminSession }) {
  const scope = route.scope;
  const pageKey = JSON.stringify([session.actor?.id, session.actor?.kind, scope.project_id, scope.workspace_id, route.id]);
  if (route.id === 'new') return <KeyRequestFormPage key={pageKey} client={client} scope={scope} session={session}
    lineage={route.query.get('replaces_lineage_id') ?? undefined} />;
  return <KeyRequestReadPage key={pageKey} client={client} scope={scope} session={session} id={route.id}
    focus={route.query.get('focus') ?? undefined} />;
}

function KeyRequestFormPage({ client, scope, session, lineage }: {
  client: AdminClient; scope: AdminScope; session: AdminSession; lineage?: string;
}) {
  const project = scope.project_id;
  const allowed = Boolean(project && canActOnKeyRequest(session, 'key.issue', scope));
  const workspaces = useAdminRead(useCallback(signal => client.workspaces(project!, signal), [client, project]), undefined, allowed);
  const [scopeError, setScopeError] = useState(false);
  const workspaceError = useId();
  const available = workspaces.data?.filter(item => item.enabled && canActOnKeyRequest(session, 'key.issue', {
    project_id: project, workspace_id: item.id,
  }));
  const back = keyRequestsHref(scope);
  if (!project || !allowed) return <>
    <PageHeader title="申請正式環境 Key" />
    <Notice message="請從具核發權限的 Project 開啟申請。" />
    <a href={back}>返回 Key 申請單</a>
  </>;
  return <div className="ag-stack admin-key-requests">
    <PageHeader title="申請正式環境 Key" description={`Project ${project}`} />
    <div className="ag-panel"><div className="ag-panel-body" onSubmitCapture={event => {
      const form = event.target;
      if (!(form instanceof HTMLFormElement) || form.querySelector('input[name="workspace_ids"]:checked')) return;
      event.preventDefault();
      event.stopPropagation();
      setScopeError(true);
      form.querySelector<HTMLInputElement>('input[name="workspace_ids"]')?.focus();
    }}>
      <ReadFeedback resource={workspaces} label=" Workspace" />
      {available?.length && !workspaces.error ? <AdminForm title="申請資料" submit="送出申請" focusOnMount
        onCancel={() => { window.location.hash = back; }} onSave={async (data, form) => {
          const workspaceIds = data.getAll('workspace_ids').map(String);
          const metadata = readMetadata(data, form);
          if (!metadata) return;
          const expires = field(data, 'expires_at');
          const result = await submitKeyRequest(client.request, project, {
            ...metadata, name: field(data, 'name').trim(), workspace_ids: workspaceIds,
            expires_at: expires ? new Date(expires).toISOString() : undefined,
            replaces_lineage_id: field(data, 'replaces_lineage_id') || undefined,
          });
          if (form.isConnected) window.location.hash = keyRequestsHref(scope, result.id);
        }}>
        <TextField label="名稱" name="name" maxLength={256} required />
        <KeyMetadataFields />
        <fieldset className="admin-options" aria-describedby={scopeError ? workspaceError : undefined} onChange={() => setScopeError(false)}>
          <legend>授權 Workspace</legend>
          {available.map(item => <label className="admin-check" key={item.id}>
            <input name="workspace_ids" type="checkbox" value={item.id} defaultChecked={item.id === scope.workspace_id || available.length === 1} />
            <span>{item.name ?? item.id} {item.name && item.name !== item.id ? <code>{item.id}</code> : null}</span>
          </label>)}
          {scopeError ? <p className="ag-field-error" id={workspaceError} role="alert">請選擇至少一個 Workspace。</p> : null}
        </fieldset>
        <TextField label="Key 到期時間（本地時間）" name="expires_at" type="datetime-local"
          hint="留空時，領取後套用 Gateway 的預設期限。" />
        <TextField label="原譜系 ID" name="replaces_lineage_id" {...identifier} defaultValue={lineage}
          hint="擴大範圍或改為正式環境時填寫。領取後會建立新譜系。" />
      </AdminForm> : available?.length === 0 && !workspaces.error ? <EmptyState heading="h3" title="目前沒有可申請的 Workspace" /> : null}
    </div></div>
    {!available?.length ? <a className="admin-key-request-link" href={back}>返回 Key 申請單</a> : null}
  </div>;
}

function KeyRequestReadPage({ client, scope, session, id, focus }: {
  client: AdminClient; scope: AdminScope; session: AdminSession; id: string; focus?: string;
}) {
  const [status, setStatus] = useState('');
  const { project_id: project, workspace_id: workspace } = scope;
  const resource = useAdminRead(useCallback(signal => readKeyRequests(client.request, {
    project_id: project, workspace_id: workspace,
  }, status, signal), [client, project, workspace, status]));
  const returnFocus = useRef<HTMLAnchorElement>(null);
  const restored = useRef(false);
  useEffect(() => {
    if (focus && !restored.current && returnFocus.current) {
      returnFocus.current.focus();
      restored.current = true;
    }
  }, [resource.data, focus]);

  if (id) {
    const item = resource.data?.find(row => row.id === id);
    if (item && !resource.error) return <KeyRequestDetails item={item} client={client} session={session} reload={resource.reload}
      back={keyRequestsHref(scope, undefined, undefined, id)} />;
    return <div className="ag-stack admin-key-requests">
      <PageHeader title="Key 申請單" />
      <ReadFeedback resource={resource} label="申請單" />
      {resource.data && !resource.error ? <EmptyState title="查無這筆申請單" /> : null}
      <a className="admin-key-request-link" href={keyRequestsHref(scope)}>返回審核佇列</a>
    </div>;
  }

  const canSubmit = Boolean(project && canActOnKeyRequest(session, 'key.issue', scope));
  return <div className="ag-stack admin-key-requests">
    <PageHeader title="Key 申請單" description={project ? `Project ${project}${workspace ? ` / Workspace ${workspace}` : ''}` : undefined}
      actions={canSubmit ? <a className="button primary" href={keyRequestsHref(scope, 'new')}>申請正式環境 Key</a> : undefined} />
    <Panel title="審核佇列" flush>
      <div className="ag-panel-body ag-stack">
        <fieldset className="admin-options">
          <legend>申請狀態</legend>
          <div className="admin-key-request-filter">
            {requestFilters.map(([value, label]) => <label className="admin-check" key={value}>
              <input name="key-request-status" type="radio" value={value} checked={status === value}
                onChange={event => setStatus(event.currentTarget.value)} />
              <span>{label}</span>
            </label>)}
          </div>
        </fieldset>
        <ReadFeedback resource={resource} label="申請單" />
      </div>
      {!resource.error && resource.data?.length ? <DataTable caption="正式環境 Key 申請單" className="admin-key-request-table">
        <thead><tr><th scope="col">申請</th><th scope="col">狀態</th></tr></thead>
        <tbody>{resource.data.map(item => <tr key={item.id}>
          <th scope="row"><a ref={item.id === focus ? returnFocus : undefined} className="admin-row-link"
            href={keyRequestsHref({ project_id: item.project_id, workspace_id: workspace }, item.id)}>{item.name}</a>
            <span className="admin-subline"><code>{item.project_id}</code> / {item.workspace_ids.join('、')}</span>
          </th>
          <td><RequestStatus status={item.status} />
            {item.status === 'pending' || item.status === 'approved' ? <span className="admin-subline"><DateTime value={item.request_expires_at} utc /></span> : null}
          </td>
        </tr>)}</tbody>
      </DataTable> : !resource.error && resource.data ? <EmptyState title={status ? '沒有符合狀態的申請單' : '尚無正式環境 Key 申請'} heading="h3"
        action={status ? <Button onClick={() => setStatus('')}>清除篩選</Button> : undefined} /> : null}
    </Panel>
  </div>;
}

function KeyRequestDetails({ item: initial, client, session, reload, back }: {
  item: KeyRequest; client: AdminClient; session: AdminSession; reload: () => void; back: string;
}) {
  const [updated, setUpdated] = useState<KeyRequest>();
  const item = updated ?? initial;
  const [decision, setDecision] = useState<'approve' | 'reject'>();
  const [issued, setIssued] = useState<Awaited<ReturnType<typeof claimKeyRequest>>>();
  const { busy, error, run } = useAdminAction();
  const heading = useRef<HTMLHeadingElement>(null);
  const approveButton = useRef<HTMLButtonElement>(null);
  const rejectButton = useRef<HTMLButtonElement>(null);
  const focusReturn = useRef(false);
  const focusDecision = useRef<'approve' | 'reject'>(null);
  const mine = item.requested_by === session.actor?.id;
  const allows = (action: 'key.issue' | 'key.approve') => item.workspace_ids.every(workspace =>
    canActOnKeyRequest(session, action, { project_id: item.project_id, workspace_id: workspace }));
  const canDecide = item.status === 'pending' && !mine && allows('key.approve');
  const canClaim = item.status === 'approved' && mine && allows('key.issue');

  useEffect(() => { heading.current?.focus(); }, []);
  useEffect(() => {
    if (issued || decision) return;
    if (focusDecision.current) {
      const trigger = focusDecision.current === 'approve' ? approveButton : rejectButton;
      focusDecision.current = null;
      trigger.current?.focus();
    }
    if (focusReturn.current) {
      focusReturn.current = false;
      heading.current?.focus();
    }
  }, [issued, decision]);
  useEffect(() => {
    function clear() { setIssued(undefined); }
    window.addEventListener('pagehide', clear);
    return () => window.removeEventListener('pagehide', clear);
  }, []);

  return <div className="ag-stack admin-key-requests">
    <PageHeader title={item.name} description="正式環境 Key 申請單" />
    <Panel title="申請內容" headingRef={heading}>
      <div className="ag-stack">
        <RequestStatus status={item.status} />
        <dl className="admin-key-request-details">
          <div><dt>Project</dt><dd><code>{item.project_id}</code></dd></div>
          <div><dt>Workspace</dt><dd><IdentifierList values={item.workspace_ids} /></dd></div>
          <div><dt>申請人</dt><dd><code>{item.requested_by}</code></dd></div>
          <div><dt>負責人</dt><dd><code>{item.owner_actor_id}</code></dd></div>
          <div><dt>所屬團隊</dt><dd>{item.owning_team}</dd></div>
          <div><dt>用途說明</dt><dd>{item.description}</dd></div>
          <div><dt>Key 到期時間</dt><dd>{item.expires_at ? <DateTime value={item.expires_at} utc /> : '領取後套用預設期限'}</dd></div>
          <div><dt>{item.status === 'approved' || item.status === 'issued' ? '領取期限' : '申請單期限'}</dt>
            <dd><DateTime value={item.request_expires_at} utc /></dd></div>
          {item.replaces_lineage_id ? <div><dt>原譜系</dt><dd><code>{item.replaces_lineage_id}</code></dd></div> : null}
          {item.decided_by ? <div><dt>審核人</dt><dd><code>{item.decided_by}</code> <DateTime value={item.decided_at} utc /></dd></div> : null}
          {item.reason ? <div><dt>{item.status === 'rejected' ? '駁回理由' : '審核備註'}</dt><dd>{item.reason}</dd></div> : null}
          {item.key_id ? <div><dt>Key ID</dt><dd><code>{item.key_id}</code></dd></div> : null}
        </dl>
        {mine && item.status === 'pending' ? <p className="ag-hint">等待另一位管理者審核。</p> : null}
        {canDecide && !decision ? <div className="ag-actions">
          <button ref={approveButton} type="button" className="button primary" onClick={() => setDecision('approve')}>核准申請</button>
          <button ref={rejectButton} type="button" className="button danger-outline" onClick={() => setDecision('reject')}>駁回申請</button>
        </div> : null}
        {canDecide && decision ? <AdminForm key={decision} title={decision === 'approve' ? '核准申請' : '駁回申請'} focusOnMount
          submit={decision === 'approve' ? '確認核准' : '確認駁回'} danger={decision === 'reject'}
          onCancel={() => { focusDecision.current = decision; setDecision(undefined); }}
          onSave={async data => {
            setUpdated(await decideKeyRequest(client.request, item, decision, field(data, 'reason').trim()));
            focusReturn.current = true;
            setDecision(undefined);
          }}>
          <TextAreaField name="reason" label={decision === 'approve' ? '審核備註' : '駁回理由'} required={decision === 'reject'} rows={3} />
        </AdminForm> : null}
        {canClaim ? <div className="ag-stack">
          <p className="ag-hint">領取後，憑證只會顯示一次。</p>
          <div><Button variant="primary" disabled={busy} onClick={() => { void run(async () => {
            const result = await claimKeyRequest(client.request, item);
            setIssued(result);
            setUpdated({ ...item, status: 'issued', key_id: result.key.id });
          }); }}>{busy ? '領取中…' : '領取正式環境 Key'}</Button></div>
        </div> : null}
        {error ? <Notice message={error} retry={reload} retryLabel="重新載入申請單" /> : null}
        {issued ? <OneTimeToken title="已領取正式環境 Key" token={issued.token} onDismiss={() => {
          focusReturn.current = true;
          setIssued(undefined);
        }} /> : null}
      </div>
    </Panel>
    <div className="ag-actions">
      <a className="admin-key-request-link" href={back}>返回審核佇列</a>
      {item.key_id ? <a className="admin-key-request-link" href={projectHref(item.project_id, 'keys', item.workspace_ids.length === 1 ? item.workspace_ids[0] : undefined)}>開啟 Project Keys</a> : null}
    </div>
  </div>;
}
