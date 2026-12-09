import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, StatusBadge } from '@agent-gateway/ui';
import { DateTime, ReadFeedback, useAdminRead } from '../components';
import { money } from './costs';
import type { EvaluationAccounting, EvaluationMoney, EvaluationRun, EvaluationSide, ScopedEvaluationAPI } from './evaluation-api';

const statuses = { queued: '已排入試跑', running: '試跑中', completed: '試跑完成', interrupted: '試跑中斷' } as const;
const outcomes = { passed: '通過', failed: '未通過', skipped: '略過', error: '執行錯誤' } as const;
const reasons: Record<string, string> = {
  expectation_matched: '輸出符合預期',
  expectation_mismatch: '輸出未符合預期',
  interrupted: '執行已中斷',
  model_or_policy_changed: '模型綁定或 Workspace 政策已變更',
  input_limit: '超過核准的模型輸入上限',
  provider_failed: '模型請求失敗',
  provider_unknown: '模型請求結果未知',
  provider_not_sent: '模型請求未送達',
  invalid_completion: '模型回應格式不符',
  reported_token_limit_exceeded: '供應商回報用量超過核准上限',
  request_allowance_exhausted: '已用完此版本的模型請求額度',
};

export function evaluationVersionLabel(reference: Pick<EvaluationRun, 'baseline'>['baseline'] |
  { revision: number } | { draft_id: string; draft_version: number }) {
  return 'revision' in reference ? `發布版 ${reference.revision}` : `草稿 ${reference.draft_id} · 第 ${reference.draft_version} 版`;
}

export function EvaluationCosts({ values, ceiling }: { values: EvaluationMoney[]; ceiling?: boolean }) {
  return <>{values.map(value => <span key={value.currency} className="evaluation-amount">
    {money(value.amount_micros, value.currency, true)}
    {ceiling ? <small>（向上取整為 {BigInt(value.amount_minor).toLocaleString('zh-TW')} 最小貨幣單位）</small> : null}
  </span>)}</>;
}

export function EvaluationHistory({ api, selected, onSelect }: {
  api: ScopedEvaluationAPI; selected: string; onSelect: (id: string) => void;
}) {
  const [pages, setPages] = useState<string[]>([]);
  const before = pages.at(-1);
  const load = useCallback((signal: AbortSignal) => api.runs(signal, before), [api, before]);
  const history = useAdminRead(load);

  return <section className="evaluation-section ag-stack">
    <div className="evaluation-heading">
      <h4>試跑紀錄</h4>
      <Button compact disabled={history.loading} onClick={history.reload}>重新載入紀錄</Button>
    </div>
    <ReadFeedback resource={history} label="試跑紀錄" />
    {history.data?.runs.length ? <ul className="enterprise-events">
      {history.data.runs.map(run => <li key={run.run_id} className="evaluation-history-item">
        <div><DateTime value={run.created_at} /><span className="admin-subline"><code>{run.run_id}</code></span></div>
        <Button compact aria-pressed={run.run_id === selected} aria-label={`查看試跑 ${run.run_id}`}
          onClick={() => onSelect(run.run_id)}>查看試跑</Button>
      </li>)}
    </ul> : history.data ? <p className="ag-hint">這個範圍還沒有試跑紀錄。</p> : null}
    {before || history.data?.next_before_run_id ? <div className="ag-actions">
      {before ? <Button compact onClick={() => setPages(list => list.slice(0, -1))}>上一頁紀錄</Button> : null}
      {history.data?.next_before_run_id ? <Button compact onClick={() => setPages(list => [...list, history.data!.next_before_run_id!])}>
        較早紀錄
      </Button> : null}
    </div> : null}
    {selected ? <EvaluationRunDetail key={selected} api={api} id={selected} /> : null}
  </section>;
}

function EvaluationRunDetail({ api, id }: { api: ScopedEvaluationAPI; id: string }) {
  const [completed, setCompleted] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const load = useCallback((signal: AbortSignal) => api.run(id, signal), [api, id]);
  const read = useAdminRead(load, completed ? undefined : 2000);
  const run = read.data;
  useEffect(() => { if (run?.finished_at) setCompleted(true); }, [run?.finished_at]);
  useEffect(() => { heading.current?.focus(); }, []);
  const impact = run?.estimated_impact;

  return <div className="evaluation-detail ag-stack">
    <h5 ref={heading} tabIndex={-1}>試跑結果</h5>
    <ReadFeedback resource={read} label="試跑結果" />
    <div role="status">{run ? <strong>{statuses[run.status]}</strong> : null}</div>
    {run ? <>
      <dl className="enterprise-values evaluation-values">
        <div><dt>試跑 ID</dt><dd><code>{run.run_id}</code></dd></div>
        <div><dt>送出者</dt><dd><code>{run.requested_by}</code></dd></div>
        <div><dt>費用歸屬</dt><dd><code>{run.target.project_id}/{run.target.workspace_id}</code></dd></div>
        <div><dt>測試集與政策</dt><dd>測試集第 {run.suite_revision} 版 · 政策第 {run.policy_version} 版</dd></div>
        <div><dt>發布目標</dt><dd>{run.workbench_target.type === 'group' ? 'Group' : 'Agent'} <code>{run.workbench_target.id}</code></dd></div>
        <div><dt>基準與模型</dt><dd>{evaluationVersionLabel(run.baseline)} · {run.baseline.provider_id}／{run.baseline.model_id} 第 {run.baseline.model_version} 版</dd></div>
        <div><dt>比較與模型</dt><dd>{evaluationVersionLabel(run.candidate)} · {run.candidate.provider_id}／{run.candidate.model_id} 第 {run.candidate.model_version} 版</dd></div>
        <div><dt>內容保留至</dt><dd><DateTime value={run.expires_at} /></dd></div>
      </dl>
      {run.content_expired ? <p className="ag-hint">試跑內容已到期。仍可查閱判定與費用紀錄。</p> : null}
      {run.costs ? <div>
        <h5>試跑模型用量與費用</h5>
        <ul className="enterprise-events">{run.costs.map(charge => <li key={charge.currency}>
          <strong>{charge.currency}</strong> · <Accounting value={charge} />
        </li>)}</ul>
      </div> : null}
      {impact ? <div>
        <h5>案例影響估計</h5>
        <p>{impact.comparable_cases
          ? <>有 {impact.comparable_cases} 個案例可比較，改善 {impact.improved_cases}、退步 {impact.regressed_cases}、持平 {impact.unchanged_cases}。</>
          : '目前沒有兩版都完成判定的案例，影響未知。'}
          {impact.missing_cases ? <> {impact.missing_cases} 個案例缺少完整判定。</> : null}</p>
        <p className="ag-hint">依兩版在相同案例的通過狀態計算 · <DateTime value={impact.computed_at} /></p>
      </div> : null}
      {run.cases ? <ul className="enterprise-events agent-lifecycle-cases">{run.cases.map(test => <li key={test.case_id}>
        <h5>{test.title ?? test.case_id}</h5>
        {test.expected ? <p className="ag-hint">預期{test.match === 'equals' ? '完全符合' : '包含'}「{test.expected}」</p> : null}
        <dl className="evaluation-case-comparison enterprise-values">
          <div><dt>基準版本</dt><dd><CaseSide value={test.baseline} /></dd></div>
          <div><dt>比較版本</dt><dd><CaseSide value={test.candidate} /></dd></div>
        </dl>
      </li>)}</ul> : null}
    </> : null}
  </div>;
}

function CaseSide({ value }: { value: EvaluationSide }) {
  return <>
    <StatusBadge tone={value.outcome === 'passed' ? 'success' : value.outcome === 'skipped' ? 'neutral' : 'danger'}>
      {outcomes[value.outcome]}
    </StatusBadge>
    <p>{reasons[value.reason_code] ?? value.reason_code}</p>
    {value.summary ? <p className="evaluation-output">{value.summary}</p> : null}
    <p className="ag-hint"><Accounting value={value.accounting} /></p>
  </>;
}

function Accounting({ value }: { value: EvaluationAccounting }) {
  const count = (n: string | null) => n === null ? '未知' : BigInt(n).toLocaleString('zh-TW');
  return <>
    {value.calls} 次請求 · 輸入 {count(value.input_tokens)}／輸出 {count(value.output_tokens)} tokens · 費用估計
    {value.estimated_cost ? <> {money(value.estimated_cost.amount_micros, value.estimated_cost.currency, true)}</> : '未知'}
    {value.unknown_calls ? `（${value.unknown_calls} 次用量待確認）` : ''}
    {value.known_cost && value.pending_cost_ceiling ? <>
      <br />已知小計 {money(value.known_cost.amount_micros, value.known_cost.currency, true)}
      { ' · 待對帳上限 ' }{money(value.pending_cost_ceiling.amount_micros, value.pending_cost_ceiling.currency, true)}
    </> : null}
  </>;
}
