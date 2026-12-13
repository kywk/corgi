import { useId, useRef } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import { DateTime, useAdminAction } from '../components';
import type { SandboxRun, SandboxTestSite, SandboxTicket } from './rudy-sandbox-api';

const ticketStatuses: Record<SandboxTicket['status'], string> = {
  not_sent: '尚未送出', sending: '建單中', pending_confirmation: '結果待確認', created: '測試站已建單', rejected: '測試站拒絕建單',
};

export const ticketCleanup: Record<SandboxTicket['cleanup_status'], string> = {
  not_applicable: '無外部測試資料', pending: '待清理', retained: '保留，需由測試站管理者清理', cleaning: '清理中',
  unconfirmed: '清理待確認', failed: '清理失敗', deleted: '已清理',
};

const actionErrors: Record<string, string> = {
  sandbox_test_site_changed: '測試站授權、目的地或憑證已變更。請由部署管理者核對原站點。',
  sandbox_ticket_busy: '原工單操作仍在執行，請等候狀態更新。',
  sandbox_ticket_invalid_state: '請等候試跑結束並核對工單狀態。',
};

export function SandboxTestSiteField({ sites, value, onChange }: {
  sites: SandboxTestSite[]; value: string; onChange: (value: string) => void;
}) {
  return <Field label="工具環境" hint="測試站由部署管理者核准。每個案例可各自允許建單。">{control =>
    <select {...control} name="test-site" value={value} onChange={event => onChange(event.currentTarget.value)}>
      <option value="">工具替身</option>
      {value && !sites.some(site => site.id === value) ? <option value={value} disabled>{value} · 目前不可用</option> : null}
      {sites.map(site => <option key={site.id} value={site.id}>{site.name} · {site.id}</option>)}
    </select>
  }</Field>;
}

export function SandboxExternalWriteConfirmation() {
  const hint = useId();
  return <div>
    <label className="admin-check"><input type="checkbox" name="external-write" required aria-describedby={hint} />
      我確認在上列測試站建立測試工單</label>
    <p id={hint} className="ag-hint">結果待確認時請先查詢原工單。另開試跑可能產生額外費用或重複工單。</p>
  </div>;
}

type TicketAction = (operation: 'reconcile' | 'cleanup', caseId: string) => Promise<void>;

export function SandboxExternalTickets({ run, operate }: { run: SandboxRun; operate?: TicketAction }) {
  const site = run.test_site;
  if (!site || !run.external_tickets?.length) return null;
  const prepared = run.status === 'prepared';
  const available = ['completed', 'expired', 'not_verified'].includes(run.status);
  return <>
    <h4>{prepared ? '外部寫入預覽' : '外部工單'}</h4>
    <dl className="resource-facts">
      <div><dt>指定測試站</dt><dd>{site.name} · {site.id}</dd></div>
      <div><dt>外部寫入目的地</dt><dd><code>{site.destination}</code></dd></div>
    </dl>
    {prepared ? <p className="ag-hint">下列案例各最多建立一張測試工單。回應不明時，Gateway 會查詢原工作。</p> : null}
    <ul className="rudy-sandbox-results">
      {run.external_tickets.map(ticket => <li key={ticket.case_id}>
        <h5>[Sandbox] {run.cases.find(test => test.case_id === ticket.case_id)?.title ?? ticket.case_id}</h5>
        {prepared ? null : <SandboxTicketResult ticket={ticket} operate={available ? operate : undefined} />}
      </li>)}
    </ul>
  </>;
}

function SandboxTicketResult({ ticket, operate }: { ticket: SandboxTicket; operate?: TicketAction }) {
  const action = useAdminAction();
  const status = useRef<HTMLParagraphElement>(null);
  const canClean = ticket.status === 'created' && ['pending', 'failed', 'unconfirmed', 'cleaning'].includes(ticket.cleanup_status);
  const error = action.failure instanceof AdminError && action.failure.code ? actionErrors[action.failure.code] ?? action.error : action.error;
  const send = (operation: 'reconcile' | 'cleanup') => action.run(async () => {
    await operate?.(operation, ticket.case_id);
    status.current?.focus();
  });
  return <>
    <p ref={status} role="status" tabIndex={-1}>
      <StatusBadge tone={ticket.status === 'created' ? 'success' : ticket.status === 'rejected' ? 'danger' : 'neutral'}>
        {ticketStatuses[ticket.status]}
      </StatusBadge>{' · '}{ticketCleanup[ticket.cleanup_status]}
    </p>
    <dl className="resource-facts">
      {ticket.ticket_id ? <div><dt>測試站工單編號</dt><dd><code>{ticket.ticket_id}</code></dd></div> : null}
      {ticket.reconciled_at ? <div><dt>最近對帳</dt><dd><DateTime value={ticket.reconciled_at} /></dd></div> : null}
      <div className="resource-digest"><dt>對帳工作識別</dt><dd><code>{ticket.work_id}</code></dd></div>
    </dl>
    {ticket.status === 'pending_confirmation' ? <p className="ag-hint">可用這筆工作識別查詢原工單。另開試跑可能重複建單或計費。</p> : null}
    {operate && ticket.status === 'pending_confirmation' ? <div className="ag-actions">
      <Button disabled={action.busy || ticket.in_progress} onClick={() => void send('reconcile')}>查詢原工單</Button>
    </div> : null}
    {operate && canClean ? <form className="ag-actions" onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      if (!new FormData(form).has('cleanup-confirmation')) return;
      void send('cleanup').then(() => form.reset());
    }}>
      <label className="admin-check"><input type="checkbox" name="cleanup-confirmation" required disabled={action.busy || ticket.in_progress} />
        確認清理工單 {ticket.ticket_id}</label>
      <Button type="submit" disabled={action.busy || ticket.in_progress}>清理測試工單</Button>
    </form> : null}
    {error ? <Notice message={error} /> : null}
  </>;
}
