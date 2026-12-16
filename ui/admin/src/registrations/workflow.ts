import { useEffect, useRef, useState } from 'react';
import { AdminError, describeAdminError, json } from '../api';
import type { AdminRequest, AdminSession } from '../api';
import { workbenchAction } from '../workbench/workbench-auth';
import { reviewPath, states } from './reviews';
import type { DispatchPolicy, Impact, Item, Scope, TrialChoice, SavedTrial } from './reviews';

export type Trial = Pick<SavedTrial, 'trialId' | 'status'> & Partial<SavedTrial>;
export type Run = { trial: Trial; candidate: string; policy: number };
type Result = { impact?: Impact; messages: string[]; failed?: string[]; conflict?: boolean };
export function outcomes(items: Item[]): Result {
  return {
    messages: items.map(i => i.name + ' · r' + i.revision + ' · ' + (i.error ?
      i.error.message + '（' + i.error.code + '）' : i.suggestion === 'second_review_required' ?
      '首位已核准，待另一位管理者以同一證據覆核' : states[i.status] + (i.suggestion ? ' · ' + i.suggestion : ''))),
    failed: items.filter(i => i.error).map(i => i.itemId),
    conflict: items.some(i => i.error && /conflict|expired|mismatch/.test(i.error.code)),
  };
}

export const conflictText = '設定已更新，請重新檢視差異。意見已保留，請重新選取項目與候選。';
export type Workflow = ReturnType<typeof useWorkflow>;
export function useWorkflow(request: AdminRequest, scope: Scope, session: AdminSession, id: string,
  reload: () => void, onAccessLost: () => void, loading: boolean, history: Map<string, Record<string, Run>>) {
  const root = reviewPath(scope).slice(0, -'/registrations'.length);
  const path = reviewPath(scope, id);
  const can = (action: string) => session.actor.kind === 'human' && workbenchAction(session, action, scope);
  const [entries, record] = useState<(Result & { actor: string; operationId: string; at: string })[]>([]);
  const [notes, setNotes] = useState<Record<string, string>>({});
  const [policies, setPolicies] = useState<Record<string, DispatchPolicy>>({});
  const [planned, plan] = useState<TrialChoice[]>([]);
  const [checked, check] = useState<string[]>([]);
  const [messages, report] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [epoch, reset] = useState(0);
  const [runs, setRuns] = useState<Record<string, Run>>(() => history.get(path) ?? {});
  useEffect(() => { history.set(path, runs); }, [path, history, runs]);
  const active = useRef<AbortController | null>(null);
  const retry = useRef<{ key: string; operationId: string } | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  function refresh() {
    plan([]);
    check([]);
    reset(n => n + 1);
    reload();
  }
  async function send<T>(url: string, body: object, done: (value: T) => Result, note?: string) {
    if (active.current || loading) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    report([]);
    try {
      const key = JSON.stringify([url, body]);
      const operationId = retry.current?.key === key ? retry.current.operationId : crypto.randomUUID();
      retry.current = { key, operationId };
      const value = await request<T>(url, { ...json('POST', { operationId, ...body }), signal: controller.signal });
      if (controller.signal.aborted) return;
      retry.current = null;
      const result = done(value);
      record(previous => [{ ...result, operationId, actor: session.actor.id, at: new Date().toLocaleString('zh-TW') }, ...previous]);
      report(result.conflict ? [conflictText, ...result.messages] : result.messages);
      if (note && !result.failed?.length) setNotes(prev => ({ ...prev, [note]: '' }));
      plan([]);
      check(result.conflict ? [] : result.failed ?? []);
      reset(n => n + 1);
      reload();
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof AdminError && error.status === 409) {
        report([conflictText, error.code === 'evidence_expired' ? '證據過期或配置已變更，請重新試跑。' : error.code ?? '版本衝突']);
        refresh();
      } else {
        if (error instanceof AdminError && [401, 403, 404].includes(error.status)) onAccessLost();
        report([describeAdminError(error)]);
      }
    } finally {
      active.current = null;
      setBusy(false);
    }
  }
  function decide(items: object[], key: string) {
    return send<{ items: Item[] }>(path + '/decisions', { items }, r => outcomes(r.items), key);
  }
  return { request, scope, path, root, can, send, decide, busy: busy || loading, refresh, epoch, messages, entries,
    notes, edit: (key: string, text: string) => setNotes(prev => ({ ...prev, [key]: text })),
    policies, setPolicies, planned, plan, checked, check, runs, remember: (key: string, run: Run) => setRuns(prev => ({ ...prev, [key]: run })) };
}
