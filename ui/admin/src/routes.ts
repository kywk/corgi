import { useSyncExternalStore } from 'react';
import type { AdminScope } from './api';

export type AdminPage = 'overview' | 'projects' | 'company-agents' | 'nodes' | 'tasks' | 'workflows' | 'audit' | 'costs' | 'scope';
export interface AdminRoute {
  page: AdminPage;
  id: string;
  detail?: string;
  query: URLSearchParams;
  scope: AdminScope;
}

export const scopeQuery = (scope: AdminScope) => ({ project_id: scope.project_id, workspace_id: scope.workspace_id });

export function adminHref(page: AdminPage, options: {
  id?: string; detail?: string; query?: Record<string, string | undefined>;
} = {}) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(options.query ?? {})) {
    if (value) params.set(key, value);
  }
  return `#${page}${options.id ? `/${encodeURIComponent(options.id)}` : ''}${options.detail ? `/${options.detail}` : ''}${params.size ? `?${params}` : ''}`;
}

function subscribe(listener: () => void) {
  window.addEventListener('hashchange', listener);
  return () => window.removeEventListener('hashchange', listener);
}
const currentHash = () => window.location.hash.slice(1);

export function useRoute(): AdminRoute {
  const hash = useSyncExternalStore(subscribe, currentHash);
  const separator = hash.indexOf('?');
  const [page, encodedId, detail] = (separator < 0 ? hash : hash.slice(0, separator)).split('/');
  const query = new URLSearchParams(separator < 0 ? '' : hash.slice(separator + 1));
  let id = '';
  try { id = decodeURIComponent(encodedId ?? ''); } catch { /* Malformed URL fragments have no selection. */ }
  return {
    page: page === 'overview' || page === 'company-agents' || page === 'nodes' || page === 'tasks' || page === 'workflows' || page === 'audit' || page === 'costs' || page === 'scope'
      ? page : page ? 'projects' : 'scope',
    id, detail, query,
    scope: { project_id: query.get('project_id') || undefined, workspace_id: query.get('workspace_id') || undefined },
  };
}

export function projectHref(projectId: string, detail?: string, workspaceId?: string) {
  return adminHref('projects', { id: projectId, detail, query: { workspace_id: workspaceId } });
}
