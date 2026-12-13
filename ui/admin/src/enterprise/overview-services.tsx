import { useCallback, useMemo } from 'react';
import { StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { DateTime, ReadFeedback } from '../components';
import { adminHref, scopedHref } from '../routes';
import { rudyChatAPI } from '../rudy/rudy-chat-api';
import type { RudyChatSettings } from '../rudy/rudy-chat-api';
import { providerAPI } from '../workbench/workbench-api';
import { workbenchAction } from '../workbench/workbench-auth';
import { useLive } from './overview-live';

function Freshness({ resource }: { resource: ReturnType<typeof useLive> }) {
  return <>
    <ReadFeedback resource={resource} label="服務狀態" />
    {resource.error ? <StatusBadge tone="danger">{resource.stale ? '已過期' : '狀態未知'}</StatusBadge> : null}
    <small>最後成功 {resource.updatedAt ? <DateTime value={resource.updatedAt} utc /> : '未取得'}</small>
  </>;
}

// Read one catalog per configured provider, even when multiple routes share it.
function RouteModels({ catalog, settings, id, refresh }: {
  catalog?: ReturnType<typeof providerAPI>; settings: RudyChatSettings; id: string; refresh: number;
}) {
  const read = useCallback((signal: AbortSignal) => catalog!.models(id, signal), [catalog, id]);
  const models = useLive(read, Boolean(catalog), refresh);
  return <div>
    {settings.routes.map((route, index) => {
      if (route.provider_id !== id) return null;
      const check = settings.verifications.find(item => item.id === route.verification_work_id &&
        item.provider_id === id && item.model_id === route.model_id);
      const selectable = models.data?.some(item => item.model_id === route.model_id && item.present && item.enabled);
      return <div key={route.verification_work_id}>
        {index ? `備援 ${index}` : '主用'} <strong>{id} / {route.model_id}</strong>
        {catalog ? <span> · {selectable === undefined ? '可選狀態未知' : selectable ? '清冊可選' : '清冊不可選'}</span> : null}
        {' · '}{!check ? '實測紀錄未取得' : check.status === 'succeeded' ? '設定時實測通過' : check.status === 'failed' ? '實測失敗' : '實測中'}
        {check?.finished_at ? <> <DateTime value={check.finished_at} utc /></> : null}
      </div>;
    })}
    {catalog ? <Freshness resource={models} /> : null}
  </div>;
}

export function OverviewServices({ request, session, scope, refresh }: {
  request: AdminRequest; session: AdminSession; scope: AdminScope; refresh: number;
}) {
  const { workspace_id, project_id } = scope;
  const canReadProviders = !workspace_id && workbenchAction(session, 'provider.read');
  const canReadRoutes = !workspace_id && workbenchAction(session, 'provider.settings.write');
  const canReadNodes = Boolean(workspace_id && project_id && workbenchAction(session, 'settings.read', scope));
  const catalog = useMemo(() => providerAPI(request), [request]);
  const chat = useMemo(() => rudyChatAPI(request), [request]);
  const providers = useLive(catalog.list, canReadProviders, refresh);
  const settings = useLive(chat.settings, canReadRoutes, refresh);
  const readNodes = useCallback((signal: AbortSignal) => {
    const query = new URLSearchParams({ workspace_id: workspace_id!, project_id: project_id! });
    return request<{ nodes: { available_slots: number }[] }>(`/nodes/availability?${query}`, { signal });
  }, [request, workspace_id, project_id]);
  const nodes = useLive(readNodes, canReadNodes, refresh);
  if (!canReadProviders && !canReadRoutes && !canReadNodes) return null;

  const all = providers.data;
  const enabled = all?.filter(item => item.enabled) ?? [];
  const ready = enabled.filter(item => item.available);
  const down = enabled.filter(item => !item.available);
  const routes = settings.data?.routes;
  return <section className="overview-services" aria-label="即時服務狀態">
    {canReadProviders ? <div>
      <h2>推論服務</h2>
      <div>
        <Freshness resource={providers} />
        {all ? <>
          <StatusBadge tone={down.length ? 'danger' : ready.length ? 'success' : 'neutral'}>
            {enabled.length ? `${ready.length} / ${enabled.length} 可用` : all.length ? '全部已停用' : '尚未接入'}
          </StatusBadge>
          {down.slice(0, 2).map(item => <a key={item.id} href={adminHref('providers', { id: item.id })}>
            未就緒：{item.name}（{item.id}）</a>)}
          {all.length > enabled.length ? <span>已停用 {all.length - enabled.length} 個</span> : null}
          {enabled.length ? <details>
            <summary>清冊同步成功 {enabled.filter(item => item.sync_status === 'succeeded').length} / {enabled.length}</summary>
            {enabled.map(item => <div key={item.id}>
              <a href={adminHref('providers', { id: item.id })}>{item.name}（{item.id}）</a>
              {' · '}{item.available ? '可用' : '不可用'} · {item.sync_status === 'succeeded' ? '同步成功'
                : item.sync_status === 'failed' ? '同步失敗' : item.sync_status === 'pending' ? '待同步' : '同步未知'}
              {' · '}最後成功同步 <DateTime value={item.last_sync_success_at} utc />
            </div>)}
          </details> : null}
        </> : null}
      </div>
      <a href={adminHref('providers')}>查看 Provider 與模型</a>
    </div> : null}
    {canReadRoutes ? <div>
      <h2>Rudy 模型</h2>
      <div>
        <Freshness resource={settings} />
        {routes?.length === 0 ? <span>尚未設定，僅提供固定導引</span> : null}
        {settings.data ? [...new Set(settings.data.routes.map(route => route.provider_id))].map(id =>
          <RouteModels key={id} id={id} catalog={canReadProviders ? catalog : undefined} settings={settings.data!} refresh={refresh} />) : null}
      </div>
      <a href={adminHref('rudy')}>調整主用與備援</a>
    </div> : null}
    {canReadNodes ? <div>
      <h2>執行節點</h2>
      <div>
        <Freshness resource={nodes} />
        {nodes.data ? nodes.data.nodes.length
          ? <span>可接單席位 {nodes.data.nodes.reduce((sum, node) => sum + node.available_slots, 0)}</span>
          : <span>尚無可用節點</span> : null}
      </div>
      <a href={scopedHref('nodes', scope)}>查看專案節點</a>
    </div> : null}
  </section>;
}
