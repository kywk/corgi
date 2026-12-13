import { useId, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { Field } from '@agent-gateway/ui';
import { delegatedResources, delegationKeys, delegationLabels, emptyAssignmentResources, noResourceDelegation } from './agent-resources/agent-resource-config';
import type { AgentResourceRef } from './agent-resources/agent-resource-config';
import { ResourceDisclosure } from './agent-resources/agent-resource-controls';
import { WorkspaceResourceFields } from './agent-resources/agent-resource-fields';
import { WorkspaceResourcePreview } from './agent-resources/agent-resource-preview';
import type { ResourcePreviewTarget } from './agent-resources/agent-resource-reads';
import type { AdminRequest, AgentCustomization, CompanyAgent, WorkspaceAssignmentSettings } from './api';
import { AdminForm, field, identifier, IdentifierList, TextAreaField, TextField } from './components';
import { assignmentPlatformCaseRefs, PlatformCaseMountLinks, platformCaseProblem } from './agent-resources/platform-case-links';
import { platformCaseLocation } from './agent-resources/platform-case-problems';

const inheritedCustomization: AgentCustomization = { domain_instructions: '', skills: null };
const noSkills: string[] = [];

export function WorkspaceAssignmentForm({ title, submit, mode, target, request, agent, assignmentRevision, initial, live = initial,
  onSave, onCancel, release, children }: {
  title: string; submit: string; mode: 'delegation' | 'customization' | 'both'; target: ResourcePreviewTarget;
  request?: AdminRequest; agent?: CompanyAgent; assignmentRevision?: number;
  initial?: WorkspaceAssignmentSettings; live?: WorkspaceAssignmentSettings;
  onSave: (settings: WorkspaceAssignmentSettings, reason: string) => Promise<void>; onCancel: () => void;
  release?: { reason?: string }; children?: ReactNode;
}) {
  const { customization = inheritedCustomization } = initial ?? {};
  const approved = agent?.skills ?? noSkills;
  const [allowed, setAllowed] = useState(initial?.allow_project_customization ?? false);
  const [delegation, setDelegation] = useState(initial?.agent_resource_delegation ?? noResourceDelegation);
  const [inherit, setInherit] = useState(customization.skills === null);
  const [selected, setSelected] = useState(customization.skills ?? noSkills);
  const [domain, setDomain] = useState(customization.domain_instructions);
  const [resources, setResources] = useState(customization.agent_resources);
  const [submittedRefs, setSubmittedRefs] = useState<AgentResourceRef[]>([]);
  const hintId = useId();

  const effective = allowed ? delegation : noResourceDelegation;
  const customize = allowed && mode !== 'delegation';
  const includeDelegation = Boolean(initial?.agent_resource_delegation || delegationKeys.some(key => effective[key]) ||
    !allowed && (initial?.customization.agent_resources || live?.customization.agent_resources || live?.agent_resource_delegation));
  const candidate = useMemo<WorkspaceAssignmentSettings>(() => ({
    allow_project_customization: allowed,
    ...(includeDelegation ? { agent_resource_delegation: effective } : {}),
    customization: allowed ? {
      domain_instructions: effective.write_domain_instructions ? domain : '',
      skills: inherit ? null : customize && agent ? approved.filter(skill => selected.includes(skill)) : selected,
      ...(resources ? { agent_resources: delegatedResources(resources, effective) } : {}),
    } : inheritedCustomization,
  }), [allowed, includeDelegation, effective, domain, inherit, customize, agent, approved, selected, resources]);
  const scope = { ...target, agentRevision: agent?.revision, assignmentRevision };
  const clearing = Boolean((live?.allow_project_customization || initial?.allow_project_customization) && !allowed);
  const revoked = delegationKeys.filter(key => !effective[key] &&
    (live?.agent_resource_delegation?.[key] || initial?.agent_resource_delegation?.[key]));
  const clearingResources = clearing && includeDelegation;
  const apply = release ? '發布草稿' : '儲存設定';

  return <AdminForm title={title} submit={submit} focusOnMount onCancel={onCancel}
    onSave={data => {
      setSubmittedRefs(assignmentPlatformCaseRefs(candidate.customization.agent_resources));
      return onSave(candidate, field(data, 'change_reason_code'));
    }} failureDetails={failure => {
      const problem = platformCaseProblem(failure);
      if (!problem) return null;
      const location = platformCaseLocation(problem.field);
      return <>
        {location ? <p>{location}</p> : null}
        <PlatformCaseMountLinks scope={{ workspace_id: target.workspace, project_id: target.project }} refs={submittedRefs} problem={problem} />
      </>;
    }}>
    {children}
    {release ? <TextField label="變更原因代碼" name="change_reason_code" required defaultValue={release.reason} {...identifier} /> : null}
    {mode !== 'customization' ? <div className="ag-stack">
      <label className="admin-check">
        <input type="checkbox" name="allow_project_customization" checked={allowed} aria-describedby={hintId}
          onChange={event => setAllowed(event.currentTarget.checked)} />
        允許 Project 自訂
      </label>
      <p id={hintId} role="status" className={clearing ? 'agent-delegation-warning' : 'ag-hint'}>{clearing
        ? `${release ? '發布這份草稿' : apply}後，會清除 Workspace 的領域指示和 Skill 覆寫，並恢復沿用公司 Skill。`
        : '開啟後，Project 可選用公司核准的 Skill，並編輯獲分項委派的資源。'}</p>
      {clearingResources ? <p className="agent-delegation-warning" role="status">分項委派也會關閉，並清除 Workspace 的引用與手寫資源。</p> : null}
      {request ? <ResourceDisclosure label="資源分項委派">
        <fieldset className="admin-options" disabled={!allowed}>
          <legend>允許 Project 執行</legend>
          {delegationKeys.map(key => <label key={key} className="admin-check">
            <input type="checkbox" name={key} checked={effective[key]}
              onChange={event => setDelegation({ ...delegation, [key]: event.currentTarget.checked })} />
            {delegationLabels[key]}
          </label>)}
        </fieldset>
        {!allowed ? <p className="ag-hint">開啟「允許 Project 自訂」後即可設定分項委派。</p> : null}
      </ResourceDisclosure> : null}
      {allowed && revoked.length ? <p className="agent-delegation-warning" role="status">
        {apply}後，會清除已撤回項目的自訂（{revoked.map(key => delegationLabels[key]).join('、')}）。
        {revoked.includes('select_approved_skills') ? '平台 Skill 將改為繼承預設。' : ''}
      </p> : null}
    </div> : null}
    {customize && agent ? <>
      {effective.write_domain_instructions ? <TextAreaField label="領域指示" name="domain_instructions" rows={5}
        maxLength={32768} value={domain} onChange={event => setDomain(event.currentTarget.value)}
        hint="領域指示與平台 Harness 一同生效。留白可清除領域指示。" /> : null}
      <Field label="Skill 設定">{control => <select {...control} name="skills_mode" value={inherit ? 'inherit' : 'select'}
        onChange={event => setInherit(event.currentTarget.value === 'inherit')}>
        <option value="inherit">沿用平台 Skill</option>
        <option value="select">自訂 Skill 選擇</option>
      </select>}</Field>
      <fieldset className="admin-options" hidden={inherit} disabled={inherit}>
        <legend>核准 Skill</legend>
        {approved.length ? <>
          <p className="ag-hint">全部取消勾選時，此 Workspace 明確選用零個 Skill。</p>
          {approved.map(skill => <label className="admin-check" key={skill}>
            <input type="checkbox" name="skills" value={skill} checked={selected.includes(skill)}
              onChange={event => setSelected(event.currentTarget.checked ? [...selected, skill] : selected.filter(item => item !== skill))} />
            <code>{skill}</code>
          </label>)}
        </> : <p className="ag-hint">目前無核准 Skill。</p>}
      </fieldset>
      {inherit ? <IdentifierList values={approved} /> : null}
    </> : null}
    {customize && request ? <ResourceDisclosure label="自訂 Harness 引用與文字 Skill">
      <WorkspaceResourceFields request={request} scope={scope} catalog={agent?.agent_resources} delegation={effective}
        value={resources ?? emptyAssignmentResources} onChange={setResources} />
    </ResourceDisclosure> : null}
    {request && target.agent ? <WorkspaceResourcePreview request={request} scope={scope} assignment={candidate} /> : null}
  </AdminForm>;
}
