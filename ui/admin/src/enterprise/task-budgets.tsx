import { useCallback, useState } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError, json } from '../api';
import type { AdminRequest } from '../api';
import { field, identifier, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from '../components';
import { useUnsavedChanges } from '../unsaved-changes';
import { utcBoundary } from './overview-links';
import { useAccessRecovery } from './scoped-client';

const subjects = { workspace: 'Workspace', key: '來源 Key 譜系', parent: '母案共用池', child: '子案' };
const modes = { none: '未設定', hard: '硬上限', shadow: '僅警示' };
const alerts = {
  normal: ['正常', 'success'],
  hard_limit_reached: ['已達硬上限', 'danger'],
  shadow_limit_reached: ['已達上限，僅警示', 'active'],
  unpriced: ['缺少費率或幣別不符', 'danger'],
} as const;

type Target = { scope: keyof typeof subjects; subject_id: string; period: 'day' | 'month'; currency: string };
type Query = Target & { at?: string };
type Report = Target & {
  from: string; before: string; mode: keyof typeof modes; state: keyof typeof alerts;
  version: number; limit_minor: string; settled_minor: string; reserved_minor: string;
};
type Draft = { mode: 'hard' | 'shadow'; limit_minor: string; reason: string };

export function taskBudgetAPI(request: AdminRequest, workspace: string) {
  const path = `/workspaces/${encodeURIComponent(workspace)}/task-budgets`;
  async function checked(target: Target, response: Promise<Report>) {
    const report = await response;
    if (!report || report.scope !== target.scope || report.subject_id !== target.subject_id ||
        report.period !== target.period || report.currency !== target.currency ||
        !Object.hasOwn(modes, report.mode) || !Object.hasOwn(alerts, report.state) ||
        !Number.isSafeInteger(report.version) || report.version < 0 ||
        typeof report.from !== 'string' || typeof report.before !== 'string' ||
        ![report.limit_minor, report.settled_minor, report.reserved_minor].every(value =>
          typeof value === 'string' && /^[0-9]+$/.test(value))) {
      throw new AdminError(502);
    }
    return report;
  }
  return {
    read: (query: Query, signal: AbortSignal) =>
      checked(query, request<Report>(`${path}?${new URLSearchParams(query)}`, { signal })),
    save: (target: Target, draft: Draft, version: number) =>
      checked(target, request<Report>(path, json('PUT', { ...target, ...draft, expected_version: version }))),
  };
}

export function TaskSummary({ report }: { report: Report }) {
  const [label, tone] = alerts[report.state];
  const settled = BigInt(report.settled_minor);
  const reserved = BigInt(report.reserved_minor);
  const exposure = settled + reserved;
  const limit = BigInt(report.limit_minor);
  const amount = (value: bigint) => value.toLocaleString('zh-TW');
  return <Panel title={`任務成功費彙總（${report.currency}）`} actions={<StatusBadge tone={tone}>{label}</StatusBadge>}>
    <div className="ag-stack" aria-live="polite">
      <p className="project-page-id">{subjects[report.scope]} · <code>{report.subject_id}</code></p>
      <p>{utcBoundary(report.from)} 至 {utcBoundary(report.before)}（UTC，不含結束日） · {modes[report.mode]} · 版本 {report.version}</p>
      <div className="admin-numeric project-page-id">
        <div>已結算<strong className="admin-subline">{amount(settled)}</strong></div>
        <div>未結預留<strong className="admin-subline">{amount(reserved)}</strong></div>
        <div>合計占用<strong className="admin-subline">{amount(exposure)}</strong></div>
        <div>預算上限<strong className="admin-subline">{report.mode === 'none' ? '未設定' : amount(limit)}</strong></div>
        {report.mode !== 'none' && report.state !== 'unpriced' && <div>{limit < exposure ? '超出額度' : '剩餘額度'}
          <strong className="admin-subline">{amount(limit < exposure ? exposure - limit : limit - exposure)}</strong></div>}
      </div>
      {report.state === 'unpriced' && <p role="alert">部分任務無法計價，金額僅含已知費用。</p>}
    </div>
  </Panel>;
}

export function TaskBudgets({ request, workspace, canWrite, onAccessLost }: {
  request: AdminRequest; workspace: string; canWrite: boolean; onAccessLost: () => void;
}) {
  const [scope, setScope] = useState<Target['scope']>('workspace');
  const [currency, setCurrency] = useState('TWD');
  const [query, setQuery] = useState<Query | undefined>({ scope, subject_id: workspace, period: 'month', currency });
  const [draft, setDraft] = useState<Draft>();
  const [saved, setSaved] = useState(false);
  const action = useAdminAction();
  const read = useCallback((signal: AbortSignal) => taskBudgetAPI(request, workspace).read(query!, signal), [request, workspace, query]);
  const result = useAdminRead(read, undefined, Boolean(query));
  const failure = result.failure ?? action.failure;
  const denied = useAccessRecovery(failure, onAccessLost) || (failure instanceof AdminError && failure.status === 401);
  useUnsavedChanges(Boolean(draft && !denied));
  if (denied) return null;
  const report = result.data;
  const conflict = action.failure instanceof AdminError && action.failure.status === 409;
  const locked = Boolean(draft || action.busy);
  return <>
    <Panel title="固定 Agent 任務成功費">
      <div className="ag-stack">
        <p className="ag-hint">依任務接受時間歸入 UTC 週期。金額以 {currency || '所選幣別'} 的最小貨幣單位顯示，不換匯，與模型預算及遠端計量分開。</p>
        <form className="admin-filter-bar enterprise-filters" onChange={() => {
          setQuery(undefined);
          setSaved(false);
          action.reset();
        }} onSubmit={event => {
          event.preventDefault();
          const data = new FormData(event.currentTarget);
          const date = field(data, 'at');
          setQuery({ scope, subject_id: scope === 'workspace' ? workspace : field(data, 'subject_id'),
            period: field(data, 'period') === 'day' ? 'day' : 'month', currency,
            ...(date ? { at: date + 'T00:00:00Z' } : {}) });
          setSaved(false);
        }}>
          <Field label="預算範圍">{control => <select {...control} name="scope" disabled={locked} value={scope}
            onChange={event => setScope(event.currentTarget.value as Target['scope'])}>
            <option value="workspace">Workspace</option><option value="key">來源 Key 譜系</option>
            {canWrite && <option value="parent">母案共用池</option>}<option value="child">子案</option>
          </select>}</Field>
          {scope !== 'workspace' && <TextField key={scope} label={scope === 'parent' ? '母案 ID' : subjects[scope] + ' ID'}
            name="subject_id" required disabled={locked} autoComplete="off" {...identifier} />}
          <Field label="週期（UTC）">{control => <select {...control} name="period" disabled={locked} defaultValue="month">
            <option value="month">每月</option><option value="day">每日</option>
          </select>}</Field>
          <TextField label="幣別（三碼大寫）" name="currency" required pattern="[A-Z]{3}" maxLength={3}
            disabled={locked} value={currency} onChange={event => setCurrency(event.currentTarget.value.toUpperCase())} />
          <TextField label="指定日期（留空查當期）" name="at" type="date" disabled={locked} />
          <Button type="submit" disabled={locked || result.loading}>查詢預算</Button>
        </form>
        <p className="ag-hint">歷史查詢依指定週期內接受的任務統計用量，並以現行預算門檻比對。</p>
        {scope === 'parent' && <p className="ag-hint">含母案自身與跨 Workspace 子案。各層為同一筆費用的不同檢視，請勿加總。</p>}
        {scope === 'child' && <p className="ag-hint">僅計入此 Workspace 持有子案期間接受的任務。</p>}
        {scope === 'key' && <p className="ag-hint">請輸入來源 Key 譜系 ID，請勿輸入密鑰。</p>}
        <ReadFeedback resource={result} label="任務成功費預算" />
      </div>
    </Panel>
    {report && !result.error && !result.loading && <TaskSummary report={report} />}
    {query && !query.at && report && canWrite && <Panel title="設定當期預算">
      <div className="ag-stack">
        <p className="ag-hint">硬上限會阻擋超額或無法計價的任務。僅警示模式不阻擋送件。</p>
        {saved && <p role="status">已儲存預算，版本 {report.version}。</p>}
        {action.error && <Notice message={conflict ? '預算版本已變更，已保留草稿。請核對最新上限與模式後再儲存。' : action.error} />}
        {!draft ? <Button disabled={result.loading || Boolean(result.error)} onClick={() => {
          setSaved(false);
          setDraft({ mode: report.mode === 'hard' ? 'hard' : 'shadow', limit_minor: report.mode === 'none' ? '' : report.limit_minor, reason: '' });
        }}>編輯預算</Button> :
          <form className="ag-stack" onSubmit={event => {
            event.preventDefault();
            if (result.loading || result.error || !draft.reason.trim()) return;
            void action.run(async () => {
              try {
                result.replace(await taskBudgetAPI(request, workspace).save(query, { ...draft, reason: draft.reason.trim() }, report.version));
                setDraft(undefined);
                setSaved(true);
              } catch (error) {
                if (error instanceof AdminError && error.status === 409) result.reload();
                throw error;
              }
            });
          }}>
            <div className="admin-filter-bar enterprise-filters">
              <Field label="超額處理">{control => <select {...control} name="mode" disabled={action.busy} value={draft.mode}
                onChange={event => setDraft({ ...draft, mode: event.currentTarget.value === 'hard' ? 'hard' : 'shadow' })}>
                <option value="shadow">僅警示</option><option value="hard">硬上限</option>
              </select>}</Field>
              <TextField label={`上限（${report.currency} 最小貨幣單位）`} required name="limit_minor" inputMode="numeric" pattern="[0-9]+"
                disabled={action.busy} value={draft.limit_minor} onChange={event => setDraft({ ...draft, limit_minor: event.currentTarget.value })} />
              <TextField label="異動原因（最多 256 字）" maxLength={256} required name="reason" pattern=".*\S.*" disabled={action.busy}
                value={draft.reason} onChange={event => setDraft({ ...draft, reason: event.currentTarget.value })} />
            </div>
            <div className="admin-filter-bar">
              <Button type="submit" disabled={action.busy || result.loading || Boolean(result.error)}>儲存預算</Button>
              <Button type="button" disabled={action.busy} onClick={() => { setDraft(undefined); action.reset(); }}>取消編輯</Button>
            </div>
          </form>}
      </div>
    </Panel>}
  </>;
}
