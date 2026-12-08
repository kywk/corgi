import { createContext, useContext, useLayoutEffect } from 'react';
import { Button } from '@agent-gateway/ui';
import type { AdminScope } from './api';
import type { WorkbenchScope } from './workbench-auth';

export interface RudyPageContext {
  scope?: WorkbenchScope;
  providerId?: string;
  modelId?: string;
  taskId?: string;
  attemptId?: string;
  reasonCode?: string;
  verificationWorkId?: string;
  sandboxRunId?: string;
  draft?: { kind: 'gateway' | 'resource'; id: string; version: number };
  legacyScope?: AdminScope;
}

interface RudyAccess {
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
    className={global ? 'rudy-entry' : undefined} aria-haspopup="dialog" onClick={() => access.open(source)}>
    {label ?? (global ? 'Rudy' : '請 Rudy 排錯')}
  </Button> : null;
}
