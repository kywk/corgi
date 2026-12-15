import { AdminError, json } from '../api';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import type { RudyChatRoute } from './rudy-chat-api';
import { workbenchAction } from '../workbench/workbench-auth';

type Project = Required<AdminScope>;
export interface Thresholds {
  period: 'day' | 'month';
  mode: 'shadow' | 'hard';
  warning_micros: string;
  limit_micros: string;
}
type Budget = Thresholds & { version: number };
export type Action =
  | { action: 'project.create'; workspace_id: string; slug?: string | null; name: string }
  | (Project & Thresholds & { action: 'budget.update'; currency: string; expected_version: number })
  | { action: 'rudy.chat.reorder'; expected_version: number; routes: RudyChatRoute[] };

export interface Preview {
  id: string;
  status: 'preview' | 'expired' | 'applied';
  target: string;
  before: null | Budget | { version: number; routes: RudyChatRoute[] };
  after: Action;
  impact: string;
  approval_required: boolean;
  expires_at: string;
  project_id?: string;
  result_version?: number;
  audit_ref?: string;
}

export function allowedActions(session: AdminSession, scope: AdminScope) {
  const actions: Action['action'][] = [];
  if (session.actor.kind !== 'human' || !session.actor.id) return actions;
  const { workspace_id, project_id } = scope;
  const workspace = session.workspaces.find(item => item.id === workspace_id);
  if (workspace && (!project_id || workspace.project_ids.includes(project_id))) {
    if (workbenchAction(session, 'project.write', { workspace_id })) actions.push('project.create');
    if (project_id && workbenchAction(session, 'budget.write', scope) && workbenchAction(session, 'cost.read', scope)) {
      actions.push('budget.update');
    }
  }
  if (!workspace_id && !project_id && workbenchAction(session, 'provider.settings.write')) actions.push('rudy.chat.reorder');
  return actions;
}

export function moveRoute(routes: RudyChatRoute[], from: number, to: number) {
  const next = [...routes];
  const [route] = next.splice(from, 1);
  next.splice(to, 0, route);
  return next;
}

export function canConfirm(preview: Preview) {
  return preview.status === 'preview' && !preview.approval_required && Date.parse(preview.expires_at) > Date.now();
}

const path = '/rudy/actions/previews';

export function actionAPI(request: AdminRequest) {
  const lookup = (id: string) => request<Preview>(`${path}/${encodeURIComponent(id)}`);
  return {
    budgets: async ({ workspace_id, project_id }: Project, signal: AbortSignal) => {
      const query = new URLSearchParams({ workspace_id, project_id, limit: '1' });
      const report = await request<{ budgets: (Budget & Project & { currency: string })[] }>(`/costs?${query}`, { signal });
      return report.budgets.filter(row => row.workspace_id === workspace_id && row.project_id === project_id);
    },
    preview: (action: Action) => request<Preview>(path, json('POST', action)),
    lookup,
    async confirm(preview: Preview, requestID: string) {
      if (!canConfirm(preview)) throw new AdminError(409);
      try {
        await request<Preview>(`${path}/${encodeURIComponent(preview.id)}/apply`,
          json('POST', { confirmed: true, request_id: requestID }));
      } catch (error) {
        // A transport failure may follow a committed transaction. Read before allowing another confirmation.
        if (error instanceof AdminError && error.status >= 400 && error.status < 500) throw error;
      }
      return lookup(preview.id);
    },
  };
}
