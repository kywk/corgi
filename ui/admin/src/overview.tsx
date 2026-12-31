import { Monitoring } from './monitoring/Monitoring';
import type { ReactNode } from 'react';
import type { Fields, KeyEntry } from './api';
import { Named, NamesContext, Time } from './cells';
import { Badge, Empty, ErrorNotice, SkeletonRows } from './components/feedback';
import { DataEndpoints } from './endpoints';
import { term } from './format';
import { matchesKeyLifecycle } from './keys/key-lifecycle';
import { useResource } from './resources';
import { formatRoute } from './router';
import { useScopeNames } from './scope-names';

type Scope = { workspaceId: string; projectId: string };
const shownItems = 5;

function Task({
  title,
  page,
  filter,
  scope,
  items,
  loading,
  error,
  clear,
  children,
}: {
  title: string;
  page: string;
  filter: string;
  scope: Scope;
  items: Fields[];
  loading: boolean;
  error: unknown;
  clear: string;
  children: (item: Fields) => { id: string; body: ReactNode };
}) {
  return (
    <section className="task">
      <h3>
        {title}
        {items.length > 0 && <Badge tone="warn">{items.length}</Badge>}
      </h3>
      {error !== undefined && <ErrorNotice error={error} />}
      {loading && <SkeletonRows rows={2} />}
      {!loading && error === undefined && !items.length && <p className="faint">{clear}</p>}
      <ul>
        {items.slice(0, shownItems).map((item) => {
          const { id, body } = children(item);
          return (
            <li key={id}>
              <a href={formatRoute({ page, ...scope, item: id })}>{body}</a>
            </li>
          );
        })}
      </ul>
      {items.length > shownItems && <a href={formatRoute({ page, ...scope, filter })}>查看全部 {items.length} 筆</a>}
    </section>
  );
}

function ReviewTask({ scope, actor }: { scope: Scope; actor: string }) {
  const { data, loading, error } = useResource<{ items: Fields[] }>('listReleaseReviews', { ...scope });
  const items = data?.items.filter((item) => item.status === 'pending' && item.requestedBy !== actor) ?? [];
  return (
    <Task title="待我覆核" page="reviews" filter="decision=mine" {...{ scope, items, loading, error }} clear="沒有等待你決定的申請。">
      {(item) => {
        const request = item.request as Fields;
        return {
          id: String(item.reviewId),
          body: (
            <>
              <strong>
                {term(request.action)}
                {term(request.targetType)} <Named id={request.targetId} />
              </strong>
              <small>
                {String(item.requestedBy)}，<Time value={item.requestedAt} ago />
              </small>
            </>
          ),
        };
      }}
    </Task>
  );
}

function ExpiringTask({ scope }: { scope: Scope }) {
  const { data, loading, error } = useResource<{ items: KeyEntry[] }>('listWorkspaceKeys', { workspaceId: scope.workspaceId });
  const now = Date.now();
  const expiring = data?.items.filter((key) => matchesKeyLifecycle(key, 'expiring', now)) ?? [];
  expiring.sort((a, b) => Date.parse(a.expiresAt ?? '') - Date.parse(b.expiresAt ?? ''));
  const items = expiring as unknown as Fields[];
  return (
    <Task title="30 天內到期的 Key" page="keys" filter="lifecycle=expiring" {...{ scope, items, loading, error }} clear="沒有即將到期的 Key。">
      {(item) => ({
        id: String(item.lineageId),
        body: (
          <>
            <strong>{String(item.name)}</strong>
            <small>
              <Time value={item.expiresAt} ago />到期，{String(item.owner)}
            </small>
          </>
        ),
      })}
    </Task>
  );
}

const offlineFilter = 'status=offline&connectionMode=outbound&published=true';
function OfflineTask({ scope }: { scope: Scope }) {
  const { data, loading, error } = useResource<{ items: Fields[] }>('listUpstreamAgents', { ...scope });
  const items =
    data?.items.filter((item) => item.published && item.connectionMode === 'outbound' && item.status === 'offline') ?? [];
  return (
    <Task title="離線的上游 Agent" page="agents" filter={offlineFilter} {...{ scope, items, loading, error }} clear="已發布的外連 Agent 都在線上。">
      {(item) => ({
        id: String(item.id),
        body: (
          <>
            <strong>{String(item.name)}</strong>
            <small>
              最近連線：<Time value={item.lastSeenAt} ago />
            </small>
          </>
        ),
      })}
    </Task>
  );
}

function CallEndpoints({ scope }: { scope: Scope }) {
  if (!scope.projectId) return <p>選擇專案後會顯示 MCP 網址。</p>;
  return (
    <>
      <p>
        這個專案的 MCP 網址。單一 Agent 的 A2A 網址在<a href={formatRoute({ page: 'agents', ...scope })}>上游 Agent</a>的詳情中。
      </p>
      <DataEndpoints projectId={scope.projectId} />
    </>
  );
}

export function Overview({ scope, actor }: { scope: Scope; actor: string }) {
  const names = useScopeNames(scope, true);
  const inProject = scope.projectId !== '';
  return (
    <NamesContext value={names}>
      <div className="ds-head">
        <h1 className="ds-title">總覽</h1>
      </div>
      <Monitoring key={JSON.stringify(scope)} scope={scope} />
      <section className="ds-panel">
        <div className="ds-panel-head">
          <h2>需要處理</h2>
        </div>
        {scope.workspaceId ? (
          <div className="tasks">
            {inProject && <ReviewTask scope={scope} actor={actor} />}
            <ExpiringTask scope={scope} />
            {inProject && <OfflineTask scope={scope} />}
          </div>
        ) : (
          <Empty title="請先選擇工作區">選擇後會列出待覆核申請、即將到期的 Key 與離線 Agent。</Empty>
        )}
      </section>
      <section className="ds-panel">
        <div className="ds-panel-head">
          <h2>用戶端呼叫網址</h2>
        </div>
        <CallEndpoints scope={scope} />
      </section>
    </NamesContext>
  );
}
