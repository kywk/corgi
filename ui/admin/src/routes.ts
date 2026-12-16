import { useEffect, useState } from 'react';
import type { AdminScope } from './api';

const adminPages = [
  'overview', 'transfers', 'rudy', 'projects', 'registrations', 'tasks', 'workflows', 'costs',
  'company-agents', 'agent-resources', 'release-inbox',
  'providers', 'nodes', 'api-keys', 'key-requests', 'key-reviews',
  'access', 'governance-settings', 'audit', 'event-subscriptions', 'key-leak-report', 'scope',
] as const;

export type AdminPage = typeof adminPages[number];

export interface AdminRoute {
  page: AdminPage;
  id: string;
  detail: string;
  isEntry: boolean;
  notFound: boolean;
  scope: AdminScope;
  agentId?: string;
  query: URLSearchParams;
}

export const scopeQuery = (scope: AdminScope) => ({
  workspace_id: scope.workspace_id || undefined,
  project_id: scope.workspace_id && scope.project_id ? scope.project_id : undefined,
});

export function adminHref(page: AdminPage, options: {
  id?: string; detail?: string; query?: Record<string, string | undefined>;
} = {}) {
  const { id, detail, query = {} } = options;
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value) params.set(key, value);
  }
  const path = detail && id ? `${page}/${encodeURIComponent(id)}/${detail}`
    : id ? `${page}/${encodeURIComponent(id)}` : page;
  const search = params.toString();
  return search ? `#${path}?${search}` : `#${path}`;
}

export function scopedHref(page: AdminPage, scope: AdminScope, id?: string, detail?: string, query?: Record<string, string | undefined>) {
  return adminHref(page, { id, detail, query: { ...scopeQuery(scope), ...query } });
}

export function projectHref(scope: Required<AdminScope>, detail?: string, query?: Record<string, string | undefined>) {
  return adminHref('projects', { id: scope.project_id, detail, query: { workspace_id: scope.workspace_id, ...query } });
}

export function agentResourcesHref(scope?: Required<AdminScope>, query?: Record<string, string | undefined>) {
  return scope ? projectHref(scope, 'agent-resources', query) : adminHref('agent-resources', { query });
}

export function agentSelectionHref(agentId?: string, scope?: Required<AdminScope>) {
  return scope
    ? projectHref(scope, 'agents', { agent_id: agentId })
    : adminHref('company-agents', { id: agentId });
}

export function agentTaskHistoryHref(agentId: string, scope: AdminScope = {}) {
  return adminHref('tasks', { query: { ...scopeQuery(scope), all: scope.project_id ? undefined : '1', agent_id: agentId } });
}

const validId = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;
const projectDetails = new Set(['', 'designer', 'agents', 'agent-resources', 'policy', 'subprojects', 'costs', 'tasks', 'rehearsal', 'evaluation']);

export function useRoute(): AdminRoute {
  const [hash, setHash] = useState(() => window.location.hash.slice(1));
  useEffect(() => {
    const sync = () => setHash(window.location.hash.slice(1));
    window.addEventListener('hashchange', sync);
    return () => window.removeEventListener('hashchange', sync);
  }, []);

  return parseRoute(hash);
}

export function parseRoute(hash: string): AdminRoute {
  const separator = hash.indexOf('?');
  const [page, encodedId = '', detail = '', ...rest] = (separator < 0 ? hash : hash.slice(0, separator)).split('/');
  const knownPage = adminPages.find(item => item === page);
  const query = new URLSearchParams(separator < 0 ? '' : hash.slice(separator + 1));
  let id = '';
  try { id = decodeURIComponent(encodedId); } catch { /* Malformed URL fragments have no selection. */ }

  const workspace = query.get('workspace_id') || undefined;
  const project = (knownPage === 'projects' && id ? id : query.get('project_id')) || undefined;
  const selectingAgent = (page === 'company-agents' && !id) || (page === 'projects' && id && detail === 'agents' && workspace);

  const invalidScope = ['workspace_id', 'project_id'].some(key =>
    query.has(key) && (query.getAll(key).length !== 1 || !validId.test(query.get(key) ?? ''))) ||
    (page === 'projects' && id && query.has('project_id') && query.get('project_id') !== id);
  const invalidDetail =
    (page === 'transfers' && (!workspace || project || encodedId || detail)) ||
    (page === 'registrations' && (!project || Boolean(detail) || (id && !/^reg_[A-Za-z0-9_-]{1,124}$/.test(id)))) ||
    (page === 'projects' && (detail && (!id || !projectDetails.has(detail)))) ||
    (page === 'company-agents' && Boolean(detail && (detail !== 'evaluation' || !id))) ||
    (page === 'tasks' && Boolean(detail && (detail !== 'agent-configuration' || !id))) ||
    (page === 'audit' && Boolean(detail && ((detail !== 'export' && detail !== 'revision') || !id))) ||
    (page === 'event-subscriptions' && Boolean(detail && (detail !== 'deliveries' || !id))) ||
    (page === 'providers' && Boolean(detail && (detail !== 'edit' || !id))) ||
    ((page === 'workflows' || page === 'key-requests' || page === 'rudy') && Boolean(detail)) ||
    ((page === 'overview' || page === 'costs' || page === 'release-inbox' || page === 'nodes' || page === 'access' ||
      page === 'governance-settings' || page === 'key-reviews' || page === 'key-leak-report' || page === 'agent-resources' ||
      page === 'api-keys' || page === 'scope') && Boolean(encodedId || detail));

  return {
    page: knownPage ?? 'scope',
    isEntry: hash === '',
    id,
    detail,
    query,
    notFound: Boolean(hash && (invalidScope || !knownPage || rest.length || (encodedId && !validId.test(id)) || invalidDetail || (project && !workspace))),
    scope: { workspace_id: workspace, project_id: project },
    agentId: selectingAgent && query.get('agent_id') || undefined,
  };
}

// Restore only public selectors after login. Exclude credentials and nested URLs.
const shareable = new Set([
  'workspace_id', 'project_id', 'agent_id', 'task_id', 'attempt_id', 'request_id', 'target_id', 'target_type',
  'provider_id', 'key_lineage_id', 'resource_id', 'revision', 'draft_id', 'run_id', 'replaces_lineage_id', 'effective_agent_id',
  'all', 'unassigned', 'status', 'execution_kind', 'from', 'before', 'currency', 'group_by', 'view',
  'focus', 'create', 'linked', 'action', 'reason_code', 'outcome', 'kind', 'source', 'at_basis', 'window_end', 'library',
  'setup', 'resume', 'workspace_preflight', 'offset', 'agent_offset', 'cursor', 'trace_cursor', 'own_cursor', 'q',
]);

export function loginReturn(route: AdminRoute) {
  if (route.notFound || route.isEntry) return '';
  const query = Object.fromEntries([...route.query].filter(([key]) => shareable.has(key)));
  const href = adminHref(route.page, { id: route.id, detail: route.detail, query });
  return href.length <= 2048 ? href : '';
}
