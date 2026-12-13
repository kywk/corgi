import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent, MouseEvent } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, EventDelivery } from './api';
import { DateTime, OneTimeToken, Panel, ReadFeedback, useAdminAction, useAdminRead } from './components';
import { adminHref } from './routes';
import { DetailHeader } from './workbench/workbench-shell';
import './event-subscriptions.css';

const eventTypes = [
  'budget.warning', 'budget.exhausted', 'key.cost_warning', 'key.expiring', 'key.idle', 'key.suspended',
  'key.resumed', 'key.revoked', 'key.rotation_completed', 'key.leaked', 'key.pending_approval',
  'key.request_decided', 'key.handover_pending', 'review.due', 'review.overdue', 'project.status_changed',
];
const identifierPattern = '[A-Za-z0-9][A-Za-z0-9._:\\-]{0,127}';
const validIdentifier = new RegExp(`^${identifierPattern}$`);

export function EventSubscriptionsPage({ client, initialID }: { client: AdminClient; initialID: string }) {
  const [id, setID] = useState(initialID);
  const [signingKey, setSigningKey] = useState('');
  const [savedScope, setSavedScope] = useState<string>();
  const [project, setProject] = useState('');
  const idField = useRef<HTMLInputElement>(null);
  const deliveriesLink = useRef<HTMLAnchorElement>(null);
  const revealOrigin = useRef<HTMLButtonElement | null>(null);
  const { busy, error, reset, run } = useAdminAction();
  const validID = validIdentifier.test(id);

  useEffect(() => {
    if (initialID) deliveriesLink.current?.focus();
  }, [initialID]);

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    const { submitter } = event.nativeEvent as SubmitEvent;
    revealOrigin.current = submitter instanceof HTMLButtonElement ? submitter : null;
    setSigningKey('');
    setSavedScope(undefined);
    void run(async () => {
      const result = await client.saveEventSubscription(id, {
        url: String(values.get('url') ?? '').trim(),
        workspace_id: String(values.get('workspace_id') ?? '').trim() || null,
        project_id: project || null,
        event_types: values.getAll('event_types').map(String),
        enabled: values.get('enabled') === 'on',
      });
      setSigningKey(result.secret ?? '');
      setSavedScope([result.workspace_id, result.project_id].filter(Boolean).join('／') || '全平台');
    });
  }

  function rotate(event: MouseEvent<HTMLButtonElement>) {
    if (!idField.current?.reportValidity()) return;
    revealOrigin.current = event.currentTarget;
    setSigningKey('');
    setSavedScope(undefined);
    void run(async () => {
      const result = await client.rotateEventSecret(id);
      setSigningKey(result.secret);
    });
  }

  return <div className="event-outlet">
    <PageHeader title="事件訂閱" />
    <Panel title="訂閱設定">
      <form method="post" className="ag-stack" onSubmit={save}>
        <fieldset className="ag-stack event-outlet-fields" disabled={busy}>
          <Field label="訂閱 ID" hint="輸入新 ID 建立訂閱，或填入既有 ID 更新整份設定。" required>
            {control => <input {...control} ref={idField} name="id" value={id} pattern={identifierPattern}
              onChange={event => { setID(event.currentTarget.value); setSavedScope(undefined); setSigningKey(''); reset(); }}
              autoCapitalize="none" autoComplete="off" spellCheck={false} />}
          </Field>
          <div className="ag-actions event-outlet-actions">
            {validID ? <a className="button secondary" ref={deliveriesLink}
              href={adminHref('event-subscriptions', { id, detail: 'deliveries' })}>查看投遞紀錄</a> : null}
            <Button onClick={rotate}>輪替簽章金鑰</Button>
          </div>
          {error ? <Notice message={error} /> : null}
          {signingKey ? <OneTimeToken title="簽章金鑰" token={signingKey}
            onDismiss={() => { setSigningKey(''); revealOrigin.current?.focus(); }} /> : null}
          <div className="event-outlet-destination">
            <Field label="Webhook URL" hint="請使用接收事件的 HTTPS 網址。" required>
              {control => <input {...control} type="url" name="url" autoCapitalize="none" autoComplete="off" spellCheck={false} />}
            </Field>
            <Field label="Workspace ID" required={Boolean(project)} hint="兩個範圍欄位皆留空時，訂閱涵蓋全平台。">
              {control => <input {...control} name="workspace_id" pattern={identifierPattern} autoCapitalize="none" autoComplete="off" spellCheck={false} />}
            </Field>
            <Field label="Project ID" hint="只填 Workspace ID 時，訂閱涵蓋該 Workspace 及其所有 Project。">
              {control => <input {...control} name="project_id" pattern={identifierPattern} value={project}
                onChange={event => setProject(event.currentTarget.value)} autoCapitalize="none" autoComplete="off" spellCheck={false} />}
            </Field>
          </div>
          <fieldset className="event-outlet-types">
            <legend>事件類型</legend>
            <div className="event-outlet-options">{eventTypes.map(type => <label key={type} className="event-outlet-check">
              <input type="checkbox" name="event_types" value={type} /><code>{type}</code>
            </label>)}</div>
          </fieldset>
          <label className="event-outlet-check"><input type="checkbox" name="enabled" defaultChecked />啟用訂閱</label>
          <div className="ag-actions event-outlet-actions">
            <Button variant="primary" type="submit">{busy ? '處理中…' : '儲存訂閱'}</Button>
          </div>
        </fieldset>
        {savedScope ? <p className="admin-success" role="status">已儲存訂閱（{savedScope}）。</p> : null}
      </form>
    </Panel>
  </div>;
}

const deliveryStatus = {
  pending: { label: '待投遞', tone: 'active' },
  delivered: { label: '已送達', tone: 'success' },
  dead: { label: '已停止重試', tone: 'danger' },
} as const;

export function EventDeliveriesPage({ client, id }: { client: AdminClient; id: string }) {
  const read = useCallback((signal: AbortSignal) => client.eventDeliveries(id, signal), [client, id]);
  const deliveries = useAdminRead(read, 5000);
  const { error, busy, run } = useAdminAction();
  const [announced, setAnnounced] = useState('');

  function redeliver(delivery: EventDelivery) {
    setAnnounced('');
    void run(async () => {
      const rescheduled = await client.redeliverEvent(delivery.id);
      deliveries.replace(deliveries.data?.map(row => row.id === rescheduled.id ? rescheduled : row) ?? [rescheduled]);
      deliveries.reload();
      setAnnounced('已排入重送。');
    });
  }

  return <div className="event-outlet">
    <DetailHeader title="投遞紀錄" id={id} idLabel="訂閱 ID" focusHeading
      backHref={adminHref('event-subscriptions', { id })} backLabel="返回訂閱設定" />
    <Panel title="事件投遞" flush actions={<Button onClick={deliveries.reload}>重新整理</Button>}>
      <ReadFeedback resource={deliveries} label="投遞紀錄" />
      {error ? <Notice message={error} /> : null}
      {announced ? <p className="admin-success event-outlet-status" role="status">{announced}</p> : null}
      {deliveries.data?.length ? <DataTable caption="事件投遞紀錄" className="event-outlet-deliveries">
        <thead><tr><th scope="col">事件 ID</th><th scope="col">狀態</th><th scope="col">嘗試次數</th>
          <th scope="col">上次 HTTP 狀態</th><th scope="col">下次投遞</th><th scope="col">操作</th></tr></thead>
        <tbody>{deliveries.data.map(delivery => {
          const status = deliveryStatus[delivery.status];
          return <tr key={delivery.id}>
            <th scope="row" id={delivery.id}><code>{delivery.event_id}</code></th>
            <td><span className="event-outlet-cell-label" aria-hidden="true">狀態</span>
              <StatusBadge tone={status.tone}>{status.label}</StatusBadge>
            </td>
            <td><span className="event-outlet-cell-label" aria-hidden="true">嘗試次數</span>{delivery.attempts}</td>
            <td><span className="event-outlet-cell-label" aria-hidden="true">上次 HTTP 狀態</span>{delivery.last_status ?? '—'}</td>
            <td><span className="event-outlet-cell-label" aria-hidden="true">下次投遞</span><DateTime value={delivery.next_attempt_at} utc /></td>
            <td><Button aria-describedby={delivery.id} aria-disabled={busy} onClick={() => { if (!busy) redeliver(delivery); }}>重送事件</Button></td>
          </tr>;
        })}</tbody>
      </DataTable> : deliveries.data ? <EmptyState title="目前沒有投遞紀錄" heading="h3" /> : null}
    </Panel>
  </div>;
}
