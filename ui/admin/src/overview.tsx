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
import { scope } from './i18n';

const t = scope('shell');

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
      {items.length > shownItems && <a href={formatRoute({ page, ...scope, filter })}>{t('viewAll', { count: items.length })}</a>}
    </section>
  );
}

function ReviewTask({ scope, actor }: { scope: Scope; actor: string }) {
  const { data, loading, error } = useResource<{ items: Fields[] }>('listReleaseReviews', { ...scope });
  const items = data?.items.filter((item) => item.status === 'pending' && item.requestedBy !== actor) ?? [];
  return (
    <Task title={t('toReview')} page="reviews" filter="decision=mine" {...{ scope, items, loading, error }} clear={t('toReview.empty')}>
      {(item) => {
        const request = item.request as Fields;
        return {
          id: String(item.reviewId),
          body: (
            <>
              <strong>
                {t.rich('reviewTarget', { action: term(request.action), target: term(request.targetType), name: <Named id={request.targetId} /> })}
              </strong>
              <small>
                {t.rich('byWhen', { who: String(item.requestedBy), time: <Time value={item.requestedAt} ago /> })}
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
    <Task title={t('expiring')} page="keys" filter="lifecycle=expiring" {...{ scope, items, loading, error }} clear={t('expiring.empty')}>
      {(item) => ({
        id: String(item.lineageId),
        body: (
          <>
            <strong>{String(item.name)}</strong>
            <small>
              {t.rich('expiresOwner', { time: <Time value={item.expiresAt} ago />, owner: String(item.owner) })}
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
    <Task title={t('offlineAgents')} page="agents" filter={offlineFilter} {...{ scope, items, loading, error }} clear={t('offlineAgents.empty')}>
      {(item) => ({
        id: String(item.id),
        body: (
          <>
            <strong>{String(item.name)}</strong>
            <small>
              {t.rich('lastConnected', { time: <Time value={item.lastSeenAt} ago /> })}
            </small>
          </>
        ),
      })}
    </Task>
  );
}

function CallEndpoints({ scope }: { scope: Scope }) {
  if (!scope.projectId) return <p>{t('mcpUrl.choose')}</p>;
  return (
    <>
      <p>
        {t.rich('mcpUrl.help', { link: <a href={formatRoute({ page: 'agents', ...scope })}>{t('offlineLink')}</a> })}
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
        <h1 className="ds-title">{t('overview')}</h1>
      </div>
      <Monitoring key={JSON.stringify(scope)} scope={scope} />
      <section className="ds-panel">
        <div className="ds-panel-head">
          <h2>{t('toDo')}</h2>
        </div>
        {scope.workspaceId ? (
          <div className="tasks">
            {inProject && <ReviewTask scope={scope} actor={actor} />}
            <ExpiringTask scope={scope} />
            {inProject && <OfflineTask scope={scope} />}
          </div>
        ) : (
          <Empty title={t('chooseWorkspace')}>{t('chooseWorkspace.help')}</Empty>
        )}
      </section>
      <section className="ds-panel">
        <div className="ds-panel-head">
          <h2>{t('clientUrls')}</h2>
        </div>
        <CallEndpoints scope={scope} />
      </section>
    </NamesContext>
  );
}
