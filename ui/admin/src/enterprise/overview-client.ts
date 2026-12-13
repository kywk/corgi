import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { adminHref, projectHref, scopedHref } from '../routes';
import { isSuperadmin, workbenchAction } from '../workbench/workbench-auth';
import type { OverviewWindow } from './overview-model';

export const sourceLabels = {
  provider: '服務失聯', budget: '預算告警', review: '待審', key: 'Key 即將到期', task: '歷史失敗任務',
};
export type Kind = keyof typeof sourceLabels;
export interface InboxItem {
  kind: Kind;
  scope: AdminScope;
  source_id: string;
  event_version: string;
  severity: 'critical' | 'action' | 'warning' | 'history';
  occurred_at: string;
  reason_code: string;
  object_key: string;
}
export interface Inbox {
  as_of: string;
  sources: { kind: Kind; status: 'ok' | 'unknown'; last_success_at: string | null; total?: number }[];
  items: InboxItem[];
  next_cursor?: string;
}

export function readInbox(request: AdminRequest, scope: AdminScope, period: OverviewWindow,
  kind?: Kind, cursor?: string) {
  const query = new URLSearchParams({ from: period.from, before: period.before, limit: '10' });
  if (scope.workspace_id) query.set('workspace_id', scope.workspace_id);
  if (scope.project_id) query.set('project_id', scope.project_id);
  if (kind) query.set('kind', kind);
  if (cursor) query.set('cursor', cursor);
  return (signal: AbortSignal) => request<Inbox>(`/operations/inbox?${query}`, { signal });
}

export function inboxRows(data: Inbox, scope: AdminScope) {
  const known = new Set(data.sources.filter(s => s.status === 'ok' && s.total !== undefined).map(s => s.kind));
  const visible = data.items.filter(item => known.has(item.kind) &&
    (!scope.workspace_id || item.scope.workspace_id === scope.workspace_id) &&
    (!scope.project_id || item.scope.project_id === scope.project_id));
  return { known, visible };
}

export function itemHref(session: AdminSession, item: InboxItem, period: OverviewWindow, back: string) {
  const { kind, scope, source_id: id } = item;
  const { workspace_id, project_id } = scope;
  if (workspace_id && !isSuperadmin(session) && !session.workspaces.some(workspace =>
    workspace.id === workspace_id && (!project_id || workspace.project_ids.includes(project_id)))) return;
  const allowed = (action: string) => workbenchAction(session, action, scope);
  switch (kind) {
    case 'provider':
      if (!workspace_id && allowed('provider.read')) return adminHref('providers', { id });
      break;
    case 'task':
      if (workspace_id && project_id && allowed('settings.read')) return scopedHref('tasks', scope, id, undefined,
        { from: period.from, before: period.before, status: 'failed', return_to: back });
      break;
    case 'budget':
      if (workspace_id && project_id && allowed('cost.read')) return scopedHref('costs', scope, undefined, undefined,
        { currency: id, view: 'budgets', return_to: back });
      break;
    case 'review':
      if (allowed('release.publish') && (workspace_id || allowed('platform.policy.write'))) {
        const inbox = scopedHref('release-inbox', scope, undefined, undefined, { focus: id });
        const [agent, draft] = item.object_key.split('/');
        if (!agent || draft !== id) return inbox;
        const query = { draft_id: id, return_to: inbox };
        return workspace_id && project_id
          ? projectHref({ workspace_id, project_id }, 'agents', { agent_id: agent, ...query })
          : adminHref('company-agents', { id: agent, query });
      }
      break;
    case 'key':
      if (workspace_id && project_id && allowed('key.issue')) return projectHref({ workspace_id, project_id }, 'keys');
  }
}
