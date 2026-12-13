import { createContext, useContext, useLayoutEffect } from 'react';
import { NavIcon } from '../brand';
import { Button } from '@agent-gateway/ui';
import type { AdminScope, AdminSession } from '../api';
import { workbenchAction } from '../workbench/workbench-auth';

export const rudyDiagnosisAction = 'rudy.model.diagnose';

export function rudyScopeAllowed(session: AdminSession, scope: AdminScope) {
  const workspace = session.workspaces.find(item => item.id === scope.workspace_id);
  return workbenchAction(session, rudyDiagnosisAction, scope) &&
    (!scope.workspace_id || Boolean(workspace && (!scope.project_id || workspace.project_ids.includes(scope.project_id))));
}

export function rudyDialogAllowed(available: boolean, scope: AdminScope | undefined, canDiagnose: (scope: AdminScope) => boolean) {
  return available && (!scope || canDiagnose(scope));
}

export interface RudyPageContext {
  scope?: AdminScope;
  providerId?: string;
  modelId?: string;
  taskId?: string;
  attemptId?: string;
  reasonCode?: string;
  verificationWorkId?: string;
  sandboxRunId?: string;
  draft?: { kind: 'gateway' | 'resource'; id: string; version: number };
}

export interface RudyTools {
  session?: AdminSession;
  links: { id: string; label: string; href: string }[];
  createWorkspace?: (body: { id: string; name: string }) => Promise<{ id: string }>;
  preview: boolean;
}

interface RudyAccess extends RudyTools {
  expanded: boolean;
  close: () => void;
  open: (source?: RudyPageContext) => void;
  register: (source: RudyPageContext) => () => void;
}

export const Rudy = createContext<RudyAccess | null>(null);

export function isRudyModelReason(reason?: string | null) {
  return Boolean(reason && (/^(?:provider|model)_/.test(reason) || reason === 'policy_denied' ||
    reason === 'policy_revoked' || reason === 'outcome_unknown'));
}

export function useRudyPageContext(source: RudyPageContext | undefined) {
  const register = useContext(Rudy)?.register;
  useLayoutEffect(() => source && register?.(source), [register, source]);
}

export function RudyEntry({ source, global = false, label }: { source?: RudyPageContext; global?: boolean; label?: string }) {
  const access = useContext(Rudy);
  return access ? <Button compact={!global} variant={global ? 'secondary' : 'quiet'}
    className={global ? 'rudy-entry' : undefined} aria-haspopup="dialog" aria-expanded={global ? access.expanded : undefined}
    onClick={() => global && access.expanded ? access.close() : access.open(source)}>
    {global ? <NavIcon name="rudy" /> : null}
    {label ?? (global ? 'Rudy' : '請 Rudy 排錯')}
  </Button> : null;
}
