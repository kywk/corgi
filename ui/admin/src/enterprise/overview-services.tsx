import { useMemo } from 'react';
import { StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminSession } from '../api';
import { ReadFeedback, useAdminRead } from '../components';
import { adminHref } from '../routes';
import { rudyChatAPI } from '../rudy-chat-api';
import { providerAPI } from '../workbench-api';
import { workbenchAction } from '../workbench-auth';

export function OverviewServices({ request, session }: { request: AdminRequest; session: AdminSession }) {
  const canReadProviders = workbenchAction(session, 'provider.read');
  const canReadRoutes = workbenchAction(session, 'provider.settings.write');
  const catalog = useMemo(() => providerAPI(request), [request]);
  const chat = useMemo(() => rudyChatAPI(request), [request]);
  const providers = useAdminRead(catalog.list, 15000, canReadProviders);
  const settings = useAdminRead(chat.settings, 15000, canReadRoutes);
  if (!canReadProviders && !canReadRoutes) return null;

  const all = providers.error ? undefined : providers.data;
  const enabled = all?.filter(item => item.enabled) ?? [];
  const ready = enabled.filter(item => item.available);
  const down = enabled.filter(item => !item.available);
  const routes = settings.error ? undefined : settings.data?.routes;
  return <section className="overview-services" aria-label="平台服務">
    {canReadProviders ? <div>
      <h2>推論服務</h2>
      <div>
        <ReadFeedback resource={providers} label="推論服務" />
        {all ? <>
          <StatusBadge tone={down.length ? 'danger' : ready.length ? 'success' : 'neutral'}>
            {enabled.length ? `${ready.length} / ${enabled.length} 可用` : all.length ? '全部已停用' : '尚未接入'}
          </StatusBadge>
          {down.length ? <span>未就緒：{down.slice(0, 2).map(item => item.name).join('、')}{down.length > 2 ? ` 等 ${down.length} 個` : ''}</span>
            : ready.length === 1 ? <span>{ready[0].name}</span> : null}
          {all.length > enabled.length ? <span>已停用 {all.length - enabled.length} 個</span> : null}
        </> : null}
      </div>
      <a href={adminHref('providers')}>查看 Provider 與模型</a>
    </div> : null}
    {canReadRoutes ? <div>
      <h2>Rudy 模型</h2>
      <div>
        <ReadFeedback resource={settings} label="Rudy 設定" />
        {routes?.length === 0 ? <span>尚未設定，僅提供固定導引</span> : null}
        {routes?.map((route, index) => <span key={route.verification_work_id}>
          {index ? `備援 ${index}` : '主用'} <strong>{route.model_id}</strong>
          {routes.some(other => other !== route && other.model_id === route.model_id) ? `（${route.provider_id}）` : null}
          {all && !ready.some(item => item.id === route.provider_id) ? <StatusBadge tone="danger">供應服務不可用</StatusBadge> : null}
        </span>)}
      </div>
      <a href={adminHref('rudy')}>調整主用與備援</a>
    </div> : null}
  </section>;
}
