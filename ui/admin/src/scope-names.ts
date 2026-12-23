import { useMemo } from 'react';
import type { Fields } from './api';
import { useResource } from './resources';

const pair = (row: Fields) => [String(row.id), String(row.name)] as const;

/** 把識別碼換成名稱。清單共用快取，不會多送請求給已載入的資料。 */
export function useScopeNames(scope: { workspaceId: string; projectId: string }, withTargets = false) {
  const { workspaceId, projectId } = scope;
  const { data: workspaces } = useResource<{ workspaces: Fields[] }>('listWorkspaces', { view: 'menu' });
  const { data: projects } = useResource<{ projects: Fields[] }>('listProjects', workspaceId ? { workspaceId, view: 'menu' } : null);
  const target = withTargets && workspaceId && projectId ? { workspaceId, projectId } : null;
  const { data: agents } = useResource<{ items: Fields[] }>('listUpstreamAgents', target);
  const { data: groups } = useResource<{ items: Fields[] }>('listAgentGroups', target);
  return useMemo(
    () => new Map([workspaces?.workspaces, projects?.projects, agents?.items, groups?.items].flatMap((rows) => rows?.map(pair) ?? [])),
    [workspaces, projects, agents, groups],
  );
}
