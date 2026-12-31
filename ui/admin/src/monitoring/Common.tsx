import { createContext, type ReactNode, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { t } from '../i18n/monitoring';
import { ErrorNotice, SkeletonRows } from '../components/feedback';
import { useResources } from '../resources';
import { useScopeNames } from '../scope-names';
import { ApiError } from '../api';
import { AccessDenied, pathFor } from './adapter';
import { clock, missingReason, period } from './format';
import { useLocale } from '../i18n/locale';
import type { AgentKey, Meta, Query, Responses, Scope } from './types';

type Names = { project: (id?: string) => string; agent: (key: AgentKey) => string };
export const NamesContext = createContext<Names>({ project: (id) => id || t('unknown'), agent: (key) => key.agentId });
/** 清單只含目前專案的上游 Agent，其他來源的同名識別碼不能套用。 */
export function useNames(scope: Scope): Names {
  const names = useScopeNames(scope, true);
  const now = useLocale();
  return useMemo(() => ({
    project: (id) => (id ? (names.get(id) ?? id) : t('unknown')),
    agent: (key) => (key.sourceProjectId === scope.projectId && names.get(key.agentId)) || key.agentId,
  }), [names, scope.projectId, now]);
}

export function ReportScope({ children }: { children: ReactNode }) {
  const [error, deny] = useState<ApiError>();
  return error ? (
    <ErrorNotice error={error} retry={() => deny(undefined)} />
  ) : (
    <AccessDenied value={deny}>{children}</AccessDenied>
  );
}

type StatusProps = {
  result: { data?: { meta: Meta }; error?: unknown; retry: () => void };
  /** 同頁已有更新時間的次要面板，只在失敗或資料不完整時顯示。 */
  secondary?: boolean;
};
export function Status({ result, secondary }: StatusProps) {
  const m = result.data?.meta;
  const stamped = m && (!secondary || result.error !== undefined || m.missingReason);
  return (
    <>
      {result.error !== undefined ? (
        <ErrorNotice error={result.error} retry={result.retry} />
      ) : (
        !m && <SkeletonRows rows={2} />
      )}
      {stamped && (
        <small className="faint">
          {m.missingReason && <>{missingReason(m.missingReason)} · </>}
          {t('updated', { time: clock(m.timezone)(m.updatedAt), zone: m.timezone })}
        </small>
      )}
    </>
  );
}
export type Report = 'agents' | 'projects' | 'series' | 'tasks' | 'failureReasons';
export const reports = t.group('report.');
export function Export({ query, options }: { query: Query; options: Report[] }) {
  const deny = useContext(AccessDenied);
  const { monitoring } = useResources();
  const [report, choose] = useState(options[0]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const active = useRef<AbortController | null>(null);
  const path = pathFor('exports', query);
  useEffect(() => {
    setBusy(false);
    setError(undefined);
    return () => active.current?.abort();
  }, [path]);
  async function download() {
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    setError(undefined);
    try {
      const response = (await monitoring(path, controller.signal, { report })) as Responses['exports'];
      if (controller.signal.aborted) return;
      if (typeof response?.csv !== 'string') throw Error(t('noCsv'));
      const a = document.createElement('a');
      a.href = URL.createObjectURL(new Blob([response.csv], { type: 'text/csv;charset=utf-8' }));
      a.download = (response.fileName || report).replace(/[^\p{L}\d_.-]/gu, '_').replace(/\.csv$/i, '') + '.csv';
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    } catch (e) {
      if (controller.signal.aborted) return;
      if (e instanceof ApiError && e.problem.status === 403) deny?.(e);
      setError(e);
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return (
    <div className="ds-actions">
      {options.length > 1 && (
        <label className="mon-export">
          {t('exportReport')}
          <select
            disabled={busy}
            value={report}
            onChange={(e) => choose(e.target.value as Report)}
          >
            {options.map((key) => (
              <option key={key} value={key}>
                {reports[key]}
              </option>
            ))}
          </select>
        </label>
      )}
      <button disabled={busy} onClick={download}>
        {busy ? t('exporting') : t('exportCsv')}
      </button>
      {error !== undefined && <ErrorNotice error={error} retry={download} />}
    </div>
  );
}

export const times = t.group('time.');
export function Applied({ meta: m }: { meta: Meta }) {
  const names = useContext(NamesContext);
  return (
    <p>
      {m.scope.projectId ? names.project(m.scope.projectId) : m.scope.workspaceId ? t('workspaceProjects') : t('allWorkspaces')} · {period(m.window, m.timezone)} {m.timezone} ·{' '}
      {t('unitByTime', { unit: m.unit === 'attempt' ? t('attempt') : t('task'), time: times[m.timeBasis] ?? m.timeBasis })}
    </p>
  );
}
