import { PageHeader } from '@agent-gateway/ui';
import { DetailHeader } from '../workbench/workbench-shell';

export function agentFilter(query: URLSearchParams) {
  return query.get('agent_id') ?? (query.get('unassigned') === '1' ? '' : undefined);
}

export function agentFilterQuery(id: string | undefined) {
  return { agent_id: id || undefined, unassigned: id === '' ? '1' : undefined };
}

export function overviewScopeFilters(query: URLSearchParams) {
  return {
    from: query.get('from') ?? undefined, before: query.get('before') ?? undefined,
    ...agentFilterQuery(agentFilter(query)), currency: query.get('currency') ?? undefined,
  };
}

export function overviewReturn(query: URLSearchParams) {
  const href = query.get('return_to');
  return href === '#overview' || href?.startsWith('#overview?') ? href : undefined;
}

export function utcBoundary(value: string) {
  return value.replace(/T00:00:00(?:\.0+)?Z$/, '').replace('T', ' ').replace(/Z$/, '');
}

export function OverviewDrilldownHeader({ title, description, returnTo }: {
  title: string; description: string; returnTo?: string;
}) {
  return returnTo
    ? <DetailHeader title={title} backHref={returnTo} backLabel="返回公司概況" focusHeading />
    : <PageHeader title={title} description={description} />;
}
