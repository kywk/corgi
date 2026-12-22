import { useMemo, useSyncExternalStore } from 'react';
import { leaveBlocked } from './unsaved-changes';

// 網址帶著頁面與範圍，重新整理或分享連結都能回到同一個畫面。
export interface Route {
  page: string;
  workspaceId: string;
  /** '' 尚未指定；'all' 表示全部專案。 */
  projectId: string;
  query: string;
  /** 篩選條件，格式為 key=value&key=value。 */
  filter: string;
  item: string;
}

const names = { workspaceId: 'ws', projectId: 'project', query: 'q', filter: 'filter', item: 'item' } as const;

export function parseRoute(hash: string): Route {
  const [page = '', search = ''] = hash.replace(/^#/, '').split('?');
  const params = new URLSearchParams(search);
  return {
    page,
    workspaceId: params.get(names.workspaceId) ?? '',
    projectId: params.get(names.projectId) ?? '',
    query: params.get(names.query) ?? '',
    filter: params.get(names.filter) ?? '',
    item: params.get(names.item) ?? '',
  };
}

export function formatRoute(route: Partial<Route>): string {
  const params = new URLSearchParams();
  for (const [key, name] of Object.entries(names)) {
    const value = route[key as keyof typeof names];
    if (value) params.set(name, value);
  }
  return `#${route.page ?? ''}${params.size ? `?${params}` : ''}`;
}

let hash = typeof location === 'undefined' ? '' : location.hash;
let route = parseRoute(hash);
const listeners = new Set<() => void>();

function sync() {
  if (location.hash === hash) return;
  if (leaveBlocked()) {
    history.replaceState(null, '', hash || '#');
    return;
  }
  hash = location.hash;
  route = parseRoute(hash);
  listeners.forEach((notify) => notify());
}

function subscribe(notify: () => void) {
  if (!listeners.size) window.addEventListener('hashchange', sync);
  listeners.add(notify);
  return () => {
    listeners.delete(notify);
    if (!listeners.size) window.removeEventListener('hashchange', sync);
  };
}

export function useRoute(): Route {
  return useSyncExternalStore(subscribe, () => route, () => route);
}

/** 篩選與自動選定的範圍用 replace，不堆疊返回紀錄。 */
export function navigate(change: Partial<Route>, { replace = false } = {}) {
  const next = formatRoute({ ...route, ...change });
  if (next === formatRoute(route)) return;
  if (replace) history.replaceState(null, '', next);
  else history.pushState(null, '', next);
  sync();
}

/** 讀寫網址中的篩選條件；空值代表不篩選。 */
export function useFilters() {
  const { filter } = useRoute();
  const values = useMemo(() => Object.fromEntries(new URLSearchParams(filter)) as Record<string, string>, [filter]);
  const set = (key: string, value: string) => {
    const params = new URLSearchParams(filter);
    if (value) params.set(key, value);
    else params.delete(key);
    navigate({ filter: params.toString() }, { replace: true });
  };
  return { values, set };
}

/** 清除搜尋與篩選。 */
export const clearFilters = () => navigate({ query: '', filter: '' }, { replace: true });

/** 換頁保留範圍，清除前一頁的搜尋與開啟項目。 */
export function pageLink(page: string, current: Route): string {
  return formatRoute({ page, workspaceId: current.workspaceId, projectId: current.projectId });
}
