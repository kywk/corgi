import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, Field, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, Workspace, WorkspaceAgentAssignment } from './api';
import { CompanyAgentStatus } from './company-agents';
import { AdminForm, field, IdentifierList, Panel, ReadFeedback, TextAreaField, useAdminRead } from './components';
import { projectHref } from './routes';

export function ProjectAgents({ client, projectId, platformAdmin }: { client: AdminClient; projectId: string; platformAdmin: boolean }) {
  const workspaces = useAdminRead(useCallback(signal => client.workspaces(projectId, signal), [client, projectId]));
  const [workspaceId, setWorkspaceId] = useState('');
  const selected = workspaces.data?.find(workspace => workspace.id === workspaceId) ?? workspaces.data?.[0];

  return <>
    <ReadFeedback resource={workspaces} label="Workspace" />
    {selected && !workspaces.error ? <>
      <div className="admin-filter">
        <Field label="Workspace">{control => <select {...control} value={selected.id} onChange={event => setWorkspaceId(event.currentTarget.value)}>
          {workspaces.data?.map(workspace => <option key={workspace.id} value={workspace.id}>
            {workspace.name} · {workspace.id}{workspace.enabled ? '' : '（已停用）'}
          </option>)}
        </select>}</Field>
      </div>
      <WorkspaceAssignments key={selected.id} client={client} workspace={selected} platformAdmin={platformAdmin} />
    </> : workspaces.data && !workspaces.error ? <EmptyState title="尚未綁定 Workspace"
      action={<a href={projectHref(projectId, 'workspaces')}>前往 Workspace 設定</a>} /> : null}
  </>;
}

type AssignmentEditor = { kind: 'assign' } | { kind: 'delegation' | 'customize' | 'revoke'; assignment: WorkspaceAgentAssignment };

function WorkspaceAssignments({ client, workspace, platformAdmin }: { client: AdminClient; workspace: Workspace; platformAdmin: boolean }) {
  const { project_id: projectId, id: workspaceId } = workspace;
  const resource = useAdminRead(useCallback(signal => client.workspaceAgents(projectId, workspaceId, signal), [client, projectId, workspaceId]));
  const [editor, setEditor] = useState<AssignmentEditor>();
  const [message, setMessage] = useState('');
  const locked = Boolean(editor || resource.loading || resource.error);

  function open(next: AssignmentEditor) {
    setMessage('');
    setEditor(next);
  }

  function finish(message: string) {
    setEditor(undefined);
    setMessage(message);
    resource.reload();
  }

  async function assign(agentId: string, allow: boolean) {
    const saved = await client.assignCompanyAgent(projectId, workspaceId, agentId, allow);
    finish(editor?.kind === 'assign' ? `已分配「${saved.agent.name}」。` : `已儲存「${saved.agent.name}」的委派設定。`);
  }

  return <Panel title="Agent 分配" flush actions={<div className="ag-actions">
    <Button compact disabled={Boolean(editor || resource.loading)} onClick={() => { setMessage(''); resource.reload(); }}>重新整理</Button>
    {platformAdmin ? <Button compact variant="primary" disabled={locked} onClick={() => open({ kind: 'assign' })}>分配公司 Agent</Button> : null}
  </div>}>
    {resource.error || (resource.loading && !resource.data) ? <div className="ag-panel-body"><ReadFeedback resource={resource} label="Agent 分配" /></div> : null}
    {message ? <p className="admin-table-feedback admin-success" role="status">{message}</p> : null}
    {editor ? <div className="ag-panel-body admin-inline-editor">
      {editor.kind === 'assign' ? <AssignAgentForm client={client} assignments={resource.data ?? []} onSave={assign} onCancel={() => setEditor(undefined)} /> : null}
      {editor.kind === 'delegation' ? <AdminForm title={`設定 ${editor.assignment.agent_id} 的委派`} submit="儲存委派設定" focusOnMount
        onCancel={() => setEditor(undefined)} onSave={data => assign(editor.assignment.agent_id, data.has('allow_project_customization'))}>
        <DelegationOption allow={editor.assignment.allow_project_customization} />
      </AdminForm> : null}
      {editor.kind === 'customize' ? <CustomizeAgentForm assignment={editor.assignment} onCancel={() => setEditor(undefined)} onSave={async customization => {
        const saved = await client.customizeCompanyAgent(projectId, workspaceId, editor.assignment.agent_id, customization);
        finish(`已儲存「${saved.agent.name}」的專案自訂。`);
      }} /> : null}
      {editor.kind === 'revoke' ? <div className="admin-confirm">
        <AdminForm title="撤銷 Agent 分配" submit="確認撤銷分配" danger focusOnMount onCancel={() => setEditor(undefined)} onSave={async () => {
          await client.revokeCompanyAgent(projectId, workspaceId, editor.assignment.agent_id);
          finish(`已撤銷「${editor.assignment.agent.name}」的分配。`);
        }}>
          <p>「{workspace.name}」將無法再使用「{editor.assignment.agent.name}」。</p>
        </AdminForm>
      </div> : null}
    </div> : null}
    {resource.data?.length ? <DataTable caption="Workspace 已分配的 Agent" className="admin-assignment-table">
      <thead><tr><th scope="col">Agent</th><th scope="col">目錄狀態</th><th scope="col">專案自訂</th><th scope="col">操作</th></tr></thead>
      <tbody>{resource.data.map(assignment => <tr key={assignment.agent_id}>
        <th scope="row">{assignment.agent.name}<code className="admin-subline">{assignment.agent_id}</code></th>
        <td><CompanyAgentStatus enabled={assignment.agent.enabled} /></td>
        <td><StatusBadge tone={assignment.allow_project_customization ? 'active' : 'neutral'}>
          {assignment.allow_project_customization ? '開放自訂' : '平台設定'}
        </StatusBadge></td>
        <td><div className="ag-actions">
          {assignment.allow_project_customization ? <Button compact disabled={locked} aria-label={`編輯 ${assignment.agent_id} 的專案自訂`}
            onClick={() => open({ kind: 'customize', assignment })}>編輯自訂</Button> : null}
          {platformAdmin ? <>
            <Button compact disabled={locked} aria-label={`設定 ${assignment.agent_id} 的委派`}
              onClick={() => open({ kind: 'delegation', assignment })}>設定委派</Button>
            <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${assignment.agent_id} 的分配`}
              onClick={() => open({ kind: 'revoke', assignment })}>撤銷分配</Button>
          </> : null}
        </div><AssignmentSettings assignment={assignment} /></td>
      </tr>)}</tbody>
    </DataTable> : resource.data && !editor ? <EmptyState title="這個 Workspace 尚未分配 Agent"
      text={platformAdmin ? '從公司 Agent 目錄選擇要分配的項目。' : '請聯絡平台管理者以取得 Agent 分配。'} heading="h3" /> : null}
  </Panel>;
}

function DelegationOption({ allow = false }: { allow?: boolean }) {
  return <div>
    <label className="admin-check"><input type="checkbox" name="allow_project_customization" defaultChecked={allow} />允許 Project 自訂</label>
    <p className="ag-hint">開放領域指示與核准 Skill 的選擇。關閉委派會清除已儲存的自訂設定。</p>
  </div>;
}

function AssignAgentForm({ client, assignments, onSave, onCancel }: {
  client: AdminClient; assignments: WorkspaceAgentAssignment[];
  onSave: (id: string, allow: boolean) => Promise<void>; onCancel: () => void;
}) {
  const catalog = useAdminRead(client.companyAgents);
  const assigned = new Set(assignments.map(assignment => assignment.agent_id));
  const candidates = catalog.data?.filter(agent => !assigned.has(agent.id));
  if (catalog.error || !candidates?.length) return <div className="ag-stack">
    <ReadFeedback resource={catalog} label="公司 Agent 目錄" />
    {candidates && !catalog.error ? <p>{catalog.data?.length ? '這個 Workspace 已分配目錄中的所有 Agent。' : '請先在目錄新增公司 Agent。'}</p> : null}
    <div className="ag-actions"><Button onClick={onCancel}>取消</Button><a href="#company-agents">前往公司 Agent 目錄</a></div>
  </div>;

  return <AdminForm title="新增 Workspace 分配" submit="儲存分配" focusOnMount
    onCancel={onCancel} onSave={data => onSave(field(data, 'agent_id'), data.has('allow_project_customization'))}>
    <Field label="公司 Agent" required>{control => <select {...control} name="agent_id" defaultValue="">
      <option value="" disabled>選擇公司 Agent</option>
      {candidates.map(agent => <option key={agent.id} value={agent.id}>
        {agent.name} · {agent.id}{agent.enabled ? '' : '（已停用）'}
      </option>)}
    </select>}</Field>
    <DelegationOption />
  </AdminForm>;
}

function CustomizeAgentForm({ assignment, onSave, onCancel }: {
  assignment: WorkspaceAgentAssignment;
  onSave: (customization: WorkspaceAgentAssignment['customization']) => Promise<void>; onCancel: () => void;
}) {
  const { customization } = assignment;
  const approved = assignment.agent.skills ?? [];
  const [inherit, setInherit] = useState(customization.skills === null);

  return <AdminForm title={`編輯 ${assignment.agent_id} 的專案自訂`} submit="儲存專案自訂" focusOnMount
    onCancel={onCancel} onSave={data => onSave({
      domain_instructions: field(data, 'domain_instructions'), skills: inherit ? null : data.getAll('skills').map(String),
    })}>
    <TextAreaField label="領域指示" name="domain_instructions" rows={5} maxLength={32768} defaultValue={customization.domain_instructions}
      hint="領域指示與平台 Harness 一同生效。" />
    <Field label="Skill 設定">{control => <select {...control} value={inherit ? 'inherit' : 'select'}
      onChange={event => setInherit(event.currentTarget.value === 'inherit')}>
      <option value="inherit">沿用平台 Skill</option>
      <option value="select">自訂 Skill 選擇</option>
    </select>}</Field>
    <fieldset className="admin-options" hidden={inherit} disabled={inherit}>
      <legend>核准 Skill</legend>
      {approved.length ? <>
        <p className="ag-hint">全部取消勾選即可停用此分配的所有 Skill。</p>
        {approved.map(skill => <label className="admin-check" key={skill}>
          <input type="checkbox" name="skills" value={skill} defaultChecked={customization.skills?.includes(skill)} />
          <code>{skill}</code>
        </label>)}
      </> : <p className="ag-hint">目前無核准 Skill。</p>}
    </fieldset>
    {inherit ? <IdentifierList values={approved} /> : null}
  </AdminForm>;
}

function AssignmentSettings({ assignment }: { assignment: WorkspaceAgentAssignment }) {
  const { agent, customization } = assignment;
  const skills = customization.skills ?? agent.skills;
  return <details className="admin-details admin-assignment-settings">
    <summary>檢視設定</summary>
    <dl>
      <div><dt>平台 Harness</dt><dd>{agent.harness || '未設定'}</dd></div>
      <div><dt>領域指示</dt><dd>{customization.domain_instructions || '未設定'}</dd></div>
      <div><dt>{customization.skills === null ? '沿用平台 Skill' : '自訂 Skill'}</dt>
        <dd>{skills?.length ? <IdentifierList values={skills} /> : '未選用 Skill'}</dd></div>
    </dl>
  </details>;
}
