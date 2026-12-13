import { useMemo } from 'react';
import { Field } from '@agent-gateway/ui';
import { emptyCatalogResources, refKey } from './agent-resource-config';
import type { AgentResourceDelegation, AgentResourceRef, AssignmentAgentResources, CatalogAgentResources } from './agent-resource-config';
import {
  InventoryReferencePicker, ManualSkillsField, ManualSkillValues, ReferenceField, ReferenceOptionPicker, ReferenceValues, useResourceInventory,
} from './agent-resource-controls';
import { useWorkspaceResourceOptions } from './agent-resource-preview';
import type { ResourcePreviewScope } from './agent-resource-preview';
import type { ResourceOption } from './agent-resource-reads';
import type { AdminRequest, AdminScope } from '../api';
import { ReadFeedback, TextAreaField } from '../components';

const catalogReferenceFields = [
  ['harness_refs', '平台 Harness 引用', 'harness'],
  ['allowed_harness_refs', '允許 Workspace 選用的 Harness', 'harness'],
  ['required_skill_refs', '必要 Skill', 'skill'],
  ['allowed_skill_refs', '允許 Workspace 選用的 Skill', 'skill'],
] as const;

export function CatalogResourceFields({ request, value, onChange }: {
  request: AdminRequest; value: CatalogAgentResources; onChange: (value: CatalogAgentResources) => void;
}) {
  const inventory = useResourceInventory(request);
  return <>
    <ReadFeedback resource={inventory} label="平台資源庫" />
    {catalogReferenceFields.map(([field, label, kind]) => <ReferenceField key={field} label={label}
      value={value[field]} onChange={refs => {
        if (field !== 'allowed_skill_refs') {
          onChange({ ...value, [field]: refs });
          return;
        }
        const allowed = new Set(refs.map(refKey));
        onChange({ ...value, allowed_skill_refs: refs, default_skill_refs: value.default_skill_refs.filter(ref => allowed.has(refKey(ref))) });
      }}>
      {add => inventory.data && !inventory.error ? <InventoryReferencePicker request={request} inventory={inventory}
        kind={kind} label={label} value={value[field]} onAdd={add} /> : null}
    </ReferenceField>)}
    <ReferenceField label="預設 Skill" value={value.default_skill_refs} onChange={refs => onChange({ ...value, default_skill_refs: refs })}>
      {add => <>
        <p className="ag-hint">Workspace 繼承這些固定版本。移除允許清單中的版本，也會移除同版預設。</p>
        {inventory.data && !inventory.error ? <InventoryReferencePicker request={request} inventory={inventory} kind="skill"
          label="預設 Skill" eligible={value.allowed_skill_refs} value={value.default_skill_refs} onAdd={add} /> : null}
      </>}
    </ReferenceField>
    <ManualSkillsField value={value.manual_skills} onChange={skills => onChange({ ...value, manual_skills: skills })} />
  </>;
}

export function CatalogResourceValues({ value }: { value: CatalogAgentResources }) {
  return <dl className="enterprise-values">
    {catalogReferenceFields.map(([field, label]) => <div key={field}><dt>{label}</dt><dd><ReferenceValues value={value[field]} /></dd></div>)}
    <div><dt>預設 Skill</dt><dd><ReferenceValues value={value.default_skill_refs} /></dd></div>
    <div><dt>手寫 Skill</dt><dd><ManualSkillValues value={value.manual_skills} /></dd></div>
  </dl>;
}

export function WorkspaceResourceFields({ request, scope, catalog = emptyCatalogResources, delegation, value, onChange }: {
  request: AdminRequest; scope: ResourcePreviewScope; catalog?: CatalogAgentResources; delegation: AgentResourceDelegation;
  value: AssignmentAgentResources; onChange: (value: AssignmentAgentResources) => void;
}) {
  // Keep the scope stable: a new object each render changes the inventory read and refetches forever.
  const projectScope = useMemo<Required<AdminScope>>(
    () => ({ workspace_id: scope.workspace, project_id: scope.project }), [scope.workspace, scope.project]);
  const resource = useWorkspaceResourceOptions(request, scope, true);
  const options = resource.error ? undefined : resource.data?.platform_options;
  const { harness_supplement: harness, select_approved_skills: platformSkills, use_project_skills: projectSkills, write_manual_skills: manual } = delegation;
  const inventory = useResourceInventory(request, projectScope, harness || projectSkills);
  const inherited = value.platform_skill_refs === null || !platformSkills;
  const platformRefs = value.platform_skill_refs ?? [];
  const defaults = optionReferences(options?.default_skill_refs, catalog.default_skill_refs);

  return <>
    <ReadFeedback resource={resource} label="平台引用選項" />
    {!scope.agentRevision ? <p className="ag-hint">取得公司 Agent 的生效版本後，即可查閱平台選項。</p> : null}
    <dl className="enterprise-values">
      <div><dt>必要平台 Skill</dt><dd><ReferenceValues value={optionReferences(options?.required_skill_refs, catalog.required_skill_refs)}
        options={options?.required_skill_refs} /></dd></div>
      {inherited ? <div><dt>繼承的預設平台 Skill</dt><dd><ReferenceValues value={defaults} options={options?.default_skill_refs} /></dd></div> : null}
    </dl>
    {harness ? <>
      <ReferenceField label="Workspace Harness 引用" value={value.harness_refs} options={options?.allowed_harness_refs}
        onChange={refs => onChange({ ...value, harness_refs: refs })}>
        {add => <>
          {options?.allowed_harness_refs ? <ReferenceOptionPicker label="平台 Harness 版本" options={options.allowed_harness_refs}
            value={value.harness_refs} onAdd={add} /> : null}
          <InventoryReferencePicker request={request} scope={projectScope} inventory={inventory} kind="harness"
            label="Project Harness" value={value.harness_refs} onAdd={add} />
        </>}
      </ReferenceField>
      <TextAreaField label="Workspace 手寫 Harness" name="manual_harness" rows={4} maxLength={32768}
        hint="加在領域指示之後。最多 32,768 個 UTF-8 位元組。" value={value.manual_harness}
        onChange={event => onChange({ ...value, manual_harness: event.currentTarget.value })} />
    </> : null}
    {platformSkills ? <>
      <Field label="平台 Skill 版本選擇"
        hint="自行選擇時可留空，代表明確選用零個選用版本。公司必要 Skill 仍會生效。">
        {control => <select {...control} name="platform_skill_selection" value={inherited ? 'inherit' : 'explicit'}
          onChange={event => onChange({ ...value, platform_skill_refs: event.currentTarget.value === 'inherit' ? null : [] })}>
          <option value="inherit">繼承平台預設</option>
          <option value="explicit">自行選擇版本</option>
        </select>}
      </Field>
      {!inherited ? <ReferenceField label="選用的平台 Skill" value={platformRefs} options={options?.allowed_skill_refs}
        onChange={refs => onChange({ ...value, platform_skill_refs: refs })}>
        {add => options?.allowed_skill_refs ? <ReferenceOptionPicker label="平台 Skill 版本" options={options.allowed_skill_refs}
          value={platformRefs} onAdd={add} /> : null}
      </ReferenceField> : null}
    </> : null}
    {projectSkills ? <ReferenceField label="Project Skill 引用" value={value.project_skill_refs}
      onChange={refs => onChange({ ...value, project_skill_refs: refs })}>
      {add => <InventoryReferencePicker request={request} scope={projectScope} inventory={inventory} kind="skill"
        label="Project Skill" value={value.project_skill_refs} onAdd={add} />}
    </ReferenceField> : null}
    {manual ? <ManualSkillsField value={value.manual_skills} onChange={skills => onChange({ ...value, manual_skills: skills })} /> : null}
    {!harness && !platformSkills && !projectSkills && !manual ? <p className="ag-hint">目前未委派 Harness 或 Skill 資源自訂。</p> : null}
  </>;
}

function optionReferences(options: ResourceOption[] | undefined, saved: AgentResourceRef[]) {
  return options?.map(option => option.ref) ?? saved;
}
