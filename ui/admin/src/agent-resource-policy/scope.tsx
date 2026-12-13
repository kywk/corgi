import { useId, useState } from 'react';
import { Button, DataTable, Field } from '@agent-gateway/ui';
import { field, idHint, identifier, isIdentifier, TextField } from '../components';
import type { useAdminRead } from '../components';
import type { ResourceOption } from '../agent-resources/agent-resource-reads';
import type { ProjectOption } from '../enterprise/model';
import { agentResourcesHref } from '../routes';
import { policyProject, policyProjectKey, policyProjectLabels } from './api';
import type { PolicyRule, PolicyRules, PolicyState, PublishedPolicy } from './api';
import { PolicyFailure, PolicyReadFeedback, RuleDetails, stateLabels } from './presentation';

interface ScopeEditing {
  original: PolicyRules;
  versions: ResourceOption[];
  pending: boolean;
  disabled: boolean;
  failure: unknown;
  onChange: (settings: PolicyRules) => void;
  onSave: (reason: string) => void;
  onCancel: () => void;
  onReload?: () => void;
  onAdvanced: () => void;
}

export function ProjectPolicyScope({ policy, settings, projects, readOnly, edit }: {
  policy: PublishedPolicy; settings: PolicyRules; projects: ReturnType<typeof useAdminRead<ProjectOption[]>>;
  readOnly: boolean; edit?: ScopeEditing;
}) {
  const title = useId();
  const formId = useId();
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('');
  const projectList = projects.failure ? [] : projects.data ?? [];
  const names = policyProjectLabels(projectList);
  const projectScopes = new Map(projectList.map(project => {
    const scope = policyProject(project);
    return [policyProjectKey(scope), scope];
  }));
  const current = new Map(policy.settings.project_overrides.map(override => [policyProjectKey(override), override]));
  const candidate = new Map(settings.project_overrides.map(override => [policyProjectKey(override), override]));
  const saved = new Map((edit?.original ?? policy.settings).project_overrides.map(override => [policyProjectKey(override), override]));
  const ids = [...new Set([...names.keys(), ...current.keys(), ...candidate.keys()])];
  const term = search.trim().toLocaleLowerCase('zh-TW');
  const rows = ids.filter(id => (names.get(id) ?? id).toLocaleLowerCase('zh-TW').includes(term) &&
    (!status || (current.get(id)?.rule ?? policy.settings.baseline).state === status));
  const versions = edit?.versions.filter(option => option.status === 'published') ?? [];
  const latest = versions[0]?.ref.revision;
  const updateState = (state: PolicyState, template: PolicyRule): PolicyRule => state === 'blocked' ? { state } : {
    ...template, state, resource_revision: template.resource_revision ?? latest,
    agent_ids: template.agent_ids ?? [], capabilities: template.capabilities ?? [],
  };

  function setProjectRule(projectId: string, rule?: PolicyRule) {
    const scope = projectScopes.get(projectId);
    if (!scope) return;
    if (rule) candidate.set(projectId, { ...scope, rule });
    else candidate.delete(projectId);
    edit?.onChange({ ...settings, project_overrides: [...candidate.values()] });
  }

  const baseline = settings.baseline;
  const baselineChanged = !samePolicyRule(policy.settings.baseline, baseline);
  return <section className="ag-panel policy-scope" aria-labelledby={title}>
    <header className="policy-scope-header">
      <div className="policy-scope-default">
        <h3 id={title}>預設規則</h3>
        {edit ? <>
          <select className="ag-input" aria-label="預設開放方式" name="baseline" form={formId} value={baseline.state} disabled={edit.disabled}
            onChange={event => edit.onChange({ ...settings, baseline: updateState(event.currentTarget.value as PolicyState,
              baseline.state === 'blocked' ? edit.original.baseline : baseline) })}>
            <StateOptions canOpen={Boolean(latest)} />
          </select>
          {baseline.state !== 'blocked' ? <VersionSelect label="預設固定資源版本" value={baseline.resource_revision} versions={versions}
            form={formId} disabled={edit.disabled}
            onChange={resource_revision => edit.onChange({ ...settings, baseline: { ...baseline, resource_revision } })} /> : null}
        </> : <strong>{ruleLabel(baseline)}</strong>}
        <span className="ag-hint">{policy.revision ? `生效政策 v${policy.revision}` : '尚未發布政策'}</span>
        {baselineChanged ? <span className="policy-current">目前為{ruleLabel(policy.settings.baseline)}</span> : null}
      </div>
      {edit && !edit.pending ? <Button compact variant="quiet" disabled={edit.disabled} onClick={edit.onAdvanced}>進階設定</Button> : null}
    </header>
    <RuleDetails rule={baseline} />
    {readOnly ? <p className="ag-hint policy-scope-note">使用具名平台管理者帳號登入後即可調整開放方式。</p> : null}
    <PolicyReadFeedback read={projects} label="Project 清單" />
    {ids.length ? <>
      <search className="policy-scope-filters" aria-label="篩選 Project 適用規則">
        <Field label="找 Project">{control => <input {...control} name="project_search" type="search" value={search}
          onChange={event => setSearch(event.currentTarget.value)} />}</Field>
        <Field label="已發布的開放方式">{control => <select {...control} name="project_state" value={status}
          onChange={event => setStatus(event.currentTarget.value)}>
          <option value="">全部狀態</option>
          <StateOptions canOpen />
        </select>}</Field>
      </search>
      {rows.length ? <DataTable className="policy-table policy-scroll-rows policy-scope-table" caption="可見 Project 設定範圍">
        <thead><tr><th scope="col">Project</th><th scope="col">開放方式</th><th scope="col">固定資源版本</th></tr></thead>
        <tbody>{rows.map(id => {
          const name = names.get(id) ?? id;
          const rule = candidate.get(id)?.rule;
          const live = current.get(id)?.rule;
          const effective = rule ?? baseline;
          const published = live ?? policy.settings.baseline;
          const changed = Boolean(rule) !== Boolean(live) || !samePolicyRule(effective, published);
          return <tr key={id} className={changed ? 'policy-scope-changed' : undefined}>
            <th scope="row">{projectScopes.has(id) ? <a className="admin-row-link" href={agentResourcesHref(projectScopes.get(id))}>{name}</a> : name}
              {rule ? <RuleDetails rule={rule} /> : null}</th>
            <td>
              {edit && names.has(id) ? <select className="ag-input" aria-label={`開放方式 · ${name}`} name={`rule-${id}`} form={formId}
                value={rule?.state ?? 'inherit'}
                disabled={edit.disabled} onChange={event => {
                  const value = event.currentTarget.value as PolicyState | 'inherit';
                  const initial = saved.get(id)?.rule;
                  const template = rule?.resource_revision ? rule : initial?.resource_revision ? initial : baseline;
                  setProjectRule(id, value === 'inherit' ? undefined : updateState(value, template));
                }}>
                <option value="inherit">沿用預設（{stateLabels[baseline.state]}）</option>
                <StateOptions canOpen={Boolean(latest)} />
              </select> : <span className={rule ? undefined : 'ag-hint'}>{rule ? stateLabels[rule.state] : `沿用預設（${stateLabels[baseline.state]}）`}</span>}
              {changed ? <span className="policy-current">目前為{live ? ruleLabel(live) : `沿用預設（${ruleLabel(published)}）`}</span> : null}
            </td>
            <td>{effective.state !== 'blocked' ? rule && edit && names.has(id) ?
              <VersionSelect label={`固定資源版本 · ${name}`} value={rule.resource_revision} versions={versions} form={formId} disabled={edit.disabled}
                onChange={resource_revision => setProjectRule(id, { ...rule, resource_revision })} />
              : `v${effective.resource_revision}` : null}</td>
          </tr>;
        })}</tbody>
      </DataTable> : <div className="policy-inline"><p className="ag-hint">沒有符合條件的 Project。</p>
        <Button compact onClick={() => { setSearch(''); setStatus(''); }}>清除篩選</Button></div>}
    </> : projects.data ? <p className="ag-hint">此身分目前看不到個別 Project。</p> : null}
    {edit?.pending ? <form id={formId} className="policy-scope-save" method="post" aria-label="儲存 Project 開放範圍" onSubmit={event => {
      event.preventDefault();
      const reason = field(new FormData(event.currentTarget), 'reason');
      if (!edit.disabled && isIdentifier(reason)) edit.onSave(reason);
    }}>
      <PolicyFailure failure={edit.failure} reload={edit.onReload} />
      <div className="policy-scope-save-fields">
        <TextField label="變更原因代碼" name="reason" hint={idHint} required {...identifier} disabled={edit.disabled} />
        <div className="ag-actions"><Button variant="primary" type="submit" disabled={edit.disabled}>儲存政策草稿</Button>
          <Button disabled={edit.disabled && !edit.onReload} onClick={edit.onCancel}>取消變更</Button></div>
      </div>
    </form> : null}
  </section>;
}

function StateOptions({ canOpen }: { canOpen: boolean }) {
  return Object.entries(stateLabels).map(([value, label]) => <option key={value} value={value} disabled={!canOpen && value !== 'blocked'}>{label}</option>);
}

function VersionSelect({ label, value, versions, form, disabled, onChange }: {
  label: string; value?: number; versions: ResourceOption[]; form: string; disabled: boolean; onChange: (version: number) => void;
}) {
  const id = useId();
  return <select className="ag-input" name={id} aria-label={label} form={form} value={value ?? ''} required disabled={disabled}
    onChange={event => onChange(Number(event.currentTarget.value))}>
    {!value ? <option value="" disabled>選擇版本</option> : null}
    {value && !versions.some(option => option.ref.revision === value) ? <option value={value} disabled>v{value}（無法選用）</option> : null}
    {versions.map(({ ref }) => <option key={ref.revision} value={ref.revision}>v{ref.revision}</option>)}
  </select>;
}

function ruleLabel(rule: PolicyRule) {
  return rule.resource_revision ? `${stateLabels[rule.state]} · v${rule.resource_revision}` : stateLabels[rule.state];
}

export function samePolicyRule(before?: PolicyRule, after?: PolicyRule) {
  const comparable = (rule?: PolicyRule) => rule && [rule.state, rule.resource_revision, rule.order ?? 0,
    [...(rule.agent_ids ?? [])].sort(), [...(rule.capabilities ?? [])].sort(), rule.tool_allowlist?.slice().sort(),
    [...(rule.required_host_capabilities ?? [])].sort(), rule.required_steps?.map(step =>
      [step.step_id, step.step_type, step.contract_revision, step.profile_id, step.profile_revision]) ?? []];
  return JSON.stringify(comparable(before)) === JSON.stringify(comparable(after));
}

export function changedPolicyScope(before: PolicyRules, after: PolicyRules) {
  const earlier = new Map(before.project_overrides.map(override => [policyProjectKey(override), override]));
  const candidate = new Map(after.project_overrides.map(override => [policyProjectKey(override), override]));
  const ids = [...new Set([...earlier.keys(), ...candidate.keys()])].filter(id => !samePolicyRule(earlier.get(id)?.rule, candidate.get(id)?.rule));
  return { earlier, candidate, ids, baseline: !samePolicyRule(before.baseline, after.baseline) };
}
