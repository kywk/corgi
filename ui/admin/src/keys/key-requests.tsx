import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError, type AdminClient, type AdminScope, type AdminSession } from '../api';
import { AdminForm, DateTime, field, OneTimeToken, Panel, ReadFeedback,
  TextAreaField, useAdminAction, useAdminRead } from '../components';
import { canActOnKeyRequest, claimKeyRequest, decideKeyRequest, keyRequestsHref, keyRequestStatuses,
  readKeyRequests, submitKeyRequest } from './key-requests-api';
import type { KeyRequest, KeyRequestStatus } from './key-requests-api';
import { KeyForm } from './grants';
import { scopedHref } from '../routes';
import type { AdminRoute } from '../routes';
import './key-requests.css';

const statusTones = {
  pending: 'active', approved: 'success', rejected: 'danger', expired: 'neutral', issued: 'success',
} as const;
const requestFilters = [['', '全部'], ...Object.entries(keyRequestStatuses)];

function RequestStatus({ status }: { status: KeyRequestStatus }) {
  return <StatusBadge tone={statusTones[status]}>{keyRequestStatuses[status]}</StatusBadge>;
}

export function KeyRequestsPage({ client, route, session }: { client: AdminClient; route: AdminRoute; session: AdminSession }) {
  const scope = { workspace_id: route.scope.workspace_id };
  const pageKey = JSON.stringify([session.actor.id, session.actor.kind, scope.workspace_id, route.id]);
  if (route.id === 'new') return <KeyRequestFormPage key={pageKey} client={client} scope={scope} session={session}
    lineage={route.query.get('replacesLineageId') ?? undefined} />;
  return <KeyRequestReadPage key={pageKey} client={client} scope={scope} session={session} id={route.id}
    focus={route.query.get('focus') ?? undefined} />;
}

function KeyRequestFormPage({ client, scope, session, lineage }: {
  client: AdminClient; scope: AdminScope; session: AdminSession; lineage?: string;
}) {
  const workspace = scope.workspace_id!;
  const allowed = canActOnKeyRequest(session, 'key.issue', scope);
  const source = useAdminRead(useCallback(async signal => {
    const [projects, list] = await Promise.all([client.projects(workspace, signal), client.keys(workspace, signal)]);
    return { projects: projects.filter(p => p.workspace_id === workspace), revision: list.revision };
  }, [client, workspace]), undefined, allowed);
  const [blocked, setBlocked] = useState(false);
  if (!allowed) return <Notice message="需要工作區核發權限。" />;
  return <div className="ag-stack admin-key-requests">
    <PageHeader title="申請正式環境 Key" description={workspace} />
    <ReadFeedback resource={source} label="專案授權" />
    {blocked && <Notice message="請先查核申請佇列與最新版本，再重新建立申請。" />}
    {source.data && <Panel title="申請內容"><KeyForm production lineage={lineage} {...source.data} conflict={blocked}
      onCancel={() => { window.location.hash = keyRequestsHref(scope); }}
      onSave={async values => {
        try {
          const item = await submitKeyRequest(client.request, { workspace_id: workspace }, { ...values, replacesLineageId: lineage });
          return keyRequestsHref(scope, item.id);
        } catch (error) {
          if (!(error instanceof AdminError) || error.status === 409 || error.status >= 500) {
            setBlocked(true);
            source.reload();
          }
          throw error;
        }
      }} /></Panel>}
  </div>;
}

function KeyRequestReadPage({ client, scope, session, id, focus }: {
  client: AdminClient; scope: AdminScope; session: AdminSession; id: string; focus?: string;
}) {
  const [status, setStatus] = useState('');
  const { workspace_id: workspace } = scope;
  const resource = useAdminRead(useCallback(signal => readKeyRequests(client.request, {
    workspace_id: workspace,
  }, status, signal), [client, workspace, status]));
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
    if (item && !resource.error) return <KeyRequestDetails key={resource.updatedAt} item={item} client={client} session={session} reload={resource.reload}
      back={keyRequestsHref(scope, undefined, undefined, id)} />;
    return <div className="ag-stack admin-key-requests">
      <PageHeader title="Key 申請單" />
      <ReadFeedback resource={resource} label="申請單" />
      {resource.data && !resource.error ? <EmptyState title="查無這筆申請單" /> : null}
      <a className="admin-key-request-link" href={keyRequestsHref(scope)}>返回審核佇列</a>
    </div>;
  }

  const canSubmit = Boolean(workspace && canActOnKeyRequest(session, 'key.issue', { workspace_id: workspace }));
  return <div className="ag-stack admin-key-requests">
    <PageHeader title="Key 申請單" description={workspace}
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
            href={keyRequestsHref({ workspace_id: item.workspaceId }, item.id)}>{item.name}</a>
            <span className="admin-subline"><code>{item.workspaceId}</code> / <code>{item.grants.map(g => g.projectId).join('、')}</code></span>
          </th>
          <td><RequestStatus status={item.status} />
            {item.status === 'pending' || item.status === 'approved' ? <span className="admin-subline"><DateTime value={item.requestExpiresAt} utc /></span> : null}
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
  const mine = item.requestedBy === session.actor.id;
  const target = { workspace_id: item.workspaceId };
  const allows = (action: 'key.issue' | 'key.approve') => canActOnKeyRequest(session, action, target);
  const canDecide = item.status === 'pending' && !mine && allows('key.approve');
  const canClaim = !!item.lineageId && !error && item.status === 'approved' && mine && allows('key.issue');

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
          <div><dt>Workspace</dt><dd><code>{item.workspaceId}</code></dd></div>
          <div><dt>Project</dt><dd><code>{item.grants.map(g => g.projectId).join('、')}</code></dd></div>
          {item.grants.map(g => <div key={g.projectId}><dt>{g.projectId}</dt>
            <dd>{g.enabled ? '允許' : '停用'} · {g.actions.join('、')} · {g.targets.join('、')}</dd></div>)}
          <div><dt>申請人</dt><dd><code>{item.requestedBy}</code></dd></div>
          <div><dt>負責人</dt><dd><code>{item.owner}</code></dd></div>
          <div><dt>所屬團隊</dt><dd>{item.owningTeam}</dd></div>
          <div><dt>用途說明</dt><dd>{item.description}</dd></div>
          <div><dt>Key 到期時間</dt><dd>{item.expiresAt ? <DateTime value={item.expiresAt} utc /> : '領取後套用預設期限'}</dd></div>
          <div><dt>{item.status === 'approved' || item.status === 'issued' ? '領取期限' : '申請單期限'}</dt>
            <dd><DateTime value={item.requestExpiresAt} utc /></dd></div>
          {item.replacesLineageId ? <div><dt>原譜系</dt><dd><code>{item.replacesLineageId}</code></dd></div> : null}
          {item.decidedBy ? <div><dt>審核人</dt><dd><code>{item.decidedBy}</code> <DateTime value={item.decidedAt} utc /></dd></div> : null}
          {item.reason ? <div><dt>{item.status === 'rejected' ? '駁回理由' : '審核備註'}</dt><dd>{item.reason}</dd></div> : null}
          {item.keyId ? <div><dt>Key ID</dt><dd><code>{item.keyId}</code></dd></div> : null}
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
            try {
              setUpdated(await decideKeyRequest(client.request, item, decision, field(data, 'reason').trim()));
            } catch (error) {
              if (error instanceof AdminError && error.status === 409) reload();
              throw error;
            }
            focusReturn.current = true;
            setDecision(undefined);
          }}>
          <TextAreaField name="reason" label={decision === 'approve' ? '審核備註' : '駁回理由'} required={decision === 'reject'} rows={3} />
        </AdminForm> : null}
        {mine && item.status === 'approved' && !item.lineageId &&
          <Notice message="申請已核准，但回應缺少領取所需的譜系 ID。請重新載入或聯絡管理者。" retry={reload} />}
        {canClaim ? <div className="ag-stack">
          <p className="ag-hint">領取後，憑證只會顯示一次。</p>
          <div><Button variant="primary" disabled={busy} onClick={() => { void run(async () => {
            const result = await claimKeyRequest(client.request, item);
            setIssued(result);
            setUpdated({ ...item, status: 'issued', keyId: result.key.id });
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
      {item.keyId ? <a className="admin-key-request-link" href={scopedHref('api-keys', target)}>開啟 Workspace API Key</a> : null}
    </div>
  </div>;
}
