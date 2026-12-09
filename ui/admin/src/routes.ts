import { useSyncExternalStore } from 'react';
import type { AdminScope, ReportScope } from './api';

const adminPages = ['workbench', 'providers', 'rudy', 'access', 'overview', 'projects', 'company-agents', 'agent-resources', 'release-inbox', 'nodes', 'tasks', 'workflows', 'audit', 'costs', 'event-subscriptions', 'key-leak-report', 'governance-settings', 'key-requests', 'key-reviews', 'scope'] as const;
export type AdminPage = typeof adminPages[number];
export interface AdminRoute {
  page: AdminPage;
  isEntry: boolean;
  notFound: boolean;
  id: string;
  detail?: string;
  query: URLSearchParams;
  scope: AdminScope;
  agentId?: string;
}

export const scopeQuery = (scope: ReportScope) => ({
  project_id: scope.project_id, workspace_id: scope.workspace_id,
  workbench_workspace_id: scope.workbench_workspace_id, workbench_project_id: scope.workbench_project_id,
});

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
  const [page, encodedId, detail, ...rest] = (separator < 0 ? hash : hash.slice(0, separator)).split('/');
  const knownPage = adminPages.find(item => item === page);
  const query = new URLSearchParams(separator < 0 ? '' : hash.slice(separator + 1));
  let id = '';
  try { id = decodeURIComponent(encodedId ?? ''); } catch { /* Malformed URL fragments have no selection. */ }
  const invalidEventDetail = page === 'event-subscriptions' && detail && (detail !== 'deliveries' || !id);
  const invalidLeakDetail = page === 'key-leak-report' && (id || detail);
  const workspace = query.get('workspace_id') || undefined;
  const selectingAgent = (page === 'company-agents' && !id) ||
    (page === 'projects' && id && detail === 'agents' && workspace);
  return {
    page: knownPage ?? 'scope',
    isEntry: hash === '', id, detail, query,
    notFound: Boolean(hash && (!knownPage || rest.some(Boolean) || (encodedId && !id) || invalidEventDetail || invalidLeakDetail ||
      ((page === 'governance-settings' || page === 'key-reviews') && (encodedId || detail)) || (page === 'key-requests' && detail))),
    scope: { project_id: query.get('project_id') || undefined, workspace_id: workspace },
    agentId: selectingAgent && query.get('agent_id') || undefined,
  };
}

export function projectHref(projectId: string, detail?: string, workspaceId?: string) {
  return adminHref('projects', { id: projectId, detail, query: { workspace_id: workspaceId } });
}

export function agentResourcesHref(projectId?: string, query?: Record<string, string | undefined>) {
  return projectId ? adminHref('projects', { id: projectId, detail: 'agent-resources', query }) : adminHref('agent-resources', { query });
}

// Selection keeps the existing assignment route; the catalog's path ID still opens release history.
export function agentSelectionHref(agentId?: string, workspace?: Required<AdminScope>) {
  return workspace
    ? adminHref('projects', { id: workspace.project_id, detail: 'agents', query: { workspace_id: workspace.workspace_id, agent_id: agentId } })
    : adminHref('company-agents', { query: { agent_id: agentId } });
}

export function agentTaskHistoryHref(agentId: string, scope: AdminScope = {}) {
  return adminHref('tasks', { query: { ...scopeQuery(scope), all: scope.project_id ? undefined : '1', agent_id: agentId } });
}
