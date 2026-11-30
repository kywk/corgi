import { useId, useState } from 'react';
import type { ReactNode } from 'react';
import { Field } from '@agent-gateway/ui';
import type { WorkspaceAgentAssignment } from './api';
import { AdminForm, field, identifier, IdentifierList, TextAreaField, TextField } from './components';

export function AssignmentDelegationField({ allow = false, live = allow, release = false, renderPreview }: {
  allow?: boolean; live?: boolean; release?: boolean; renderPreview?: (enabled: boolean) => ReactNode;
}) {
  const hintId = useId();
  const [enabled, setEnabled] = useState(allow);
  const clearing = (live || allow) && !enabled;
  return <div>
    <label className="admin-check">
      <input type="checkbox" name="allow_project_customization" checked={enabled} aria-describedby={hintId}
        onChange={event => setEnabled(event.currentTarget.checked)} />
      允許 Project 自訂
    </label>
    <p id={hintId} role="status" className={clearing ? 'agent-delegation-warning' : 'ag-hint'}>{clearing
      ? `${release ? '發布這份草稿' : '儲存設定'}後，會清除 Workspace 的領域指示和 Skill 覆寫，並恢復沿用公司 Skill。`
      : '委派開啟後，Project 可設定領域指示及選用公司核准的 Skill。'}</p>
    {renderPreview?.(enabled)}
  </div>;
}

export function CustomizeAgentForm({ assignment, onSave, onCancel, release }: {
  assignment: WorkspaceAgentAssignment;
  onSave: (customization: WorkspaceAgentAssignment['customization'], reason: string) => Promise<void>; onCancel: () => void;
  release?: { reason?: string };
}) {
  const { customization } = assignment;
  const approved = assignment.agent.skills ?? [];
  const [inherit, setInherit] = useState(customization.skills === null);

  return <AdminForm title={`編輯 ${assignment.agent_id} 的專案自訂`} submit={release ? '儲存草稿' : '儲存專案自訂'} focusOnMount
    onCancel={onCancel} onSave={data => onSave({
      domain_instructions: field(data, 'domain_instructions'), skills: inherit ? null : data.getAll('skills').map(String),
    }, field(data, 'change_reason_code'))}>
    {release ? <TextField label="變更原因代碼" name="change_reason_code" required defaultValue={release.reason} {...identifier} /> : null}
    <TextAreaField label="領域指示" name="domain_instructions" rows={5} maxLength={32768} defaultValue={customization.domain_instructions}
      hint="領域指示與平台 Harness 一同生效。留白可清除領域指示。" />
    <Field label="Skill 設定">{control => <select {...control} value={inherit ? 'inherit' : 'select'}
      onChange={event => setInherit(event.currentTarget.value === 'inherit')}>
      <option value="inherit">沿用平台 Skill</option>
      <option value="select">自訂 Skill 選擇</option>
    </select>}</Field>
    <fieldset className="admin-options" hidden={inherit} disabled={inherit}>
      <legend>核准 Skill</legend>
      {approved.length ? <>
        <p className="ag-hint">全部取消勾選時，此 Workspace 明確選用零個 Skill。</p>
        {approved.map(skill => <label className="admin-check" key={skill}>
          <input type="checkbox" name="skills" value={skill} defaultChecked={customization.skills?.includes(skill)} />
          <code>{skill}</code>
        </label>)}
      </> : <p className="ag-hint">目前無核准 Skill。</p>}
    </fieldset>
    {inherit ? <IdentifierList values={approved} /> : null}
  </AdminForm>;
}
