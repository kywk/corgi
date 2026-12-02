import { Notice, StatusBadge } from '@agent-gateway/ui';
import { NavIcon } from '../brand';
import { IdentifierList, ReadFeedback } from '../components';
import type { useAdminRead } from '../components';
import { describePolicyError, hostCapabilityLabels } from './api';
import type { ExecutionRequirements, PolicyProblem, PolicyRule, PolicyState, ProjectSelection, RequiredStep } from './api';

export const stateLabels: Record<PolicyState, string> = {
  blocked: '不開放', optional: '可選用', default_on: '預設啟用', required: '強制啟用',
};

export const selectionLabels: Record<ProjectSelection, string> = {
  inherit: '繼承', on: '整案啟用', off: '整案停用',
};

const reasonLabels: Record<string, string> = {
  baseline: '沿用平台基準', project_override: '套用此 Project 的平台例外',
  platform_required: '平台政策強制套用，固定版本無法調整', required: '平台政策強制套用',
  project_on: 'Project 已整案選用', project_off: 'Project 已整案停用',
  delegated_optional: '依 Agent／Workspace 委派選用',
  default_on: '沿用平台預設啟用', optional: '可由 Project 或已獲委派的 Workspace 選用',
  optional_not_selected: '繼承可選用設定，目前沒有整案啟用', selector_mismatch: 'Agent 或能力不符合適用條件',
  blocked: '平台政策未開放', resource_policy_emergency_disabled: '平台已緊急停用',
  legacy: '沿用既有設定', legacy_delegation: '沿用既有 Agent／Workspace 委派', project_owned: '由此 Project 管理',
  host_incompatible: '等待符合政策能力的節點', required_step_missing: '尚缺必要步驟的有效證據',
  required_step_failed: '必要步驟驗證失敗', resource_reference_conflict: '引用的版本與固定資源版本衝突',
  resource_revoked: '資源版本已撤銷', resource_archived: '資源已封存',
  version_conflict: '草稿或生效版本已更新',
};

export function policyReason(code: string) {
  return reasonLabels[code] ?? code;
}

export function PolicyStateBadge({ state }: { state: PolicyState }) {
  const tone = state === 'required' ? 'active' : state === 'default_on' ? 'success' : state === 'blocked' ? 'danger' : 'neutral';
  return <StatusBadge tone={tone} dot={state !== 'required'}>
    {state === 'required' ? <NavIcon name="lock" /> : null}{stateLabels[state] ?? state}
  </StatusBadge>;
}

export function PolicyReadFeedback<T>({ read, label }: { read: ReturnType<typeof useAdminRead<T>>; label: string }) {
  return <ReadFeedback label={label}
    resource={{ ...read, error: read.failure ? describePolicyError(read.failure) : undefined }} />;
}

export function PolicyFailure({ failure, reload }: { failure: unknown; reload?: () => void }) {
  return failure ? <Notice message={describePolicyError(failure)} retry={reload} retryLabel="重新載入" /> : null;
}

export function PolicyProblems({ problems }: { problems: PolicyProblem[] }) {
  return <ul className="policy-issues">{problems.map(({ code, field, resource_revision }, index) => <li key={`${code}-${field}-${index}`}>
    {policyReason(code)}{resource_revision ? ` · 資源 v${resource_revision}` : null}{field ? <> · <code>{field}</code></> : null}
  </li>)}</ul>;
}

export const stepName = (step: RequiredStep) => `${step.step_id} · 遮罩規則 v${step.profile_revision}`;

export function RequirementsSummary({ requirements }: { requirements: ExecutionRequirements }) {
  const { require_load, tool_allowlist, required_host_capabilities, required_steps } = requirements;
  if (!require_load && !tool_allowlist && !required_host_capabilities?.length && !required_steps?.length) return null;
  return <dl className="policy-facts">
    {require_load ? <div><dt>內容載入</dt><dd>須由宿主回報</dd></div> : null}
    {tool_allowlist ? <div><dt>允許工具</dt><dd>{tool_allowlist.length ? <IdentifierList values={tool_allowlist} /> : '封鎖所有工具'}</dd></div> : null}
    {required_host_capabilities?.length ? <div><dt>宿主必要能力</dt><dd>{required_host_capabilities.map(capability => hostCapabilityLabels[capability] ?? capability).join('、')}</dd></div> : null}
    {required_steps?.length ? <div><dt>必要步驟</dt><dd><ol className="policy-steps">{required_steps.map(step =>
      <li key={step.step_id}>{stepName(step)}</li>)}</ol></dd></div> : null}
  </dl>;
}

export function RuleSummary({ rule }: { rule?: PolicyRule }) {
  if (!rule) return <>—</>;
  return <div className="policy-rule-summary">
    <div className="policy-inline"><PolicyStateBadge state={rule.state} />
      {rule.resource_revision ? <span>資源 v{rule.resource_revision}</span> : null}</div>
    <RuleDetails rule={rule} />
  </div>;
}

export function RuleDetails({ rule }: { rule: PolicyRule }) {
  return <>
    {rule.agent_ids?.length || rule.capabilities?.length || rule.order ? <dl className="policy-facts">
      {rule.agent_ids?.length ? <div><dt>指定 Agent</dt><dd>{rule.agent_ids.join('、')}</dd></div> : null}
      {rule.capabilities?.length ? <div><dt>指定能力</dt><dd>{rule.capabilities.join('、')}</dd></div> : null}
      {rule.order ? <div><dt>載入順序</dt><dd>{rule.order}</dd></div> : null}
    </dl> : null}
    <RequirementsSummary requirements={rule} />
  </>;
}
