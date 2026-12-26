import { type ReactNode, useContext, useEffect, useRef, useState } from 'react';
import { ErrorNotice, SkeletonRows } from '../components/feedback';
import { useResources } from '../resources';
import { ApiError } from '../api';
import { AccessDenied, pathFor } from './adapter';
import { clock, period } from './format';
import type { Meta, Query, Responses } from './types';

export function ReportScope({ children }: { children: ReactNode }) {
  const [error, deny] = useState<ApiError>();
  return error ? (
    <ErrorNotice error={error} retry={() => deny(undefined)} />
  ) : (
    <AccessDenied value={deny}>{children}</AccessDenied>
  );
}

export function Status({ result }: { result: { data?: { meta: Meta }; error?: unknown; retry: () => void } }) {
  const m = result.data?.meta;
  return (
    <>
      {result.error !== undefined ? (
        <ErrorNotice error={result.error} retry={result.retry} />
      ) : (
        !m && <SkeletonRows rows={2} />
      )}
      {m && (
        <small className="faint">
          {m.missingReason && <>資料不完整 · {m.missingReason} · </>}最後更新 {clock(m.timezone)(m.updatedAt)} {m.timezone}
        </small>
      )}
    </>
  );
}
export const reports = {
  agents: 'Agent 效能',
  projects: '專案使用',
  series: '時間序列',
  tasks: '任務歷程',
  failureReasons: '失敗原因',
};
export function Export({ query, options }: { query: Query; options: (keyof typeof reports)[] }) {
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
      if (typeof response?.csv !== 'string') throw Error('未收到 CSV 檔案。');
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
    <div className="mon-line">
      {options.length > 1 && (
        <select
          aria-label="匯出報表"
          disabled={busy}
          value={report}
          onChange={(e) => choose(e.target.value as keyof typeof reports)}
        >
          {options.map((key) => (
            <option key={key} value={key}>
              {reports[key]}
            </option>
          ))}
        </select>
      )}
      <button disabled={busy} onClick={download}>
        {busy ? '匯出中…' : '匯出 CSV'}
      </button>
      {error !== undefined && <ErrorNotice error={error} retry={download} />}
    </div>
  );
}

export const times: Query = { acceptedAt: '受理', completedAt: '完成', dispatchedAt: '派工', endedAt: '嘗試結束' };
export function Applied({ meta: m }: { meta: Meta }) {
  return (
    <p>
      {m.scope.workspaceId || '全平台'} / {m.scope.projectId || '授權專案'} · {period(m.window, m.timezone)} {m.timezone} ·{' '}
      {m.unit === 'attempt' ? '嘗試' : '任務'} · 依{times[m.timeBasis] ?? m.timeBasis}時間
    </p>
  );
}
