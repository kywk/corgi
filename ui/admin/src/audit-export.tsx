import { useCallback, useMemo, useState } from 'react';
import { Button, DataTable, EmptyState, Notice } from '@agent-gateway/ui';
import type { AdminRequest } from './api';
import { DateTime, Panel, ReadFeedback, useAdminAction, useAdminRead } from './components';
import { adminHref } from './routes';
import { auditExportAPI } from './workbench-api';
import type { AuditExportFilters } from './workbench-api';
import type { WorkbenchScope } from './workbench-auth';
import { DetailHeader } from './workbench-shell';

export function AuditExportStart({ request, scope, canonical, filters, keyword }: {
  request: AdminRequest; scope: WorkbenchScope; canonical: boolean; filters: AuditExportFilters; keyword?: string;
}) {
  const api = useMemo(() => auditExportAPI(request), [request]);
  const { run, busy, error } = useAdminAction();
  return <Panel title="稽核匯出">
    {error ? <Notice message={error} /> : null}
    {keyword ? <p>請先清除關鍵字，再以目前的欄位與期間條件建立匯出。</p>
      : <div className="ag-actions"><Button disabled={busy} onClick={() => {
        void run(async () => {
          const back = window.location.hash;
          const checkpoint = await api.create(scope, filters, canonical);
          window.location.hash = adminHref('audit', { id: checkpoint.checkpoint_id, detail: 'export', query: { return_to: back } });
        });
      }}>{busy ? '建立中…' : '建立目前條件的匯出'}</Button></div>}
  </Panel>;
}

export function AuditExportPage({ request, id, back }: { request: AdminRequest; id: string; back?: string }) {
  const api = useMemo(() => auditExportAPI(request), [request]);
  const read = useAdminRead(useCallback(signal => api.read(id, signal), [api, id]));
  const [downloaded, setDownloaded] = useState<string>();
  const [status, setStatus] = useState('');
  const action = useAdminAction();
  const page = read.data;
  const delivery = page?.delivery_cursor;
  const backlink = back === '#audit' || back?.startsWith('#audit?') ? back : '#audit';
  return <>
    <DetailHeader title="稽核匯出" id={id} idLabel="Checkpoint ID" backHref={backlink} backLabel="返回稽核紀錄" focusHeading />
    <Panel title="匯出批次" flush>
      <ReadFeedback resource={read} label="稽核匯出" />
      {action.error ? <Notice message={action.error} /> : null}
      {status ? <p className="admin-success ag-panel-body" role="status">{status}</p> : null}
      {page && !read.error ? <>
        <div className="ag-panel-body ag-actions">
          <Button onClick={read.reload} disabled={read.loading || action.busy}>重新取得目前批次</Button>
          {delivery && page.events.length ? <>
            <Button variant="primary" disabled={read.loading || action.busy} onClick={() => {
              const blob = new Blob([JSON.stringify(page.events, null, 2)], { type: 'application/json' });
              const url = URL.createObjectURL(blob);
              const link = document.createElement('a');
              link.href = url;
              link.download = `${id}-${delivery}.json`;
              link.click();
              window.setTimeout(() => URL.revokeObjectURL(url), 1000);
              setDownloaded(delivery);
            }}>下載本批 JSON</Button>
            <Button disabled={read.loading || action.busy || downloaded !== delivery} onClick={() => {
              void action.run(async () => {
                await api.acknowledge(id, delivery);
                setDownloaded(undefined);
                setStatus('已確認這批稽核紀錄。');
                read.reload();
              });
            }}>確認已收取</Button>
          </> : null}
        </div>
        {page.events.length ? <DataTable caption="本批稽核事件">
          <thead><tr><th scope="col">事件</th><th scope="col">時間</th><th scope="col">結果</th></tr></thead>
          <tbody>{page.events.map(event => <tr key={event.event_id}>
            <th scope="row">{event.action}<code className="admin-subline">{event.event_id}</code></th>
            <td><DateTime value={event.at} /></td><td>{event.outcome}</td>
          </tr>)}</tbody>
        </DataTable> : <EmptyState heading="h3" title="目前沒有待收取的稽核事件" />}
      </> : null}
    </Panel>
  </>;
}
