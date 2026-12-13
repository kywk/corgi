import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminScope } from '../api';
import type { ResourceDraft } from '../agent-resources/agent-resources-api';
import { DateTime, Panel, ReadFeedback, field, useAdminAction, useAdminRead } from '../components';
import { RudyEntry, useRudyPageContext } from './rudy-context';
import { rudySandboxAPI, sandboxModelValue } from './rudy-sandbox-api';
import type { SandboxCase, SandboxPlanSettings, SandboxPreparation, SandboxRun, SandboxWorkspace } from './rudy-sandbox-api';
import { useResourceOperationKey } from '../agent-resources/agent-resource-editor';
import { RudyPlatformComparison, RudyResourceComparison } from './rudy-resource-evidence';
import type { PlatformEvidenceFocus } from './rudy-resource-evidence';
import { SandboxExternalTickets, SandboxExternalWriteConfirmation, SandboxTestSiteField, ticketCleanup } from './rudy-sandbox-tickets';
import './rudy-sandbox.css';

const statuses: Record<SandboxRun['status'], string> = {
  prepared: '待確認費用', queued: '等待 Worker 領件', running: '執行中', completed: '試跑完成',
  not_verified: '尚未驗證', expired: '已逾時',
};
const verdicts = { passed: '通過', failed: '失敗', not_verified: '尚未驗證' } as const;
const cleanup: Record<string, string> = {
  pending: '等待回收', released: '已回收', unconfirmed: '回收待確認', not_allocated: '未配置', not_applicable: '無外部測試資料',
};
const reasons: Record<string, string> = {
  worker_offline: 'Worker 目前離線。', worker_draining: 'Worker 正在停派。', worker_busy: 'Worker 正在忙碌。',
  worker_isolation_unapproved: 'Worker 缺少此範圍的隔離核准。', worker_scope_unavailable: 'Worker 不適用這個 Project 或 Workspace。',
  worker_capability_missing: 'Worker 尚未回報隔離試跑能力。', worker_did_not_claim: 'Worker 未在期限內領件。',
  no_eligible_node: '目前沒有符合此範圍與案例條件的線上隔離 Worker。',
  no_eligible_model: '目前沒有符合此範圍的已定價試跑模型。',
  worker_deadline: '執行時間已達上限。', preflight_expired: '預檢已過期。請重新預檢。',
  workspace_unavailable: 'Workspace 目前停用。', run_cost_cap_exceeded: '本次費用上限低於預留金額。',
  model_cost_budget_exhausted: 'Project 剩餘預算低於本次預留金額。', model_budget_exhausted: 'Project 剩餘模型請求數不足。',
  project_concurrency_exhausted: 'Project 已達並行上限。', cost_ceiling_overflow: '費率與請求數超出可預留範圍。',
  model_unavailable: '目前範圍無法使用這個模型。', priced_model_required: '此模型需要有效的費率與使用量上限。',
  project_hard_budget_required: 'Project 需要設定此幣別的硬上限。', sandbox_model_unsupported: '此模型的連線方式無法用於隔離試跑。',
  model_binding_changed: '模型繫結或費率已變更。請重新預檢。', project_budget_changed: 'Project 預算已變更。請重新預檢。',
  model_input_limit: '草稿、案例輸入或工具超過模型輸入上限。', required_fixture_missing: '每個案例都須設定草稿要求的工具。',
  draft_changed: '草稿有更新。請針對目前草稿重新預檢。', draft_unavailable: '這份草稿目前無法試跑。',
  evidence_plan_changed: '必要案例方案已變更。請重新預檢選取的案例。',
  draft_package_unsupported: '此試跑入口支援純文字草稿。', draft_load_unverified: '尚未取得 Worker 的掛載證據。',
  external_result_unverified: '真實測試站的結果尚未驗證。', request_allowance_exhausted: '此案例已用完模型請求數。',
  case_incomplete: '此案例缺少完整的模型回報。',
  sandbox_test_site_changed: '測試站授權、目的地或憑證已變更。請重新預檢。',
  worker_test_site_unsupported: 'Worker 尚未支援真實測試站。',
  external_ticket_rejected: '測試站拒絕建立工單。',
};
const assertionKinds: Record<string, string> = {
  output_equals: '輸出等於', output_contains: '輸出包含', fixture_called: '呼叫工具替身', external_result: '真實測試站結果',
};

const autoTarget = ':auto';

function money(currency: string, micros: string) {
  const value = BigInt(micros);
  const whole = (value / 1000000n).toLocaleString('zh-TW');
  const fraction = (value % 1000000n).toString().padStart(6, '0').replace(/0+$/, '');
  return `${currency} ${whole}${fraction ? `.${fraction}` : ''}`;
}

function costCap(text: string) {
  const [whole, fragment = ''] = text.split('.');
  return (BigInt(whole) * 1000000n + BigInt(fragment.padEnd(6, '0'))).toString();
}

export function RudySandbox({ request, scope, resource, active, draft, actorId, runId, href, releaseHref, reloadDraft, platformFocus }: {
  request: AdminRequest;
  scope: Required<AdminScope>;
  resource: string;
  active: boolean;
  draft?: ResourceDraft;
  actorId?: string;
  runId?: string;
  href: (run?: string) => string;
  releaseHref: string;
  reloadDraft: () => void;
  platformFocus?: PlatformEvidenceFocus;
}) {
  const api = useMemo(() => rudySandboxAPI(request, scope, resource), [request, scope, resource]);
  const history = useAdminRead(api.runs, 5000);
  const compare = useAdminRead(api.evidence, 4000, Boolean(actorId && !runId));
  const [editing, setEditing] = useState(false);
  const plan = compare.data?.plan;
  const draftAvailable = Boolean(draft && !draft.settings.package && draft.state !== 'rejected' &&
    compare.data?.draft_version === draft.draft_version);
  const showForm = Boolean(actorId && draft && !runId && (!plan || editing));
  const options = useAdminRead(api.options, undefined, showForm);
  const readRun = useCallback((signal: AbortSignal) => api.run(runId!, signal), [api, runId]);
  const selected = useAdminRead(readRun, 2000, Boolean(runId));
  const heading = useRef<HTMLHeadingElement>(null);
  const start = useAdminAction();
  const run = selected.data;
  const runWorkspace = run?.workspace_id;
  const source = useMemo(() => runId && runWorkspace ? { sandboxRunId: runId, scope: { project_id: scope.project_id, workspace_id: runWorkspace } } : undefined,
    [runId, scope.project_id, runWorkspace]);
  useRudyPageContext(source);
  const canStart = run?.status === 'prepared' && Boolean(actorId && actorId === run.requested_by &&
    (run.baseline_revision || draft?.draft_version === run.draft.draft_version));
  const confirmation = run && runId && canStart ? <form className="ag-stack" onSubmit={event => {
    event.preventDefault();
    const confirmed = new FormData(event.currentTarget).has('external-write');
    if (run.test_site && !confirmed) return;
    void start.run(async () => {
      const receipt = await api.start(runId, confirmed);
      selected.replace(receipt);
      selected.reload();
      history.reload();
    });
  }}>
    {start.error ? <Notice message={start.error} /> : null}
    {run.test_site ? <SandboxExternalWriteConfirmation /> : null}
    <div className="ag-actions"><Button type="submit" variant="primary" disabled={start.busy || Boolean(selected.failure)}>
      {start.busy ? '正在送出…' : '確認費用並開始試跑'}</Button></div>
  </form> : null;

  useEffect(() => { heading.current?.focus(); }, [runId]);

  return <div className="ag-stack rudy-sandbox">
    {runId ? <Panel heading="h3" headingRef={heading} title="試跑紀錄">
      <div className="ag-stack">
        <ReadFeedback resource={selected} label="試跑紀錄" />
        <p className="rudy-sandbox-status" role="status">
          {run ? <><StatusBadge tone={run.evidence === 'passed' ? 'success' : run.evidence === 'failed' ? 'danger' : 'neutral'}>
            {statuses[run.status]}
          </StatusBadge>{run.reason_code ? ` ${reasons[run.reason_code] ?? run.reason_code}` : ''}</> : null}
        </p>
        {source ? <div><RudyEntry label={run?.evidence === 'passed' ? '用 Rudy 交接試跑' : '用 Rudy 排錯與交接'} source={source} /></div> : null}
        {run ? <SandboxRunDetail run={run} confirmation={confirmation} external={<SandboxExternalTickets key={run.run_id} run={run}
          operate={actorId && !selected.failure ? async (operation, caseId) => {
            await api[operation](run.run_id, caseId);
            selected.reload();
          } : undefined} />} /> : null}
        <div><a className="resource-action-link" href={href()}>返回試跑與歷程</a></div>
      </div>
    </Panel> : <>
      <ReadFeedback resource={compare} label="試跑證據" />
      {compare.data && !compare.failure && !editing ? <RudyPlatformComparison comparison={compare.data}
        active={active} draftAvailable={draftAvailable} focus={platformFocus} href={href} releaseHref={releaseHref}
        prepare={api.prepareEvidence} /> : null}
      {compare.data && plan && !compare.failure && !editing ? <RudyResourceComparison
        key={`${plan.version}/${compare.data.draft_version}`} comparison={compare.data} workspace={scope.workspace_id} prepare={api.prepareEvidence}
        href={href} edit={draftAvailable ? () => setEditing(true) : undefined} releaseHref={releaseHref} /> : null}
      {showForm && draft ? <Panel heading="h3" title={editing ? '編輯發布必要案例' : `試跑草稿第 ${draft.draft_version} 版`} actions={
        <Button disabled={options.loading} onClick={options.reload}>重新整理選項</Button>
      }>
        <ReadFeedback resource={options} label="試跑選項" />
        {options.data && !options.failure ? <SandboxForm key={`${draft.draft_version}/${plan?.version ?? 0}`}
          scopes={options.data.workspaces} workspaceId={scope.workspace_id} draft={draft} initial={plan?.settings} cancel={editing ? () => setEditing(false) : undefined}
          savePlan={compare.data && !compare.failure ? async settings => {
            compare.replace(await api.savePlan(plan?.version ?? 0, settings));
            setEditing(false);
            reloadDraft();
          } : undefined}
          prepare={!editing ? async (body, key) => {
            const next = await api.prepare(body, key);
            history.reload();
            window.location.hash = href(next.run_id);
          } : undefined} /> : null}
      </Panel> : null}
      <Panel heading="h3" title="試跑歷程">
        <ReadFeedback resource={history} label="試跑歷程" />
        {history.data?.runs.length ? <ul className="rudy-sandbox-runs">
          {history.data.runs.map(item => <li key={item.run_id}>
            <a className="resource-action-link" href={href(item.run_id)}>{item.workspace_id} · {item.baseline_revision ?
              `發布 v${item.baseline_revision}` : `草稿第 ${item.draft.draft_version} 版`} · {item.target_worker_id || '未選出 Worker'}</a>
            <span>{statuses[item.status]} · <DateTime value={item.created_at} /></span>
          </li>)}
        </ul> : history.data ? <p className="ag-hint">目前沒有試跑紀錄。</p> : null}
      </Panel>
    </>}
  </div>;
}

function SandboxForm({ scopes, workspaceId, draft, initial, prepare, savePlan, cancel }: {
  scopes: SandboxWorkspace[];
  workspaceId: string;
  draft: ResourceDraft;
  initial?: SandboxPlanSettings;
  prepare?: (body: SandboxPreparation, key: string) => Promise<void>;
  savePlan?: (body: SandboxPlanSettings) => Promise<void>;
  cancel?: () => void;
}) {
  const [workspace, setWorkspace] = useState(initial ? workspaceId : '');
  const [worker, setWorker] = useState(initial?.worker_id ?? '');
  const [model, setModel] = useState(initial ? sandboxModelValue(initial) : '');
  const [siteId, setSiteId] = useState(initial?.test_site_id ?? '');
  const [caseIDs, setCaseIDs] = useState(() => initial?.cases.map(c => c.case_id) ?? ['case-1']);
  const nextID = useRef(2);
  const operationKey = useResourceOperationKey();
  const { busy, error, run } = useAdminAction();
  const scope = scopes.find(option => option.id === workspace);
  const site = scope?.test_sites?.find(option => option.id === siteId);
  const selectedWorker = scope?.workers.find(option => option.id === worker);
  const selectedModel = scope?.models.find(option => sandboxModelValue(option) === model);
  const currency = selectedModel?.currency;
  const validScope = Boolean(scope && (!siteId || site));
  const canPrepare = validScope && Boolean(selectedWorker || worker === autoTarget) && Boolean(selectedModel || model === autoTarget);
  const canSavePlan = validScope && Boolean(selectedWorker && selectedModel);
  const requiredTools = draft.settings.required_tools.join('、');

  if (draft.settings.package) return <p className="ag-hint">這份草稿含套件附件。此入口接受純文字 Harness 或 Skill 草稿。</p>;
  if (draft.state === 'rejected') return <p className="ag-hint">請修改並儲存已駁回的草稿，再執行試跑。</p>;
  return <form className="ag-stack" onSubmit={event => {
    event.preventDefault();
    const form = event.currentTarget;
    const submitter = (event.nativeEvent as SubmitEvent).submitter;
    const data = new FormData(form, submitter);
    const isPlan = field(data, 'intent') === 'plan' || !prepare;
    if (isPlan ? !canSavePlan || !savePlan : !canPrepare || !prepare) return;
    const cases: SandboxCase[] = [];
    for (const id of caseIDs) {
      const input = readCaseJSON(form, data, `input-${id}`, false);
      if (!input) return;
      const tools = readCaseJSON(form, data, `tools-${id}`, true);
      if (!tools) return;
      const extra = readCaseJSON(form, data, `assertions-${id}`, true);
      if (!extra) return;
      const createTicket = Boolean(site && data.has(`ticket-${id}`));
      const assertions = [{ kind: field(data, `match-${id}`), expected: field(data, `expected-${id}`) }, ...(extra as SandboxCase['assertions'])];
      if (createTicket && !assertions.some(item => item?.kind === 'external_result' && item.expected === 'tickets.create')) {
        assertions.push({ kind: 'external_result', expected: 'tickets.create' });
      }
      cases.push({ case_id: id, title: field(data, `title-${id}`), input,
        assertions, tool_fixtures: tools as unknown[], create_test_ticket: createTicket || undefined,
      });
    }
    if (site && !cases.some(test => test.create_test_ticket)) {
      const first = form.elements.namedItem(`ticket-${caseIDs[0]}`) as HTMLInputElement;
      first.setCustomValidity('請選擇至少一個要建立測試工單的案例。');
      first.reportValidity();
      first.setCustomValidity('');
      return;
    }
    const target = selectedModel ? { provider_id: selectedModel.provider_id, model_id: selectedModel.model_id } : undefined;
    const body = { worker_id: worker === autoTarget ? undefined : worker,
      draft_version: draft.draft_version, cost_cap_micros: costCap(field(data, 'cap')),
      model_requests_per_case: Number(field(data, 'rounds')), cases, test_site_id: site?.id,
    };
    if (isPlan && savePlan && target) {
      void run(() => savePlan({ ...body, ...target, worker_id: worker }));
    } else if (prepare) {
      const settings = target ? { ...body, ...target } : body;
      void run(() => prepare(settings, operationKey(settings)));
    }
  }}>
    <p className="ag-hint">請使用合成資料。工具預設使用案例內的固定回覆，費用由目前 Project 支付。</p>
    <fieldset className="admin-fields ag-stack" disabled={busy}>
      <div className="rudy-sandbox-grid">
        <Field label="Workspace" required>{control => <select {...control} name="workspace" value={workspace} onChange={event => {
          setWorkspace(event.currentTarget.value);
          setWorker('');
          setModel('');
          setSiteId('');
        }}>
          <option value="">選擇 Workspace</option>
          {workspace && !scope ? <option value={workspace} disabled>{workspace} · 目前不可用</option> : null}
          {scopes.map(option => <option key={option.id} value={option.id}>{option.name}</option>)}
        </select>}</Field>
        <Field label="試跑 Worker" required>{control => <select {...control} name="worker" value={worker} disabled={!scope}
          onChange={event => setWorker(event.currentTarget.value)}>
          <option value="">選擇隔離 Worker</option>
          {prepare ? <option value={autoTarget}>自動選擇</option> : null}
          {worker && worker !== autoTarget && !selectedWorker ? <option value={worker} disabled>{worker} · 目前不可用</option> : null}
          {scope?.workers.map(option => <option key={option.id} value={option.id}>
            {option.name} · {option.id}{option.reason_code ? ` · ${reasons[option.reason_code] ?? option.reason_code}` : ''}
          </option>)}
        </select>}</Field>
        <Field label="測試模型" required>{control => <select {...control} name="model" value={model} disabled={!scope}
          onChange={event => setModel(event.currentTarget.value)}>
          <option value="">選擇已設定費率的模型</option>
          {prepare ? <option value={autoTarget}>自動選擇</option> : null}
          {model && model !== autoTarget && !selectedModel ? <option value={model} disabled>{model} · 目前不可用</option> : null}
          {scope?.models.map(option => {
            const value = sandboxModelValue(option);
            return <option key={value} value={value}>{option.provider_id} · {option.model_id} · {option.currency}</option>;
          })}
        </select>}</Field>
        <Field label={`本次費用上限${currency ? `（${currency}）` : ''}`} required
          hint={model === autoTarget ? '預檢會以選中模型的幣別核對上限。' : undefined}>{control => <input {...control} name="cap"
          inputMode="decimal" pattern="[0-9]+([.][0-9]{1,6})?" maxLength={20}
          defaultValue={initial ? money('', initial.cost_cap_micros).trim().replaceAll(',', '') : undefined} />}</Field>
        <Field label="每個案例的模型請求上限" required>{control => <input {...control} type="number" name="rounds" min={site ? 2 : 1} max={4}
          defaultValue={initial?.model_requests_per_case ?? 2} />}</Field>
        {scope?.test_sites?.length || siteId ?
          <SandboxTestSiteField sites={scope?.test_sites ?? []} value={siteId} onChange={setSiteId} /> : null}
      </div>
      {scopes.length === 0 || scope && (!scope.workers.length || !scope.models.length) ?
        <p className="ag-hint">可用範圍須具備已核准的隔離 Worker、已定價的模型與 Project 硬上限。</p> : null}
      {caseIDs.map((id, i) => <SandboxCaseFields key={id} id={id} number={i + 1} requiredTools={requiredTools} siteId={site?.id}
        initial={initial?.cases.find(item => item.case_id === id)}
        remove={caseIDs.length > 1 ? () => setCaseIDs(previous => previous.filter(item => item !== id)) : undefined} />)}
      <div className="ag-actions">
        <Button variant="secondary" disabled={caseIDs.length >= 10} onClick={() => {
          let id = `case-${nextID.current++}`;
          while (caseIDs.includes(id)) id = `case-${nextID.current++}`;
          setCaseIDs(previous => [...previous, id]);
        }}>新增案例</Button>
        {prepare ? <Button type="submit" variant={draft.rudy_evidence_required ? 'secondary' : 'primary'}
          disabled={!canPrepare}>預檢與估算費用</Button> : null}
        {savePlan ? <Button type="submit" name="intent" value="plan" variant={prepare && !draft.rudy_evidence_required ? 'secondary' : 'primary'}
          disabled={!canSavePlan}>儲存發布必要案例</Button> : null}
        {cancel ? <Button variant="quiet" onClick={cancel}>取消編輯</Button> : null}
      </div>
    </fieldset>
    {error ? <Notice message={error} /> : null}
  </form>;
}

function readCaseJSON(form: HTMLFormElement, data: FormData, name: string, array: boolean): object | undefined {
  const text = field(data, name);
  const value = (() => {
    try { return JSON.parse(text || (array ? '[]' : '')); } catch { return undefined; }
  })();
  if (value !== null && typeof value === 'object' && Array.isArray(value) === array) return value;
  const control = form.elements.namedItem(name) as HTMLTextAreaElement;
  control.setCustomValidity(array ? '請輸入 JSON 陣列。' : '請輸入 JSON 物件。');
  control.closest('details')?.setAttribute('open', '');
  control.reportValidity();
  return undefined;
}

function SandboxCaseFields({ id, number, requiredTools, initial, siteId, remove }: {
  id: string; number: number; requiredTools: string; initial?: SandboxCase; siteId?: string; remove?: () => void;
}) {
  return <fieldset className="rudy-sandbox-case ag-stack">
    <legend>案例 {number}</legend>
    <Field label="案例名稱" required>{control => <input {...control} name={`title-${id}`} maxLength={256} defaultValue={initial?.title} />}</Field>
    <Field label="案例輸入（JSON）" required>{control => <textarea {...control} name={`input-${id}`} rows={3}
      spellCheck={false} defaultValue={initial && JSON.stringify(initial.input, null, 2)}
      onInput={event => event.currentTarget.setCustomValidity('')} />}</Field>
    <div className="rudy-sandbox-grid">
      <Field label="文字斷言" required>{control => <select {...control}
        defaultValue={initial?.assertions[0]?.kind ?? 'output_contains'} name={`match-${id}`}>
        {Object.entries(assertionKinds).map(([kind, label]) => <option key={kind} value={kind}>{label}</option>)}
      </select>}</Field>
      <Field label="預期文字" required>{control => <input {...control} name={`expected-${id}`} maxLength={2048}
        defaultValue={initial?.assertions[0]?.expected} />}</Field>
    </div>
    {siteId ? <label className="admin-check"><input key={siteId} type="checkbox" name={`ticket-${id}`}
      defaultChecked={initial?.create_test_ticket} />允許此案例建立測試工單</label> : null}
    {requiredTools ? <p className="ag-hint">此案例須設定工具 {requiredTools}。{siteId ? '啟用建單時，tickets.create 使用測試站。' : null}</p> : null}
    <details open={requiredTools || initial?.tool_fixtures?.length || (initial?.assertions.length ?? 0) > 1 ? true : undefined}>
      <summary>工具替身與其他斷言</summary>
      <div className="ag-stack rudy-sandbox-advanced">
        <Field label="工具替身（JSON 陣列）" hint="每筆包含 id、name、parameters 與 response。">{control => <textarea {...control}
          name={`tools-${id}`} rows={3} spellCheck={false} defaultValue={initial && JSON.stringify(initial.tool_fixtures ?? [], null, 2)}
          onInput={event => event.currentTarget.setCustomValidity('')} />}</Field>
        <Field label="其他斷言（JSON 陣列）" hint="使用 kind 與 expected。fixture_called 的 expected 填工具 ID。">{control => <textarea {...control}
          name={`assertions-${id}`} rows={2} spellCheck={false} defaultValue={initial && JSON.stringify(initial.assertions.slice(1), null, 2)}
          onInput={event => event.currentTarget.setCustomValidity('')} />}</Field>
      </div>
    </details>
    {remove ? <div><Button variant="secondary" aria-label={`移除案例 ${number}`} onClick={remove}>移除案例</Button></div> : null}
  </fieldset>;
}

function SandboxRunDetail({ run, external, confirmation }: { run: SandboxRun; external: ReactNode; confirmation: ReactNode }) {
  const { budget, usage } = run;
  const currency = budget.currency;
  const cost = (micros: string) => money(currency!, micros);
  const targetModel = [run.target_provider_id, run.target_model_id].filter(Boolean).join(' · ');
  return <>
    <dl className="resource-facts">
      <div><dt>Project ／ Workspace</dt><dd>{run.project_id} ／ {run.workspace_id}</dd></div>
      <div><dt>受測版本</dt><dd>{run.baseline_revision ? `發布 v${run.baseline_revision}` : `草稿第 ${run.draft.draft_version} 版`}</dd></div>
      {run.platform_policy ? <div><dt>平台驗收案例</dt><dd><code>{run.platform_policy.resource_id}</code> · 政策 v{run.platform_policy.revision}</dd></div> : null}
      <div><dt>工具模式</dt><dd>{run.platform_policy ? '停用工具' : run.tool_mode === 'test_site' ? '真實測試站' : '工具替身'}</dd></div>
      <div><dt>{run.auto_worker ? '自動選擇的 Worker' : '指定 Worker'}</dt><dd>{run.target_worker_id || '未選出 Worker'}</dd></div>
      <div><dt>實際 Worker</dt><dd>{run.actual_worker_id ?? '尚未領件'}</dd></div>
      <div><dt>{run.auto_model ? '自動選擇的模型' : '測試模型'}</dt><dd>{targetModel || '未選出模型'}</dd></div>
      <div><dt>送出者</dt><dd>{run.requested_by}</dd></div>
      {run.status === 'prepared' ? <div><dt>預檢有效期限</dt><dd><DateTime value={run.deadline} /></dd></div> : null}
      <div className="resource-digest"><dt>試跑編號</dt><dd><code>{run.run_id}</code></dd></div>
      {run.mounted_draft ? <div className="resource-digest"><dt>已掛載草稿 SHA-256</dt><dd><code>{run.mounted_draft.text_sha256}</code></dd></div> : null}
    </dl>
    {external}
    {currency ? <>
      <h4>Project 費用與用量</h4>
      <dl className="resource-facts">
        <div><dt>預估費用</dt><dd>{cost(budget.estimate_micros)}</dd></div>
        <div><dt>預留金額</dt><dd>{cost(budget.reservation_micros)}</dd></div>
        <div><dt>本次費用硬上限</dt><dd>{cost(budget.run_limit_micros)}</dd></div>
        <div><dt>Project 費用硬上限</dt><dd>{cost(budget.project_limit_micros)}</dd></div>
        {budget.project_period_end ? <div><dt>Project 帳期截止</dt><dd><DateTime value={budget.project_period_end} /></dd></div> : null}
        <div><dt>預估輸入 Token</dt><dd>{budget.input_token_estimate.toLocaleString('zh-TW')}</dd></div>
        <div><dt>輸出 Token 上限</dt><dd>{budget.output_token_limit.toLocaleString('zh-TW')}</dd></div>
        {run.status !== 'prepared' ? <>
          <div><dt>模型請求數</dt><dd>{usage.model_requests} ／ {budget.max_model_requests}</dd></div>
          <div><dt>實際輸入／輸出 Token</dt><dd>{usage.input_tokens ?? '待確認'} ／ {usage.output_tokens ?? '待確認'}</dd></div>
          <div><dt>已核計用量費</dt><dd>{cost(usage.known_cost_micros)}</dd></div>
          <div><dt>未釋放金額</dt><dd>{cost(usage.held_cost_micros)}</dd></div>
        </> : null}
      </dl>
    </> : null}
    {confirmation}
    <h4>案例與斷言</h4>
    {run.status === 'completed' && !run.evidence_current ? <p className="ag-hint">本次證據保留於歷程，適用範圍以當時的草稿、模型與工具環境為準。</p> : null}
    <ul className="rudy-sandbox-results">
      {run.cases.map(test => <li key={test.case_id}>
        <h5>{test.title}</h5>
        {test.reason_code ? <p className="ag-hint">{reasons[test.reason_code] ?? test.reason_code}</p> : null}
        <ul>{test.assertions.map(({ kind, expected, outcome }, i) => <li key={i}>
          <StatusBadge tone={outcome === 'passed' ? 'success' : outcome === 'failed' ? 'danger' : 'neutral'}>{verdicts[outcome]}</StatusBadge>
          <span>{assertionKinds[kind]} <code>{expected}</code></span>
        </li>)}</ul>
        {test.used_fixture_ids?.length ? <p className="ag-hint">實際呼叫的替身 {test.used_fixture_ids.join('、')}</p> : null}
      </li>)}
    </ul>
    <h4>回收狀態</h4>
    <dl className="resource-facts">
      <div><dt>Gateway 執行資料與租約</dt><dd>{cleanup[run.cleanup.gateway]}</dd></div>
      <div><dt>Worker 執行資源</dt><dd>{cleanup[run.cleanup.worker]}</dd></div>
      <div><dt>外部資料</dt><dd>{ticketCleanup[run.cleanup.external]}</dd></div>
    </dl>
  </>;
}
