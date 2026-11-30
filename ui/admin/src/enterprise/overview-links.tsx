import { useEffect, useRef } from 'react';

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

export function OverviewBackLink({ href }: { href?: string }) {
  const link = useRef<HTMLAnchorElement>(null);
  useEffect(() => { if (href) link.current?.focus(); }, [href]);
  return href ? <a ref={link} className="admin-back overview-back" href={href}>返回公司概況</a> : null;
}
