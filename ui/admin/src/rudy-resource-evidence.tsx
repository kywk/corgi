import { useState } from 'react';
import { Button, DataTable, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import { Panel, useAdminAction } from './components';
import { useResourceOperationKey } from './agent-resource-editor';
import type { EvidencePreparation, EvidenceResult, ResourceComparison, ResourceEvidence, SandboxRun } from './rudy-sandbox-api';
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
  href: (id: string) => string; edit: () => void; releaseHref: string;
}) {
  const plan = comparison.plan!;
  const [side, setSide] = useState<'candidate' | 'baseline'>('candidate');
  const [selection, setSelection] = useState<string[]>();
  const action = useAdminAction();
  const operationKey = useResourceOperationKey();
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

  return <Panel heading="h3" title="必要案例與版本比較" actions={<Button compact onClick={edit}>編輯必要案例</Button>}>
    <form className="ag-stack rudy-evidence" onSubmit={event => {
      event.preventDefault();
      if (!selected.length) return;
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
      <Field label="重驗對象">{control => <select {...control} value={selectedSide} disabled={action.busy}
        onChange={event => {
          setSide(event.currentTarget.value === 'baseline' ? 'baseline' : 'candidate');
          setSelection(undefined);
        }}>
        <option value="candidate">草稿第 {comparison.draft_version} 版</option>
        {hasBaseline ? <option value="baseline">目前發布 v{comparison.baseline_revision}</option> : null}
      </select>}</Field>
      <DataTable caption="必要案例與兩版結果" className="rudy-evidence-table">
        <thead><tr><th scope="col">必要案例</th><th scope="col">{comparison.baseline_revision ? `發布 v${comparison.baseline_revision}` : '基準版'}</th>
          <th scope="col">草稿 v{comparison.draft_version}</th></tr></thead>
        <tbody>{comparison.cases.map(item => <tr key={item.case_id}>
          <th scope="row"><label className="rudy-evidence-select">
            <input type="checkbox" aria-label={`選取案例 ${item.title}`} checked={selected.includes(item.case_id)}
              disabled={action.busy || !available.includes(item)} onChange={event => {
                setSelection(event.currentTarget.checked ? [...selected, item.case_id] : selected.filter(id => id !== item.case_id));
              }} />{item.title}
          </label></th>
          <td><EvidenceCell result={item.baseline} label={`基準版 ${item.title}`} href={href} /></td>
          <td><EvidenceCell result={item.candidate} label={`草稿 ${item.title}`} href={href} /></td>
        </tr>)}</tbody>
      </DataTable>
      <p role="status">草稿已通過 {passed}／{comparison.cases.length} 項必要案例。</p>
      {action.error ? <Notice message={action.error} /> : null}
      <div className="ag-actions">
        <Button type="submit" variant="primary" disabled={action.busy || !selected.length || !comparison.draft_version}>預檢選取的案例</Button>
        {passed === comparison.cases.length ? <a href={releaseHref}>前往版本與管理</a> : null}
      </div>
    </form>
  </Panel>;
}

export function RudyReleaseEvidence({ evidence, href }: { evidence: ResourceEvidence; href?: (id: string) => string }) {
  return <div className="ag-stack rudy-evidence">
    <h4>發布必要案例 · 方案 v{evidence.plan_version}</h4>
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
  </div>;
}
