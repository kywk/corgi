import { DataTable, StatusBadge } from '@agent-gateway/ui';
import { resourceKindLabel } from '../agent-resources/agent-resources-api';
import { NavIcon } from '../brand';
import { DateTime, Panel } from '../components';
import type { PolicyDelivery, PolicyLayer, PolicySnapshot } from './api';
import { policyReason, PolicyStateBadge, RequirementsSummary, selectionLabels, stepName } from './presentation';
import './policy.css';

const sources: Record<string, string> = {
  platform_resource: '平台資源', project_resource: 'Project 自有', catalog_harness: '公司 Harness',
  assignment_domain_instructions: 'Workspace 領域指示', assignment_harness: 'Workspace 手寫 Harness',
  catalog_manual_skill: '公司手寫 Skill', assignment_manual_skill: 'Workspace 手寫 Skill',
};

const policySource = (source: string) => source === 'project_override' ? 'Project 例外' : '平台基準';
const entryName = (entry: PolicyLayer['entries'][number]) => entry.name || sources[entry.source] || resourceKindLabel[entry.kind];

function ShortIdentifier({ value }: { value: string }) {
  return <code title={value.length > 24 ? value : undefined}>{value.length > 24 ? `${value.slice(0, 12)}…${value.slice(-8)}` : value}</code>;
}

export function PolicyResolutionView({ snapshot }: { snapshot: PolicySnapshot }) {
  const { resolution, decisions } = snapshot;
  const { manifest_version: manifest, instruction_layers: layers } = resolution;
  const names = new Map(layers.flatMap(layer => layer.entries.flatMap(entry => entry.ref ? [[entry.ref.resource_id, entryName(entry)] as const] : [])));
  const decisionByResource = new Map(decisions.map(decision => [decision.resource_id, decision]));
  return <div className="ag-stack policy-runtime">
    <div className="policy-inline">
      <StatusBadge tone="active">資源政策 v{snapshot.policy_format_version}</StatusBadge>
      <span>Manifest v{manifest}</span>
    </div>
    {layers.filter(layer => layer.entries.length).map(layer => <section key={layer.layer} className="policy-layer">
      <h4>{layer.layer === 'platform_required' ? '平台強制指令' : '標準指令'}</h4>
      <ol className="policy-layer-list">{layer.entries.map((entry, index) => {
        const decision = entry.ref && decisionByResource.get(entry.ref.resource_id);
        return <li key={index}>
          <div><strong>{entryName(entry)}</strong>{layer.layer === 'platform_required' ?
            <span className="policy-lock"><NavIcon name="lock" />已鎖定</span> : null}</div>
          <span className="ag-hint">{[
            sources[entry.source] ?? resourceKindLabel[entry.kind], entry.ref ? `資源 v${entry.ref.revision}` : undefined,
            entry.policy_revision ? `政策 v${entry.policy_revision}` : undefined,
            entry.policy_source ? policySource(entry.policy_source) : undefined,
          ].filter(Boolean).join(' · ')}</span>
          {decision ? <span className="admin-subline">{policyReason(decision.reason_code)}</span> : null}
        </li>;
      })}</ol>
    </section>)}
    {decisions.some(decision => !decision.included) ? <section className="policy-layer">
      <h4>未載入的適用政策</h4>
      <ul className="policy-layer-list">{decisions.filter(decision => !decision.included).map(decision => <li key={decision.resource_id}>
        <div className="policy-inline"><strong>{names.get(decision.resource_id) ?? <ShortIdentifier value={decision.resource_id} />}</strong>
          <PolicyStateBadge state={decision.state} /></div>
        <span className="ag-hint">{policySource(decision.policy_source)} · 政策 v{decision.policy_revision} · 資源 v{decision.resource_revision}</span>
        <span className="admin-subline">{policyReason(decision.reason_code)} · {selectionLabels[decision.selection]}
          {decision.hard_controls ? ' · 執行限制仍適用' : ''}</span>
      </li>)}</ul>
    </section> : null}
    <section className="policy-layer">
      <h4>執行要求</h4>
      <RequirementsSummary requirements={{ ...resolution, require_load: manifest === 2 }} />
      <p>{resolution.result_mode === 'gateway_verified' ? '結果須經 Gateway 驗證後才能交付。' : '由宿主提供結果參照。'}</p>
      <p className="ag-hint">快照摘要 <ShortIdentifier value={snapshot.policy_snapshot_digest} /></p>
    </section>
  </div>;
}

export function TaskPolicyComparison({ current, snapshot }: { current?: PolicySnapshot; snapshot?: PolicySnapshot }) {
  if (!current && !snapshot) return null;
  return <section className="ag-stack" aria-label="資源政策快照對照">
    <h3>資源政策快照對照</h3>
    <div className="policy-runtime-compare">
      <section className="ag-stack"><h4>目前配置</h4>
        {current ? <PolicyResolutionView snapshot={current} /> : <p className="ag-hint">目前配置沒有可用的資源政策快照。</p>}
      </section>
      <section className="ag-stack"><h4>任務送件快照</h4>
        {snapshot ? <PolicyResolutionView snapshot={snapshot} /> : <p className="ag-hint">送件時未保存此格式的資源政策快照。</p>}
      </section>
    </div>
  </section>;
}

export function PolicyLoadReceipt({ loaded }: { loaded: PolicyDelivery['loaded_event'] }) {
  if (!loaded) return <p className="ag-hint">尚未收到宿主載入回報</p>;
  return <>
    <StatusBadge tone={loaded.status === 'loaded' ? 'success' : 'danger'}>
      {loaded.status === 'loaded' ? '宿主回報已載入' : '宿主回報載入失敗'}
    </StatusBadge>
    {loaded.error_code ? <span className="admin-subline">{policyReason(loaded.error_code)}</span> : null}
    <span className="admin-subline"><DateTime value={loaded.reported_at} utc /></span>
    <span className="admin-subline">快照摘要 <ShortIdentifier value={loaded.policy_snapshot_digest} /></span>
    <span className="admin-subline">清冊 SHA-256 <ShortIdentifier value={loaded.manifest_sha256} /></span>
  </>;
}

export function PolicyStepEvidence({ delivery }: { delivery: PolicyDelivery }) {
  return delivery.step_evidence.length ? <ul className="policy-layer-list">{delivery.step_evidence.map(step => <li
    key={`${step.resource_id}-${step.policy_revision}-${step.step_id}`}>
    <strong>{stepName(step)}</strong>
    <span className="admin-subline">Gateway 已驗證 · <DateTime value={step.verified_at} utc /></span>
    <span className="admin-subline">快照摘要 <ShortIdentifier value={step.policy_snapshot_digest} /></span>
  </li>)}</ul> : <p className="ag-hint">尚無步驟驗證紀錄</p>;
}

export function TaskPolicyDeliveries({ deliveries }: { deliveries: PolicyDelivery[] }) {
  return <Panel title="政策執行紀錄" flush={deliveries.length > 0}>
    {deliveries.length ? <DataTable caption="政策執行紀錄" className="policy-table policy-deliveries">
      <thead><tr><th scope="col">Attempt／節點</th><th scope="col">宿主載入回報</th><th scope="col">必要步驟驗證</th></tr></thead>
      <tbody>{deliveries.map(delivery => <tr key={`${delivery.attempt_id}-${delivery.lease_version}`}>
        <th scope="row"><ShortIdentifier value={delivery.attempt_id} />
          <span className="admin-subline"><ShortIdentifier value={delivery.node_id} /> · 租約 v{delivery.lease_version}</span>
          <span className="admin-subline"><DateTime value={delivery.dispatched_at} utc /></span>
        </th>
        <td><PolicyLoadReceipt loaded={delivery.loaded_event} /></td>
        <td><PolicyStepEvidence delivery={delivery} /></td>
      </tr>)}</tbody>
    </DataTable> : <p className="ag-hint">尚無政策下發紀錄。</p>}
  </Panel>;
}
