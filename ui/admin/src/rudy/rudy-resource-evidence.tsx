import { useEffect, useId, useRef, useState } from 'react';
import { Button, DataTable, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { Panel, useAdminAction } from '../components';
import { useResourceOperationKey } from '../agent-resources/agent-resource-editor';
import { platformCaseAt } from '../agent-resources/platform-case-problems';
import type { EvidenceCase, EvidencePreparation, EvidenceResult, PlatformCaseResults, ResourceComparison, ResourceEvidence, SandboxRun } from './rudy-sandbox-api';
import './rudy-resource-evidence.css';

const labels: Record<EvidenceResult['status'], string> = { passed: '通過', failed: '失敗', pending: '待確認', not_verified: '尚未驗證' };
const why: Record<string, string> = {
  version_unavailable: '這個版本目前無法試跑。', evidence_missing: '尚無此設定的試跑紀錄。',
  draft_unavailable: '請確認目前版本可試跑。', draft_changed: '執行內容已變更。', case_changed: '案例受測設定已變更。',
  target_changed: '指定 Worker 或模型已變更。', model_binding_changed: '模型連線、憑證或費率已變更。',
  model_unavailable: '此範圍目前無法使用指定模型。', external_result_unverified: '真實測試站結果尚未驗證。',
  workspace_unavailable: 'Workspace 目前停用。', worker_isolation_unapproved: '指定 Worker 缺少隔離核准。',
  required_fixture_missing: '此版本需要其他工具替身。', draft_package_unsupported: '此試跑入口支援純文字資源。',
  sandbox_test_site_changed: '指定測試站、憑證或清理許可已變更。', worker_test_site_unsupported: '指定 Worker 尚未支援真實測試站。',
  external_ticket_pending: '請先查詢原工單。', external_ticket_rejected: '測試站拒絕建立工單。',
  rudy_plan_required: '請先儲存 Project 試跑方案。', platform_harness_unavailable: '政策固定的 Harness 版本目前無法試跑。',
};

function EvidenceCell({ result, label, href }: { result?: EvidenceResult; label: string; href?: (id: string) => string }) {
  if (!result) return <span className="ag-hint">無基準版</span>;
  const pendingTicket = result.external_ticket?.status === 'pending_confirmation';
  return <div className="rudy-evidence-cell">
    <StatusBadge tone={result.status === 'passed' ? 'success' : result.status === 'failed' ? 'danger' : 'neutral'}>
      {labels[result.status]}
    </StatusBadge>
    {result.reason_code ? <span className="ag-hint">{why[result.reason_code] ?? result.reason_code}</span> : null}
    {result.external_ticket?.ticket_id ? <code>{result.external_ticket.ticket_id}</code> : null}
    {result.run_id && href ? <a href={href(result.run_id)} aria-label={`查看${label}試跑`}>
      {pendingTicket ? '查詢原工單' : '查看試跑'}</a> : null}
  </div>;
}

export function RudyResourceComparison({ comparison, workspace, prepare, href, edit, releaseHref }: {
  comparison: ResourceComparison; workspace: string; prepare: (body: EvidencePreparation, key: string) => Promise<SandboxRun>;
  href: (id: string) => string; edit?: () => void; releaseHref: string;
}) {
  const plan = comparison.plan!;
  const [side, setSide] = useState<'candidate' | 'baseline'>('candidate');
  const [selection, setSelection] = useState<string[]>();
  const action = useAdminAction();
  const operationKey = useResourceOperationKey();
  const canPrepare = Boolean(edit && comparison.draft_version);
  const hasBaseline = Boolean(comparison.baseline_sha256);
  const selectedSide = side === 'baseline' && hasBaseline ? side : 'candidate';
  const available = comparison.cases.filter(item => {
    const result = item[selectedSide];
    return result?.status !== 'pending' || result.reason_code === 'external_ticket_pending';
  });
  const selected = available.filter(item => {
    const result = item[selectedSide];
    return selection ? selection.includes(item.case_id) :
      result?.status !== 'passed' && result?.external_ticket?.status !== 'pending_confirmation';
  }).map(item => item.case_id);
  const passed = comparison.cases.filter(item => item.candidate.status === 'passed').length;

  return <Panel heading="h3" title="Project 必要案例與版本比較" actions={edit ? <Button compact onClick={edit}>編輯必要案例</Button> : null}>
    <form className="ag-stack rudy-evidence" method="post" onSubmit={event => {
      event.preventDefault();
      if (!canPrepare || !selected.length) return;
      const body = {
        expected_plan_version: plan.version,
        expected_draft_version: comparison.draft_version,
        baseline_revision: selectedSide === 'baseline' ? comparison.baseline_revision : undefined,
        case_ids: selected,
      };
      const key = operationKey(body);
      void action.run(async () => {
        const quote = await prepare(body, key);
        window.location.hash = href(quote.run_id);
      });
    }}>
      <p><strong>{workspace}</strong> ／ Worker <code>{plan.settings.worker_id}</code> ／ 模型 <code>{plan.settings.provider_id} · {plan.settings.model_id}</code></p>
      {plan.settings.test_site_id ? <p>測試站 <code>{plan.settings.test_site_id}</code></p> : null}
      {canPrepare ? <Field label="重驗對象">{control => <select {...control} className="ag-input admin-native-select"
        name="side" value={selectedSide} disabled={action.busy}
        onChange={event => {
          setSide(event.currentTarget.value === 'baseline' ? 'baseline' : 'candidate');
          setSelection(undefined);
        }}>
        <option value="candidate">草稿第 {comparison.draft_version} 版</option>
        {hasBaseline ? <option value="baseline">目前發布 v{comparison.baseline_revision}</option> : null}
      </select>}</Field> : null}
      <DataTable caption="必要案例與兩版結果" className="rudy-evidence-table">
        <thead><tr><th scope="col">必要案例</th><th scope="col">{comparison.baseline_revision ? `發布 v${comparison.baseline_revision}` : '基準版'}</th>
          {comparison.draft_version ? <th scope="col">草稿 v{comparison.draft_version}</th> : null}</tr></thead>
        <tbody>{comparison.cases.map(item => <tr key={item.case_id}>
          <th scope="row">{canPrepare ? <label className="rudy-evidence-select">
            <input type="checkbox" aria-label={`選取案例 ${item.title}`} checked={selected.includes(item.case_id)}
              disabled={action.busy || !available.includes(item)} onChange={event => {
                setSelection(event.currentTarget.checked ? [...selected, item.case_id] : selected.filter(id => id !== item.case_id));
              }} />{item.title}
          </label> : item.title}</th>
          <td><EvidenceCell result={item.baseline} label={`基準版 ${item.title}`} href={href} /></td>
          {comparison.draft_version ? <td><EvidenceCell result={item.candidate} label={`草稿 ${item.title}`} href={href} /></td> : null}
        </tr>)}</tbody>
      </DataTable>
      {comparison.draft_version ? <p role="status">草稿已通過 {passed}／{comparison.cases.length} 項必要案例。</p> : null}
      {action.error ? <Notice message={action.error} /> : null}
      {canPrepare ? <div className="ag-actions">
        <Button type="submit" variant="primary" disabled={action.busy || !selected.length}>預檢選取的案例</Button>
        {passed === comparison.cases.length ? <a href={releaseHref}>前往版本與管理</a> : null}
      </div> : null}
    </form>
  </Panel>;
}

type EvidenceSide = 'candidate' | 'baseline';
type PrepareEvidence = (body: EvidencePreparation, key: string) => Promise<SandboxRun>;

export interface PlatformEvidenceFocus {
  field?: string;
  policy?: string;
  policyRevision?: number;
  caseIds?: string[];
  revision?: number;
}

export function RudyPlatformComparison({ comparison, active, draftAvailable, focus, href, releaseHref, prepare }: {
  comparison: ResourceComparison; active: boolean; draftAvailable: boolean; focus?: PlatformEvidenceFocus;
  href: (id?: string) => string; releaseHref: string; prepare: PrepareEvidence;
}) {
  const suites = comparison.platform_cases ?? [];
  // The evidence endpoint also shows suites that can be tried before mounting.
  const match = platformCaseAt(suites.filter(suite => suite.required), focus?.field);
  const policy = focus?.policy ?? match?.suite.platform_policy.resource_id;
  const policyRevision = focus?.policyRevision ?? match?.suite.platform_policy.revision;
  const caseIds = focus?.caseIds ?? (match ? [match.item.case_id] : undefined);
  const focusSuite = suites.find(suite => suite.platform_policy.resource_id === policy &&
    (policyRevision === undefined || suite.platform_policy.revision === policyRevision));
  const focusFound = focusSuite?.cases.some(item => caseIds?.includes(item.case_id));
  const heading = useRef<HTMLHeadingElement>(null);
  const focusHeading = Boolean(focus && !focusFound);
  const revisionMismatch = Boolean(focus?.revision && focus.revision !== comparison.baseline_revision);
  const baselineAvailable = Boolean(comparison.baseline_sha256);

  useEffect(() => {
    if (focusHeading) heading.current?.focus();
  }, [focusHeading]);

  if (!suites.length && !focus) return null;
  return <Panel heading="h3" title="平台驗收案例" headingRef={heading}>
    <div className="ag-stack rudy-evidence">
      {suites.length ? <p className="ag-hint">案例定義由平台政策管理。此處可查結果，並使用 Project 試跑方案重驗。</p> :
        <p className="ag-hint">目前沒有適用於此資源的平台驗收案例。</p>}
      {focus?.revision && revisionMismatch ? <Notice message={`掛載引用 v${focus.revision}。此入口只能重驗最新的發布版，請確認掛載版本。`} /> : null}
      {(focus?.field || caseIds?.length) && !focusFound ?
        <p className="ag-hint">目前政策回應已無法定位該案例。請核對下列案例或重新預檢。</p> : null}
      {suites.length && !comparison.plan ? <p className="ag-hint">儲存 Project 試跑方案後即可選取平台驗收案例。
        {!comparison.draft_version && active ? <> <a href={releaseHref}>前往版本與管理建立草稿</a></> : null}</p> : null}
      {suites.map(suite => <PlatformEvidenceSuite
        key={JSON.stringify([suite.platform_policy, focus?.revision, policy, policyRevision, caseIds])}
        suite={suite} comparison={comparison} publishedOnly={Boolean(focus?.revision)}
        blocked={!active || revisionMismatch}
        draftAvailable={draftAvailable && !focus?.revision} baselineAvailable={baselineAvailable}
        focusCases={suite === focusSuite ? caseIds : undefined} prepare={prepare} href={href} />)}
    </div>
  </Panel>;
}

function PlatformEvidenceSuite({ suite, comparison, blocked, publishedOnly, draftAvailable, baselineAvailable, focusCases, prepare, href }: {
  suite: PlatformCaseResults; comparison: ResourceComparison; blocked: boolean; publishedOnly: boolean;
  draftAvailable: boolean; baselineAvailable: boolean; focusCases?: string[]; prepare: PrepareEvidence; href: (id: string) => string;
}) {
  const title = useId();
  const [side, setSide] = useState<EvidenceSide>('candidate');
  const [selection, setSelection] = useState<string[]>();
  const action = useAdminAction();
  const operationKey = useResourceOperationKey();
  const selectedSide = draftAvailable && (side === 'candidate' || !baselineAvailable) ? 'candidate' : 'baseline';
  const plan = comparison.plan;
  const canPrepare = !blocked && Boolean(plan && (draftAvailable || baselineAvailable));
  const pending = (item: EvidenceCase) => item[selectedSide]?.status === 'pending';
  const selected = suite.cases.filter(item => !pending(item) && (selection ? selection.includes(item.case_id) :
    focusCases?.length ? focusCases.includes(item.case_id) : item[selectedSide]?.status !== 'passed')).map(item => item.case_id);

  return <form className="ag-stack rudy-platform-suite" method="post" aria-labelledby={title} onSubmit={event => {
    event.preventDefault();
    if (!canPrepare || !plan || !selected.length) return;
    const body: EvidencePreparation = {
      expected_plan_version: plan.version,
      expected_draft_version: selectedSide === 'candidate' ? comparison.draft_version : 0,
      baseline_revision: selectedSide === 'baseline' ? comparison.baseline_revision : undefined,
      platform_policy: suite.platform_policy,
      case_ids: selected,
    };
    void action.run(async () => {
      const quote = await prepare(body, operationKey(body));
      window.location.hash = href(quote.run_id);
    });
  }}>
    <h4 id={title}>平台政策 <code>{suite.platform_policy.resource_id}</code> v{suite.platform_policy.revision}</h4>
    <p>Harness v{suite.harness_revision} · <StatusBadge tone={suite.required ? 'active' : 'neutral'}>
      {suite.required ? '發布必要' : '可先行試跑'}
    </StatusBadge></p>
    {canPrepare && draftAvailable && baselineAvailable ? <Field label="平台案例試跑版本">{control => <select {...control}
      className="ag-input admin-native-select" name="side" value={selectedSide} disabled={action.busy} onChange={event => {
        setSide(event.currentTarget.value === 'baseline' ? 'baseline' : 'candidate');
        setSelection(undefined);
      }}>
      <option value="candidate">草稿 v{comparison.draft_version}</option>
      <option value="baseline">最新發布 v{comparison.baseline_revision}</option>
    </select>}</Field> : canPrepare ?
      <p className="ag-hint">試跑版本 · {selectedSide === 'candidate' ? `草稿 v${comparison.draft_version}` : `最新發布 v${comparison.baseline_revision}`}</p> :
      !blocked && plan ? <p className="ag-hint">目前沒有可重驗的版本。</p> : null}
    <PlatformEvidenceTable suite={suite} focusCases={focusCases} href={href}
      baseline={comparison.baseline_revision ? `發布 v${comparison.baseline_revision}` : undefined}
      candidate={!publishedOnly || !baselineAvailable ? comparison.draft_version ? `草稿 v${comparison.draft_version}` : '草稿證據' : undefined}
      select={canPrepare ? { selected, disabled: item => action.busy || pending(item), toggle: (id, checked) => {
        setSelection(checked ? [...selected, id] : selected.filter(value => value !== id));
      } } : undefined} />
    {action.error ? <Notice message={action.error} /> : null}
    {canPrepare ? <div className="ag-actions"><Button variant="primary" type="submit" disabled={action.busy || !selected.length}>
      預檢選取的平台案例
    </Button></div> : null}
  </form>;
}

function PlatformEvidenceTable({ suite, focusCases, candidate, baseline, select, href }: {
  suite: PlatformCaseResults; focusCases?: string[]; candidate?: string; baseline?: string; href?: (id: string) => string;
  select?: { selected: string[]; disabled: (item: EvidenceCase) => boolean; toggle: (id: string, checked: boolean) => void };
}) {
  const focused = useRef<HTMLTableRowElement>(null);
  const firstCase = suite.cases.find(item => focusCases?.includes(item.case_id))?.case_id;
  useEffect(() => { focused.current?.focus(); }, [firstCase]);
  return <DataTable caption={`平台驗收案例 · ${suite.platform_policy.resource_id}`} className="rudy-evidence-table">
    <thead><tr><th scope="col">平台驗收案例</th>
      {baseline ? <th scope="col">{baseline}</th> : null}
      {candidate ? <th scope="col">{candidate}</th> : null}
    </tr></thead>
    <tbody>{suite.cases.map(item => {
      const highlight = focusCases?.includes(item.case_id);
      const takeFocus = item.case_id === firstCase;
      return <tr key={item.case_id} ref={takeFocus ? focused : undefined} tabIndex={takeFocus ? -1 : undefined}
        className={highlight ? 'admin-row-selected' : undefined}>
        <th scope="row">
          {select ? <label className="rudy-evidence-select">
            <input type="checkbox" name="case_ids" value={item.case_id} aria-label={`選取平台案例 ${item.title}`}
              checked={select.selected.includes(item.case_id)} disabled={select.disabled(item)}
              onChange={event => select.toggle(item.case_id, event.currentTarget.checked)} />
            <span>{item.title} <code className="admin-subline">{item.case_id}</code></span>
          </label> : <>{item.title} <code className="admin-subline">{item.case_id}</code></>}
        </th>
        {baseline ? <td><EvidenceCell result={item.baseline ?? { status: 'not_verified' }} label={`發布版 ${item.title}`} href={href} /></td> : null}
        {candidate ? <td><EvidenceCell result={item.candidate} label={`草稿 ${item.title}`} href={href} /></td> : null}
      </tr>;
    })}</tbody>
  </DataTable>;
}

export function RudyReleaseEvidence({ evidence, href }: { evidence: ResourceEvidence; href?: (id: string) => string }) {
  return <div className="ag-stack rudy-evidence">
    <h4>Project 發布必要案例 · 方案 v{evidence.plan_version}</h4>
    <p>Workspace <code>{evidence.workspace_id}</code> ／ Worker <code>{evidence.worker_id}</code> ／ 模型 <code>{evidence.provider_id} · {evidence.model_id}</code></p>
    {evidence.test_site_id ? <p>測試站 <code>{evidence.test_site_id}</code></p> : null}
    {evidence.preflight_id ? <p>預檢編號 <code>{evidence.preflight_id}</code></p> : null}
    <DataTable caption="發布必要案例" className="rudy-evidence-table">
      <thead><tr><th scope="col">案例</th><th scope="col">草稿證據</th></tr></thead>
      <tbody>{evidence.cases.map(item => <tr key={item.case_id}>
        <th scope="row">{item.title}</th>
        <td><EvidenceCell result={item.candidate} label={item.title} href={href} /></td>
      </tr>)}</tbody>
    </DataTable>
    {evidence.platform_cases?.length ? <section className="ag-stack" aria-label="發布時的平台驗收案例">
      <h4>發布時的平台驗收案例</h4>
      {evidence.platform_cases.map(suite => <div key={suite.platform_policy.resource_id} className="ag-stack">
        <p>平台政策 <code>{suite.platform_policy.resource_id}</code> v{suite.platform_policy.revision} ／ Harness v{suite.harness_revision}</p>
        <PlatformEvidenceTable suite={suite} candidate="發布證據" href={href} />
      </div>)}
    </section> : null}
  </div>;
}
