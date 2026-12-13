import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { DetailHeader } from '../workbench/workbench-shell';
import { AdminError } from '../api';
import { AdminForm, DateTime, Panel, ReadFeedback, TextAreaField, TextField, useAdminAction, useAdminRead } from '../components';
import { adminHref, agentSelectionHref } from '../routes';
import type { AdminSession } from '../api';
import type { EvaluationAPI, EvaluationCase, EvaluationQuote, EvaluationScope, EvaluationSuite, ScopedEvaluationAPI } from './evaluation-api';
import { EvaluationHistory, EvaluationCosts, evaluationVersionLabel } from './evaluation-results';
import type { Governance, ReleaseTarget } from './model';
import type { PublicationSettings } from '../workbench/workbench-api';
import { workbenchAction } from '../workbench/workbench-auth';
import './agent-evaluation.css';

const canRead = (session: AdminSession) => session.actor.kind === 'human' &&
  workbenchAction(session, 'platform.policy.write');

const scopeKey = (scope: EvaluationScope) => `${scope.project_id}/${scope.workspace_id}`;
const scopeLabel = (scope: EvaluationScope) => `${scope.project_name} / ${scope.workspace_name}（${scopeKey(scope)}）`;
const denied = (failure: unknown) => failure instanceof AdminError && [401, 403, 404].includes(failure.status);
const matchLabel = { contains: '包含指定文字', equals: '完全符合指定文字' } as const;

export function CompanyEvaluationEntry({ agent, session }: { agent: string; session: AdminSession }) {
  return canRead(session)
    ? <div><a className="button secondary" href={adminHref('company-agents', { id: agent, detail: 'evaluation' })}>開啟版本試跑</a></div>
    : <p className="ag-hint">試跑結果需由具名且有試跑讀取權限的平台管理者檢視。</p>;
}

export function CompanyEvaluation({ agent, api, governance, session }: {
  agent: string; api?: EvaluationAPI; governance: Governance<PublicationSettings>; session: AdminSession;
}) {
  return <div className="evaluation-page ag-stack">
    <DetailHeader title="Agent 版本試跑" id={agent} idLabel="Agent ID"
      backHref={agentSelectionHref(agent)} backLabel="返回 Agent 設定" />
    <Panel title="測試案例與版本比較">
      {!canRead(session) ? <p className="ag-hint">試跑結果需由具名且有試跑讀取權限的平台管理者檢視。</p>
        : api ? <AvailableEvaluation key={agent} agent={agent} api={api} governance={governance} />
        : <p className="ag-hint">尚未提供正式試跑。</p>}
    </Panel>
  </div>;
}

function AvailableEvaluation({ agent, api, governance }: { agent: string; api: EvaluationAPI; governance: Governance<PublicationSettings> }) {
  const load = useCallback((signal: AbortSignal) => api.options(agent, signal), [agent, api]);
  const options = useAdminRead(load);
  const [selection, setSelection] = useState('');
  const scopes = options.data?.scopes ?? [];
  const scope = scopes.find(item => scopeKey(item) === selection) ?? (scopes.length === 1 ? scopes[0] : undefined);

  if (options.failure instanceof AdminError && options.failure.status === 404 || options.data?.enabled === false) {
    return <p className="ag-hint">此 Gateway 尚未開放正式試跑。</p>;
  }
  return <div className="ag-stack">
    <ReadFeedback resource={options} label="試跑範圍" />
    {options.data ? scopes.length === 0 ? <p>目前沒有可讀取的隔離 Workspace。</p> : <>
      <Field label="隔離 Workspace">{control => <select {...control} value={scope ? scopeKey(scope) : ''}
        onChange={event => setSelection(event.currentTarget.value)}>
        <option value="" disabled>選擇隔離 Workspace</option>
        {scopes.map(item => <option key={scopeKey(item)} value={scopeKey(item)}>{scopeLabel(item)}</option>)}
      </select>}</Field>
      {scope ? <CompanyScopedEvaluation key={scopeKey(scope)} agent={agent} client={api} governance={governance}
        scope={scope} onScopeChanged={options.reload} /> : null}
    </> : null}
  </div>;
}

function CompanyScopedEvaluation({ agent, client, governance, scope, onScopeChanged }: {
  agent: string; client: EvaluationAPI; governance: Governance<PublicationSettings>; scope: EvaluationScope; onScopeChanged: () => void;
}) {
  const [api] = useState(() => client.forScope(agent, scope));
  const [target] = useState(() => ({ workspace_id: scope.workspace_id, project_id: scope.project_id, agent_id: '' }));
  return <ScopedEvaluation api={api} governance={governance} target={target} scope={scope} onScopeChanged={onScopeChanged} />;
}

export function ScopedEvaluation<Settings>({ api, governance, target, scope, onScopeChanged, runId, onRunSelect }: {
  api: ScopedEvaluationAPI; governance: Governance<Settings>; target: ReleaseTarget; scope: EvaluationScope;
  onScopeChanged?: () => void; runId?: string; onRunSelect?: (run: string) => void;
}) {
  const suite = useAdminRead(api.suite);
  const [editing, setEditing] = useState(false);
  const [run, setRun] = useState('');
  const [historyGeneration, setHistoryGeneration] = useState(0);

  if (denied(suite.failure)) {
    return <Notice message="目前無法存取此試跑範圍。" retry={() => { onScopeChanged?.(); suite.reload(); }} retryLabel="更新授權範圍" />;
  }
  const selectRun = onRunSelect ?? setRun;
  return <div className="evaluation-workspace ag-stack">
    <ReadFeedback resource={suite} label="測試案例" />
    {suite.data ? <>
      <section className="evaluation-section ag-stack">
        <div className="evaluation-heading">
          <h4>測試案例</h4>
          {scope.can_run && !editing ? <Button compact onClick={() => setEditing(true)}>
            {suite.data.suite_revision ? '編輯案例' : '建立案例'}
          </Button> : null}
        </div>
        {suite.data.suite_revision ? <p className="ag-hint" role="status">
          已儲存測試集第 {suite.data.suite_revision} 版 · {suite.data.cases.length} 個案例
          {suite.data.saved_at ? <> · <DateTime value={suite.data.saved_at} /></> : null}
        </p> : <p className="ag-hint">這個範圍還沒有已儲存的案例。</p>}
        {editing && scope.can_run ? <CaseEditor suite={suite.data} onCancel={() => setEditing(false)}
          onSave={async cases => { suite.replace(await api.save(suite.data!, cases)); setEditing(false); }} />
          : suite.data.cases.length ? <ul className="enterprise-events">{suite.data.cases.map(test => <li key={test.case_id}>
            <details className="admin-details">
              <summary>{test.title}</summary>
              <p>{matchLabel[test.match]} · {test.expected}</p>
              <pre className="evaluation-output">{JSON.stringify(test.input, null, 2)}</pre>
              {test.tool_fixtures?.length ? <p className="ag-hint">工具替身 · {test.tool_fixtures.map(tool => tool.id).join('、')}</p> : null}
            </details>
          </li>)}</ul> : null}
      </section>
      {scope.can_run && suite.data.cases.length > 0 ? <EvaluationLaunch key={suite.data.suite_revision}
        target={target} api={api} governance={governance} suite={suite.data} scope={scope}
        onRun={id => { selectRun(id); setHistoryGeneration(value => value + 1); }} /> : null}
      {!scope.can_run ? <p className="ag-hint">目前僅能查閱此範圍的案例與試跑紀錄。</p> : null}
    </> : null}
    <EvaluationHistory key={historyGeneration} api={api} selected={runId ?? run} onSelect={selectRun} />
  </div>;
}

function CaseEditor({ suite, onSave, onCancel }: {
  suite: EvaluationSuite; onSave: (cases: EvaluationCase[]) => Promise<void>; onCancel: () => void;
}) {
  const [items, setItems] = useState<{ id: string; test?: EvaluationCase }[]>(() => suite.cases.length
    ? suite.cases.map(test => ({ id: test.case_id, test })) : [{ id: crypto.randomUUID(), test: undefined }]);
  return <AdminForm title="編輯測試案例" submit="儲存案例版本" onCancel={onCancel} onSave={async data => {
    const cases = items.map(({ id }) => {
      const value = (name: string) => String(data.get(`${name}-${id}`) ?? '');
      let input: EvaluationCase['input'];
      let tools: EvaluationCase['tool_fixtures'];
      try {
        input = JSON.parse(value('input'));
        tools = value('tools').trim() ? JSON.parse(value('tools')) : undefined;
      } catch {
        throw new AdminError(400, 'evaluation_case_json');
      }
      if (!input || typeof input !== 'object' || Array.isArray(input) || tools !== undefined && !Array.isArray(tools)) {
        throw new AdminError(400, 'evaluation_case_json');
      }
      return { case_id: id, title: value('title'), input, input_kind: value('source') as EvaluationCase['input_kind'],
        match: value('match') as EvaluationCase['match'], expected: value('expected'), tool_fixtures: tools };
    });
    await onSave(cases);
  }}>
    <p className="ag-hint">使用合成資料或經核准的去識別化資料。模型供應商會收到案例輸入與試跑使用的工具替身回覆。</p>
    {items.map(({ id, test }, index) => <fieldset key={id} className="evaluation-case-editor ag-stack">
      <legend>案例 {index + 1}</legend>
      <TextField label="案例名稱" name={`title-${id}`} maxLength={256} defaultValue={test?.title} required />
      <Field label="資料來源" required>{control => <select {...control} name={`source-${id}`} defaultValue={test?.input_kind ?? ''}>
        <option value="" disabled>選擇資料來源</option>
        <option value="synthetic">合成資料</option><option value="approved_deidentified">已核准去識別化資料</option>
      </select>}</Field>
      <TextAreaField label="案例輸入（JSON）" name={`input-${id}`} required rows={3} maxLength={16384}
        placeholder='{"text":"測試內容"}' defaultValue={test ? JSON.stringify(test.input, null, 2) : undefined} />
      <Field label="通過條件" required>{control => <select {...control} name={`match-${id}`} defaultValue={test?.match ?? 'contains'}>
        <option value="contains">{matchLabel.contains}</option><option value="equals">{matchLabel.equals}</option>
      </select>}</Field>
      <TextAreaField label="預期文字" name={`expected-${id}`} rows={2} required maxLength={2048} defaultValue={test?.expected} />
      <details className="admin-details">
        <summary>工具替身 JSON</summary>
        <TextAreaField label="工具替身（選填）" name={`tools-${id}`} rows={4}
          hint="陣列內每個替身提供 id、name、description、parameters 及固定 response。兩版有工具時，每個案例都需提供替身。"
          defaultValue={test?.tool_fixtures?.length ? JSON.stringify(test.tool_fixtures, null, 2) : undefined} />
      </details>
      <div><Button compact aria-label={`移除案例 ${index + 1}`}
        onClick={() => setItems(list => list.filter(item => item.id !== id))}>移除案例</Button></div>
    </fieldset>)}
    <div><Button type="button" disabled={items.length >= 20}
      onClick={() => setItems(list => [...list, { id: crypto.randomUUID(), test: undefined }])}>新增案例</Button></div>
  </AdminForm>;
}

function EvaluationLaunch<Settings>({ target, api, governance, suite, scope, onRun }: {
  target: ReleaseTarget; api: ScopedEvaluationAPI; governance: Governance<Settings>; suite: EvaluationSuite;
  scope: EvaluationScope; onRun: (id: string) => void;
}) {
  const [quote, setQuote] = useState<EvaluationQuote>();
  const quoteHeading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (quote) quoteHeading.current?.focus(); }, [quote]);
  const load = useCallback(async (signal: AbortSignal) => {
    const [versions, drafts] = await Promise.all([governance.versions(target, signal), governance.drafts(target, signal)]);
    return { versions, drafts };
  }, [target, governance]);
  const releases = useAdminRead(load);
  const more = useAdminAction();
  const submit = useAdminAction();

  const published = (releases.data?.versions.revisions ?? []).flatMap(item => item.deleted || !item.settings
    ? [] : [{ key: `revision-${item.revision}`, ref: { revision: item.revision } }]);
  const candidates = [...(releases.data?.drafts.drafts ?? []).flatMap(item => item.state === 'published' || !item.settings
    ? [] : [{ key: item.draft_id, ref: { draft_id: item.draft_id, draft_version: item.draft_version } }]), ...published];
  const canCompare = candidates.length > 1;
  const defaultBaseline = published[0]?.key ?? candidates[0]?.key;
  const before = releases.data?.versions.next_before_revision;
  const beforeDraft = releases.data?.drafts.next_before_draft_id;

  return <section className="evaluation-section ag-stack">
    <h4>版本試跑</h4>
    <ReadFeedback resource={releases} label="可試跑版本" />
    {quote ? <div className="evaluation-quote ag-stack">
      <h5 ref={quoteHeading} tabIndex={-1}>確認試跑規格與費用</h5>
      <dl className="enterprise-values evaluation-values">
        <div><dt>發布目標</dt><dd>{quote.workbench_target.type === 'group' ? 'Group' : 'Agent'} <code>{quote.workbench_target.id}</code></dd></div>
        <div><dt>執行與費用歸屬</dt><dd>{scopeLabel(scope)}</dd></div>
        <div><dt>案例</dt><dd>第 {quote.suite_revision} 版 · {quote.case_count} 個，共 {quote.case_count * 2} 次案例執行</dd></div>
        <div><dt>基準</dt><dd>{evaluationVersionLabel(quote.baseline)} · {quote.baseline.provider_id}／{quote.baseline.model_id} 第 {quote.baseline.model_version} 版</dd></div>
        <div><dt>比較</dt><dd>{evaluationVersionLabel(quote.candidate)} · {quote.candidate.provider_id}／{quote.candidate.model_id} 第 {quote.candidate.model_version} 版</dd></div>
        <div><dt>首輪估計</dt><dd><EvaluationCosts values={quote.estimated_cost} /></dd></div>
        <div><dt>試跑費用上限</dt><dd><EvaluationCosts values={quote.cost_ceiling} ceiling /></dd></div>
      </dl>
      <p className="ag-hint">每版先估一次模型呼叫。上限依各版請求與 token 上限計算。試跑費用獨立歸帳，正式任務統計排除這筆執行。</p>
      <p className="ag-hint">預估有效至 <DateTime value={quote.expires_at} />。送出結果不明時，重送這筆預估可取回同一筆試跑。</p>
      {submit.error ? <Notice message={submit.error} /> : null}
      <div className="ag-actions">
        <Button variant="primary" disabled={submit.busy} onClick={() => { void submit.run(async () => {
          const result = await api.submit(quote);
          setQuote(undefined);
          onRun(result.run_id);
        }); }}>{submit.busy ? '送出中…' : '確認費用並送出試跑'}</Button>
        <Button disabled={submit.busy} onClick={() => setQuote(undefined)}>重新選擇版本</Button>
      </div>
    </div> : <>
      {releases.data && canCompare ? <AdminForm title="選擇版本" submit="預估試跑費用" onSave={async data => {
        const baseline = candidates.find(option => option.key === data.get('baseline'));
        const candidate = candidates.find(option => option.key === data.get('candidate'));
        if (!baseline || !candidate || baseline.key === candidate.key) throw new AdminError(400, 'evaluation_same_version');
        setQuote(await api.quote(suite.suite_revision, baseline.ref, candidate.ref));
      }}>
        <Field label="基準版本" required>{control => <select {...control} name="baseline" defaultValue={defaultBaseline}>
          {candidates.map(item => <option key={item.key} value={item.key}>{evaluationVersionLabel(item.ref)}</option>)}
        </select>}</Field>
        <Field label="比較版本" required>{control => <select {...control} name="candidate" defaultValue={candidates.find(item => item.key !== defaultBaseline)?.key}>
          {candidates.map(item => <option key={item.key} value={item.key}>{evaluationVersionLabel(item.ref)}</option>)}
        </select>}</Field>
      </AdminForm> : releases.data ? <p>請先準備兩個不同的發布版本或草稿。</p> : null}
      {more.error ? <Notice message={more.error} /> : null}
      {releases.data ? <div className="ag-actions">
        <Button compact disabled={releases.loading || more.busy} onClick={releases.reload}>更新版本選單</Button>
        {before || beforeDraft ? <Button compact disabled={releases.loading || more.busy} onClick={() => {
          const current = releases.data!;
          void more.run(async () => {
            const { signal } = new AbortController();
            const [versions, drafts] = await Promise.all([
              before ? governance.versions(target, signal, { before }) : undefined,
              beforeDraft ? governance.drafts(target, signal, { before: beforeDraft }) : undefined,
            ]);
            releases.replace({
              versions: versions ? { ...versions, revisions: [...current.versions.revisions, ...versions.revisions] } : current.versions,
              drafts: drafts ? { ...drafts, drafts: [...current.drafts.drafts, ...drafts.drafts] } : current.drafts,
            });
          });
        }}>載入較早版本與草稿</Button> : null}
      </div> : null}
    </>}
  </section>;
}
