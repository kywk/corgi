import { useCallback, useEffect, useRef } from 'react';
import { Button, DataTable, EmptyState, PageHeader } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminScope } from '../api';
import { DateTime, Panel, ReadFeedback, useAdminRead } from '../components';
import { adminHref, scopeQuery } from '../routes';
import type { AdminRoute } from '../routes';
import type { ReleaseInboxRead } from './model';
import { releaseHref } from './releases';
import { useAccessRecovery } from './scoped-client';
import './release-inbox.css';

const interval = 15000;
const countFormat = new Intl.NumberFormat('zh-TW');

function inboxHref(scope: AdminScope, cursor?: string, focus?: string) {
  return adminHref('release-inbox', { query: { ...scopeQuery(scope), cursor, focus } });
}

function inboxUnavailable(failure: unknown, project?: string) {
  return failure instanceof AdminError &&
    (failure.status === 501 || failure.status === 404 && (!project || !failure.code));
}

export function ReleaseInboxSummary({ read, onAccessLost }: { read: ReleaseInboxRead; onAccessLost: () => void }) {
  const load = useCallback((signal: AbortSignal) => read({ view: 'counts' }, signal), [read]);
  const result = useAdminRead(load, interval);
  const unavailable = inboxUnavailable(result.failure);
  const denied = useAccessRecovery(unavailable ? undefined : result.failure, onAccessLost);
  if (denied) return null;
  if (unavailable) return <p className="ag-hint">目前 Gateway 尚未提供分配與待審統計。</p>;
  const data = result.data;
  return <div className="release-inbox-summary">
    <ReadFeedback resource={result} label="公司分配與待審統計" />
    {data ? <dl className="project-summary" aria-label="公司分配與待審統計">
      <div><dt>公司分配數</dt><dd>{countFormat.format(data.assignment_count)}</dd></div>
      <div><dt><a href={inboxHref({})}>待審總數</a></dt><dd>{countFormat.format(data.pending_review_count)}</dd></div>
      {result.error ? <div><dt>最後更新</dt><dd><DateTime value={data.observed_at} /></dd></div> : null}
    </dl> : null}
  </div>;
}

export function ReleaseInboxPage({ read, route, scope, onAccessLost }: {
  read?: ReleaseInboxRead; route: AdminRoute; scope: AdminScope; onAccessLost: () => void;
}) {
  const { project_id, workspace_id } = scope;
  const cursor = route.query.get('cursor') || undefined;
  const focusedDraft = route.query.get('focus');
  const load = useCallback((signal: AbortSignal) => read!({ project_id, workspace_id, cursor }, signal),
    [read, project_id, workspace_id, cursor]);
  const result = useAdminRead(load, interval, Boolean(read));
  const unavailable = !read || inboxUnavailable(result.failure, project_id);
  const denied = useAccessRecovery(unavailable ? undefined : result.failure, onAccessLost);
  const table = useRef<HTMLDivElement>(null);
  const announcement = useRef<HTMLParagraphElement>(null);
  const data = result.data;
  const hasPage = Boolean(data);
  useEffect(() => {
    if (!hasPage || !cursor && !focusedDraft) return;
    const row = [...(table.current?.querySelectorAll<HTMLAnchorElement>('[data-inbox-draft]') ?? [])]
      .find(link => link.dataset.inboxDraft === focusedDraft);
    (row ?? announcement.current)?.focus();
  }, [hasPage, cursor, focusedDraft]);

  if (denied) return null;
  return <>
    <PageHeader title="待審收件匣" description="查看授權範圍內待核准的草稿，進入審閱後確認發布內容。" />
    {unavailable ? <EmptyState title="目前 Gateway 尚未提供待審收件匣"
      text="可從公司 Agent 或 Workspace 分配開啟發布審閱。" /> :
      <Panel title="待核准草稿" flush actions={<Button compact onClick={result.reload}>重新整理</Button>}>
        <div className="ag-panel-body">
          <ReadFeedback resource={result} label="待審草稿" />
          <p ref={announcement} tabIndex={-1} role="status">{data
            ? `待審共 ${countFormat.format(data.pending_review_count)} 筆，當頁 ${countFormat.format(data.drafts.length)} 筆`
            : ''}</p>
          {data && result.error ? <p className="ag-hint">最後更新 <DateTime value={data.observed_at} /></p> : null}
          {!data && cursor && result.error ? <a href={inboxHref(scope)}>回到第一頁</a> : null}
        </div>
        {data?.drafts.length ? <div ref={table}>
          <DataTable caption="待核准草稿" className="release-inbox-table">
            <thead><tr><th scope="col">Agent</th><th scope="col">範圍</th>
              <th scope="col" aria-sort="descending">更新時間 <span aria-hidden="true">↓</span></th></tr></thead>
            <tbody>{data.drafts.map(({ target, agent_name, draft_id, draft_version, change_reason_code, updated_at }) =>
              <tr key={draft_id}>
                <th scope="row">
                  <a data-inbox-draft={draft_id} href={releaseHref(target, draft_id, undefined, inboxHref(scope, cursor, draft_id))}>
                    {agent_name || target.agent_id}<span className="ag-sr-only">，草稿 {draft_id}</span>
                  </a>
                  {agent_name && agent_name !== target.agent_id ? <code className="admin-subline">{target.agent_id}</code> : null}
                  <span className="admin-subline">草稿第 {draft_version} 版 · <code>{change_reason_code}</code></span>
                </th>
                <td>{target.project_id ? <>
                  <code>{target.project_id}</code><code className="admin-subline">{target.workspace_id}</code>
                </> : '公司目錄'}</td>
                <td><DateTime value={updated_at} /></td>
              </tr>)}</tbody>
          </DataTable>
        </div> : data ? <EmptyState heading="h3" title={data.pending_review_count ? '此頁目前沒有待審草稿' : '目前沒有待審草稿'} /> : null}
        {data && (cursor || data.next_cursor) ? <nav className="ag-panel-body ag-actions" aria-label="待審收件匣分頁">
          {cursor ? <a className="button" href={inboxHref(scope)}>回到第一頁</a> : null}
          {data.next_cursor ? <a className="button" href={inboxHref(scope, data.next_cursor)}>下一頁</a> : null}
        </nav> : null}
      </Panel>}
  </>;
}
