import { useId, useRef, useState } from 'react';
import type { Ref } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import { field, idHint, identifier, isIdentifier, TextField } from '../components';
import type { ResourceOption } from '../agent-resources/agent-resource-reads';
import type { ResourceKind } from '../agent-resources/agent-resources-api';
import type { ProjectOption } from '../enterprise/model';
import { policyProject, policyProjectKey, policyProjectLabels } from './api';
import { hostCapabilityLabels } from './api';
import type { HostCapability, PolicyRule, PolicyRules, PolicyState, RequiredStep } from './api';
import { PolicyStateBadge, stateLabels } from './presentation';
import { PlatformCaseEditor, platformCaseAvailability, readPlatformCases, writePlatformCases } from './platform-cases';

const policyStates = Object.keys(stateLabels) as PolicyState[];
const statesHelp: Record<PolicyState, string> = {
  blocked: 'Project 無法選用', optional: '由 Project 或獲委派的設定選用',
  default_on: '適用時自動套用，可由 Project 停用', required: '鎖定固定版本，強制載入',
};

interface RuleFields {
  state: PolicyState;
  revision: number;
  agents: string;
  capabilities: string;
  order: number;
  restrictTools: boolean;
  tools: string;
  host: HostCapability[];
  steps: RequiredStep[];
}

const readRule = (rule: PolicyRule): RuleFields => ({
  state: rule.state, revision: rule.resource_revision ?? 0, agents: rule.agent_ids?.join(', ') ?? '',
  capabilities: rule.capabilities?.join(', ') ?? '', order: rule.order ?? 0, restrictTools: rule.tool_allowlist !== undefined,
  tools: rule.tool_allowlist?.join(', ') ?? '', host: rule.required_host_capabilities ?? [], steps: rule.required_steps ?? [],
});

function identifierList(text: string, label: string, limit: number) {
  const values = text.split(/[\s,]+/).filter(Boolean);
  if (values.length > limit || values.some(value => !isIdentifier(value)) || new Set(values).size !== values.length) {
    throw new Error(`${label}最多 ${limit} 個，請輸入有效且不重複的代碼。`);
  }
  return values;
}

function writeRule(rule: RuleFields, versions: ResourceOption[]): PolicyRule {
  if (rule.state === 'blocked') return { state: 'blocked' };
  if (!versions.some(version => version.ref.revision === rule.revision && version.status === 'published')) {
    throw new Error('請選擇可用的已發布資源版本。');
  }
  if (!Number.isSafeInteger(rule.order) || rule.order < 0) throw new Error('載入順序須是非負整數。');
  if (rule.steps.some(({ step_id, profile_id, profile_revision }) => !isIdentifier(step_id) || !isIdentifier(profile_id) ||
    !Number.isSafeInteger(profile_revision) || profile_revision < 1) ||
    new Set(rule.steps.map(step => step.step_id)).size !== rule.steps.length) {
    throw new Error('每個必要步驟都須指定不同的步驟代碼、遮罩規則代碼及正整數版本。');
  }
  return {
    state: rule.state,
    resource_revision: rule.revision,
    agent_ids: identifierList(rule.agents, 'Agent 條件', 64),
    capabilities: identifierList(rule.capabilities, '能力條件', 64),
    order: rule.order || undefined,
    tool_allowlist: rule.restrictTools ? identifierList(rule.tools, '工具白名單', 64) : undefined,
    required_host_capabilities: rule.host.length ? rule.host : undefined,
    required_steps: rule.steps.length ? rule.steps.map(({ step_id, step_type, contract_revision, profile_id, profile_revision }) =>
      ({ step_id, step_type, contract_revision, profile_id, profile_revision })) : undefined,
  };
}

export function PolicyDraftForm({ settings, kind, reason, projects, versions, headingRef, disabled, onSave, onCancel }: {
  settings: PolicyRules; kind: ResourceKind; reason?: string; projects: ProjectOption[]; versions: ResourceOption[]; disabled: boolean;
  headingRef?: Ref<HTMLHeadingElement>;
  onSave: (settings: PolicyRules, reason: string) => void; onCancel: () => void;
}) {
  const formId = useId();
  const errorRef = useRef<HTMLParagraphElement>(null);
  const [baseline, setBaseline] = useState(() => readRule(settings.baseline));
  const [overrides, setOverrides] = useState(() => settings.project_overrides.map(({ rule, ...scope }) => ({ ...scope, rule: readRule(rule) })));
  const [platformCases, setPlatformCases] = useState(() => readPlatformCases(settings.platform_cases));
  const [choice, setChoice] = useState('');
  const [editing, setEditing] = useState('');
  const [clears, setClears] = useState(() => settings.clear_emergency_disable_ids.join(', '));
  const [error, setError] = useState<string>();
  const candidates = projects.map(policyProject).filter(project =>
    !overrides.some(override => policyProjectKey(override) === policyProjectKey(project)));
  const current = overrides.find(override => policyProjectKey(override) === editing);
  const names = policyProjectLabels(projects);
  const projectName = (id: string) => names.get(id) ?? id;
  const casesUnavailable = platformCaseAvailability(kind, { baseline, project_overrides: overrides });

  function validate(rule: RuleFields, project?: string) {
    try {
      return writeRule(rule, versions);
    } catch (cause) {
      setError(`${project ? projectName(project) : '平台基準'} · ${(cause as Error).message}`);
      if (project) setEditing(project);
      throw cause;
    }
  }

  return <form className="ag-stack policy-draft-form" method="post" aria-labelledby={formId} onSubmit={event => {
    event.preventDefault();
    const reason = field(new FormData(event.currentTarget), 'reason');
    if (disabled || !isIdentifier(reason)) return;
    let clear_emergency_disable_ids: string[];
    try {
      clear_emergency_disable_ids = identifierList(clears, '解除封鎖紀錄', 64);
    } catch (cause) {
      setError((cause as Error).message);
      requestAnimationFrame(() => errorRef.current?.focus());
      return;
    }
    try {
      const base = validate(baseline);
      const rules = overrides.map(({ rule, ...scope }) => ({ ...scope, rule: validate(rule, policyProjectKey(scope)) }));
      let platform_cases: PolicyRules['platform_cases'];
      try {
        platform_cases = casesUnavailable ? undefined : writePlatformCases(platformCases);
      } catch (cause) {
        setError((cause as Error).message);
        throw cause;
      }
      setError(undefined);
      onSave({ baseline: base, project_overrides: rules, clear_emergency_disable_ids, platform_cases }, reason);
    } catch {
      requestAnimationFrame(() => errorRef.current?.focus());
    }
  }}>
    <h3 id={formId} ref={headingRef} tabIndex={-1}>編輯政策草稿</h3>
    {error ? <p ref={errorRef} tabIndex={-1} className="ag-field-error" role="alert">{error}</p> : null}
    <fieldset className="policy-form-body" disabled={disabled} aria-labelledby={formId} onChange={() => setError(undefined)}>
      <RuleFieldsEditor label="平台基準" value={baseline} onChange={setBaseline} versions={versions} />
      <fieldset className="policy-rule-editor">
        <legend>Project 例外</legend>
        <p className="ag-hint">個別 Project 採用整條例外規則，其餘及新建 Project 沿用平台基準。</p>
        {overrides.length ? <ul className="policy-overrides">{overrides.map(override => {
          const id = policyProjectKey(override);
          const { rule } = override;
          return <li key={id}>
          <span><strong>{projectName(id)}</strong><PolicyStateBadge state={rule.state} />{rule.revision && rule.state !== 'blocked' ? `資源 v${rule.revision}` : null}</span>
          <div className="ag-actions">
            <Button compact disabled={editing === id} onClick={() => setEditing(id)} aria-label={`編輯 ${projectName(id)} 例外`}>編輯</Button>
            <Button compact variant="quiet" aria-label={`移除 ${projectName(id)} 例外`} onClick={() => {
              setOverrides(list => list.filter(item => policyProjectKey(item) !== id));
              if (editing === id) setEditing('');
            }}>移除</Button>
          </div>
        </li>;
        })}</ul> : null}
        {current ? <RuleFieldsEditor key={editing} label={`${projectName(editing)} 的規則`} value={current.rule} versions={versions}
          onChange={rule => setOverrides(list => list.map(item => policyProjectKey(item) === editing ? { ...item, rule } : item))} /> : null}
        {candidates.length && overrides.length < 256 ? <div className="policy-add-project">
          <Field label="選擇 Project">{control => <select {...control} name="new_project" value={choice} onChange={e => setChoice(e.currentTarget.value)}>
            <option value="">選擇要加入例外的 Project</option>
            {candidates.map(project => {
              const id = policyProjectKey(project);
              return <option key={id} value={id}>{projectName(id)}</option>;
            })}
          </select>}</Field>
          <Button disabled={!choice} onClick={() => {
            const scope = candidates.find(project => policyProjectKey(project) === choice);
            if (!scope) return;
            setOverrides(list => [...list, { ...scope, rule: readRule({ state: 'blocked' }) }]);
            setEditing(choice);
            setChoice('');
          }}>新增例外</Button>
        </div> : null}
      </fieldset>
      <PlatformCaseEditor cases={platformCases} unavailable={casesUnavailable} onChange={cases => {
        setError(undefined);
        setPlatformCases(cases);
      }} />
      <TextField label="解除緊急封鎖的紀錄 ID" name="clear_emergency_disable_ids" hint="選填，使用逗號分隔。發布前會驗證原封鎖範圍及替代規則。"
        value={clears} onChange={event => setClears(event.currentTarget.value)} autoCapitalize="none" spellCheck={false} />
      <TextField label="變更原因代碼" name="reason" hint={idHint} defaultValue={reason} required {...identifier} />
    </fieldset>
    <div className="ag-actions">
      <Button variant="primary" type="submit" disabled={disabled}>儲存政策草稿</Button>
      <Button disabled={disabled} onClick={onCancel}>取消編輯</Button>
    </div>
  </form>;
}

function RuleFieldsEditor({ label, value, onChange, versions }: {
  label: string; value: RuleFields; onChange: (value: RuleFields) => void; versions: ResourceOption[];
}) {
  const id = useId();
  const open = value.state !== 'blocked';
  const update = (change: Partial<RuleFields>) => onChange({ ...value, ...change });
  const fixed = versions.filter(version => version.status === 'published');
  return <fieldset className="policy-rule-editor">
    <legend>{label}</legend>
    <fieldset className="policy-state-field">
      <legend>政策狀態</legend>
      <div className="policy-state-options">{policyStates.map(state => <label className="admin-check" key={state}>
        <input type="radio" name={`${id}-state`} checked={value.state === state} value={state} onChange={() => update({ state })} />
        <span><strong>{stateLabels[state]}</strong><span className="ag-hint">{statesHelp[state]}</span></span>
      </label>)}</div>
    </fieldset>
    {open ? <>
      <div className="policy-fields">
        <Field label="固定資源版本" required>{control => <select {...control} name={`${id}-revision`} value={value.revision || ''}
          onChange={event => update({ revision: Number(event.currentTarget.value) })}>
          <option value="">選擇已發布版本</option>
          {value.revision && !fixed.some(version => version.ref.revision === value.revision) ?
            <option disabled value={value.revision}>v{value.revision}（目前無法選用）</option> : null}
          {fixed.map(version => <option key={version.ref.revision} value={version.ref.revision}>v{version.ref.revision} · {version.name}</option>)}
        </select>}</Field>
        <TextField label="載入順序" name={`${id}-order`} type="number" min={0} step={1} value={value.order}
          onChange={event => update({ order: Number(event.currentTarget.value) })} />
      </div>
      <fieldset className="policy-rule-editor">
        <legend>適用條件</legend>
        <p className="ag-hint">留空表示不限制該條件。兩欄都有值時，Agent 與能力需同時符合。</p>
        <div className="policy-fields">
          <TextField label="Agent ID" name={`${id}-agents`} hint="多個值用逗號分隔。" value={value.agents}
            onChange={event => update({ agents: event.currentTarget.value })} autoCapitalize="none" spellCheck={false} />
          <TextField label="能力代碼" name={`${id}-capabilities`} hint="多個值用逗號分隔。" value={value.capabilities}
            onChange={event => update({ capabilities: event.currentTarget.value })} autoCapitalize="none" spellCheck={false} />
        </div>
      </fieldset>
      <fieldset className="policy-rule-editor">
        <legend>執行限制與必要步驟</legend>
        <label className="admin-check"><input type="checkbox" name={`${id}-restrict-tools`} checked={value.restrictTools}
          onChange={event => update({ restrictTools: event.currentTarget.checked })} />限制可用工具</label>
        {value.restrictTools ? <TextField label="工具白名單" name={`${id}-tools`} hint="逗號分隔。開啟限制後留空會停用全部工具。" value={value.tools}
          onChange={event => update({ tools: event.currentTarget.value })} autoCapitalize="none" spellCheck={false} /> : null}
        <fieldset className="policy-state-field">
          <legend>宿主必要能力</legend>
          <div className="policy-host-options">{(Object.keys(hostCapabilityLabels) as HostCapability[]).map(capability => <label className="admin-check" key={capability}>
            <input type="checkbox" name={`${id}-host`} value={capability} checked={value.host.includes(capability)}
              onChange={event => update({ host: event.currentTarget.checked ? [...value.host, capability] : value.host.filter(item => item !== capability) })} />
            {hostCapabilityLabels[capability]}
          </label>)}</div>
        </fieldset>
        {value.steps.length ? <p className="ag-hint">遮罩步驟 v1 由 Gateway 執行。請指定部署方核准的遮罩規則與版本。</p> : null}
        {value.steps.length ? <ol className="policy-step-editor">{value.steps.map((step, index) => <li key={index}>
          <TextField label={`步驟 ${index + 1} 代碼`} name={`${id}-step-${index}`} required {...identifier} value={step.step_id}
            onChange={event => update({ steps: value.steps.map((item, position) => position === index ? { ...item, step_id: event.currentTarget.value } : item) })} />
          <TextField label={`步驟 ${index + 1} 遮罩規則代碼`} name={`${id}-step-profile-${index}`} required {...identifier} value={step.profile_id}
            onChange={event => update({ steps: value.steps.map((item, position) => position === index ? { ...item, profile_id: event.currentTarget.value } : item) })} />
          <TextField label={`步驟 ${index + 1} 規則版本`} name={`${id}-step-version-${index}`} required type="number" min={1} step={1} value={step.profile_revision || ''}
            onChange={event => update({ steps: value.steps.map((item, position) => position === index ? { ...item, profile_revision: Number(event.currentTarget.value) } : item) })} />
          <Button compact variant="quiet" aria-label={`移除步驟 ${index + 1}`} onClick={() => update({ steps: value.steps.filter((_, position) => position !== index) })}>移除</Button>
        </li>)}</ol> : null}
        {value.steps.length < 16 ? <div className="ag-actions"><Button compact onClick={() => update({ steps: [...value.steps, { step_id: '', step_type: 'redact_literals', contract_revision: 1, profile_id: '', profile_revision: 0 }] })}>新增必要步驟</Button></div> : null}
      </fieldset>
    </> : null}
  </fieldset>;
}
