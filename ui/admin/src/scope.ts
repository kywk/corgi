import { useEffect } from 'react';
import { useResource } from './resources';
import { navigate, type Route } from './router';

export type Option = { id: string; name: string };
const none: Option[] = [];

/** 網址沒有指定範圍時選第一個，並寫回網址供重新整理與分享。 */
export function useScope(route: Route) {
  const workspaces = useResource<{ workspaces: Option[] }>('listWorkspaces', { view: 'menu' });
  const list = workspaces.data?.workspaces;
  const workspaceId = !list || list.some((w) => w.id === route.workspaceId) ? route.workspaceId : (list[0]?.id ?? '');
  const projects = useResource<{ projects: Option[] }>('listProjects', workspaceId ? { workspaceId, view: 'menu' } : null);
  const options = projects.data?.projects;
  const all = route.projectId === 'all';
  const known = !options || all || options.some((p) => p.id === route.projectId);
  const projectId = known ? route.projectId : (options[0]?.id ?? '');
  useEffect(() => {
    if (workspaceId !== route.workspaceId || projectId !== route.projectId) navigate({ workspaceId, projectId }, { replace: true });
  }, [workspaceId, projectId, route]);
  return {
    workspaces: list ?? none,
    projects: options ?? none,
    workspaceId,
    projectId: all ? '' : projectId,
    // 網址已指定範圍時直接載入頁面，不等選單清單。
    ready: (!!route.workspaceId && !!route.projectId) || (!!list && (!workspaceId || !!options)),
    error: workspaces.error ?? projects.error,
    retry: () => {
      workspaces.reload();
      projects.reload();
    },
  };
}

export type ActiveScope = ReturnType<typeof useScope>;
