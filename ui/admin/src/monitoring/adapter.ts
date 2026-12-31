import { createContext, useContext, useEffect, useState } from 'react';
import { ApiError } from '../api';
import { ResourcesContext } from '../resources';
import type { Meta, Query, Responses } from './types';
import { scope as texts } from '../i18n';

const t = texts('monitoring');

// 同一監控畫面有多支請求。任一支回報撤權時，一併卸載原範圍的報表及抽屜。
export const AccessDenied = createContext<((error: ApiError) => void) | null>(null);
const scope = ['workspaceId', 'projectId'];
const filters = [
  ...scope,
  'sourceProjectId',
  'groupId',
  'target',
  'agentId',
  'type',
  'agentVersion',
  'skillVersion',
  'harnessVersion',
];
const history = [...filters, 'from', 'before'];
const aggregate = [...history, 'previousFrom', 'previousBefore', 'groupBy', 'sort'];
const tasks = [...history, 'taskId', 'attemptId', 'outcome', 'reason', 'unit', 'timeBasis', 'sort'];
const allowed = {
  live: filters,
  summary: aggregate,
  series: [...aggregate, 'granularity'],
  tasks: [...tasks, 'limit', 'cursor'],
  detail: scope,
  insights: history,
  exports: [...aggregate, ...tasks, 'granularity'],
};
type Endpoint = keyof Responses;
type Result<K extends Endpoint> = Responses[K] & { meta: Meta };
export function pathFor(endpoint: Endpoint, values: Query) {
  const params = new URLSearchParams();
  for (const key of allowed[endpoint]) if (values[key]) params.set(key, values[key]);
  if (
    endpoint === 'detail' &&
    (!values.taskId || /^\.{1,2}$|[/\\]/.test(values.taskId) || !values.projectId || !values.workspaceId)
  )
    return '';
  const path = endpoint === 'detail' ? 'tasks/' + encodeURIComponent(values.taskId) : endpoint;
  return path + (params.size ? '?' + params : '');
}
export function useReport<K extends Exclude<Endpoint, 'exports'>>(endpoint: K, query: Query | null, poll = false) {
  const deny = useContext(AccessDenied);
  const request = useContext(ResourcesContext)?.monitoring;
  const path = query && pathFor(endpoint, query);
  const [state, set] = useState<{ path: string; data?: Result<K>; error?: unknown }>();
  const [revision, refresh] = useState(0);
  useEffect(() => {
    if (!request || !path) return;
    const controller = new AbortController();
    let timer: number | undefined;
    let waiting = false;
    // 分頁隱藏時停止查詢，切回來立即更新。
    const next = () => {
      waiting = document.visibilityState !== 'visible';
      if (!waiting) void read(path);
    };
    const resume = () => {
      if (waiting) next();
    };
    async function read(url: string) {
      try {
        const data = (await request!(url, controller.signal)) as Result<K>;
        if (!data?.meta) throw Error(t('incompleteData'));
        if (!controller.signal.aborted) set({ path: url, data });
      } catch (error) {
        if (controller.signal.aborted) return;
        if (error instanceof ApiError && error.problem.status === 403) deny?.(error);
        const denied = error instanceof ApiError && [401, 403, 404].includes(error.problem.status);
        set((old) => ({ path: url, error, data: !denied && old?.path === url ? old.data : undefined }));
        if (denied) return;
      }
      if (poll && !controller.signal.aborted) timer = window.setTimeout(next, 5000);
    }
    void read(path);
    if (poll) document.addEventListener('visibilitychange', resume);
    return () => {
      controller.abort();
      document.removeEventListener('visibilitychange', resume);
      window.clearTimeout(timer);
    };
  }, [path, poll, revision, request, deny]);
  return {
    ...(state?.path === path ? state : undefined),
    error: path === '' ? t('invalidTask') : state?.path === path ? state?.error : undefined,
    retry: () => refresh((n) => n + 1),
  };
}
