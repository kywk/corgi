import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, Field, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, AdminRequest, Workspace, WorkspaceAgentAssignment, WorkspaceAssignmentSettings } from './api';
import { AssignmentSources } from './enterprise/agent-inspector';
import { hasSessionGrant, managementRoles, platformRoles } from './enterprise/model';
import type { EnterpriseResources, ScopedSession, ScopeWorkspace } from './enterprise/model';
import { releaseTargetEnabled } from './enterprise/release-api';
import { GovernedAssignments } from './enterprise/releases';
import { useAccessRecovery } from './enterprise/scoped-client';
import { WorkspaceAssignmentForm } from './assignment-form';
import { CompanyAgentStatus } from './company-agents';
import { AdminForm, Panel, ReadFeedback, useAdminRead } from './components';
import { agentTaskHistoryHref, projectHref, useRoute } from './routes';
import type { AdminRoute } from './routes';

export function ProjectAgents({ client, projectId, platformAdmin, enterprise, workspaceId, session, onAccessLost }: {
  client?: AdminClient; projectId: string; platformAdmin: boolean; enterprise?: EnterpriseResources;
  workspaceId?: string; session?: ScopedSession; onAccessLost?: () => void;
}) {
  const route = useRoute();
  const directRelease = Boolean(workspaceId && route.agentId && (route.query.has('draft_id') ||
    route.query.has('revision') || route.query.get('view') === 'release'));
  const read = useCallback((signal: AbortSignal): Promise<ScopeWorkspace[]> =>
    enterprise ? enterprise.workspaces(projectId, signal) : client!.workspaces(projectId, signal), [enterprise, client, projectId]);
  const workspaces = useAdminRead(read);
  const inspect = useCallback((signal: AbortSignal) => enterprise!.releaseEnabled!(projectId, signal), [enterprise, projectId]);
  const projectModeAvailable = Boolean(!directRelease && enterprise?.releaseEnabled &&
    (!session || hasSessionGrant(session, managementRoles, { project_id: projectId })));
  const mode = useAdminRead(inspect, undefined, projectModeAvailable);
  const denied = useAccessRecovery(workspaces.failure, onAccessLost);
  const [legacyWorkspace, setLegacyWorkspace] = useState('');
  const options = workspaces.data?.filter(workspace => !session ||
    hasSessionGrant(session, managementRoles, { project_id: projectId, workspace_id: workspace.id }));
  const selected = workspaceId ? options?.find(workspace => workspace.id === workspaceId)
    : options?.find(workspace => workspace.id === legacyWorkspace) ?? options?.[0];
  const scope = selected ? { project_id: projectId, workspace_id: selected.id } : undefined;
  const platformForWorkspace = session && scope ? hasSessionGrant(session, platformRoles, scope) : platformAdmin;
  if (denied && onAccessLost) return null;

  return <>
    <ReadFeedback resource={workspaces} label="Workspace" />
    {selected && !workspaces.error ? <>
      <div className="admin-filter">
        <Field label="Workspace">{control => <select {...control} name="workspace" value={selected.id} onChange={event => {
          const next = event.currentTarget.value;
          if (enterprise || workspaceId) window.location.hash = projectHref(projectId, 'agents', next);
          else setLegacyWorkspace(next);
        }}>
          {options?.map(workspace => <option key={workspace.id} value={workspace.id}>
            {workspace.name} · {workspace.id}{'enabled' in workspace && !workspace.enabled ? '（已停用）' : ''}
          </option>)}
        </select>}</Field>
      </div>
      {projectModeAvailable && mode.data === undefined ? <ReadFeedback resource={mode} label="發布治理設定" />
        : <WorkspaceAgentSection key={selected.id} client={client} enterprise={enterprise} session={session} route={route}
          workspace={{ ...selected, project_id: projectId }} platformAdmin={platformForWorkspace}
          checkAssignment={!directRelease && Boolean(enterprise?.releaseEnabled) && !projectModeAvailable}
          projectMode={mode.data} onAccessLost={onAccessLost} />}
    </> : workspaces.data && !workspaces.error ? <EmptyState title={workspaceId ? '目前無法存取這個 Workspace' : '尚無已授權的 Workspace'}
      action={workspaceId ? <a href={projectHref(projectId, 'agents')}>返回授權 Workspace</a>
        : platformAdmin ? <a href={projectHref(projectId, 'workspaces')}>前往 Workspace 設定</a> : undefined} /> : null}
  </>;
}

export function WorkspaceAgentSection({ client, enterprise, session, route, workspace, platformAdmin, checkAssignment, projectMode,
  onAccessLost, canCustomize = true }: {
  client?: AdminClient; enterprise?: EnterpriseResources; session?: ScopedSession;
  route: AdminRoute;
  workspace: ScopeWorkspace & Pick<Workspace, 'project_id'>; platformAdmin: boolean;
  checkAssignment: boolean; projectMode?: boolean; onAccessLost?: () => void; canCustomize?: boolean;
}) {
  const { project_id: project, id } = workspace;
  const list = useCallback((signal: AbortSignal) => enterprise!.workspaceAgents!(project, id, signal), [enterprise, project, id]);
  const assignments = useAdminRead(list, undefined, checkAssignment);
  const denied = useAccessRecovery(assignments.failure, onAccessLost);
  const agent = route.query.get('agent_id') || assignments.data?.[0]?.agent_id;
  const inspect = useCallback((signal: AbortSignal) => releaseTargetEnabled(
    enterprise!.governance!, { agent_id: agent!, project_id: project, workspace_id: id }, signal), [enterprise, agent, project, id]);
  const mode = useAdminRead(inspect, undefined, Boolean(checkAssignment && agent));
  if (denied && onAccessLost) return null;
  if (checkAssignment && !assignments.data) return <ReadFeedback resource={assignments} label="Agent 分配" />;
  if (checkAssignment && agent && mode.data === undefined) return <ReadFeedback resource={mode} label="分配發布治理設定" />;
  const governed = checkAssignment ? (agent ? mode.data !== false : platformAdmin) : projectMode !== false;
  return governed && enterprise?.governance && enterprise.workspaceAgents && session
    ? <GovernedAssignments resources={enterprise} project={project} workspace={id} session={session}
      canCustomize={canCustomize} onAccessLost={onAccessLost} />
    : client ? <WorkspaceAssignments client={client} workspace={workspace} platformAdmin={platformAdmin}
      showTaskHistory={Boolean(enterprise?.taskAgentConfiguration)} canCustomize={canCustomize} onAccessLost={onAccessLost} /> : null;
}

type AssignmentEditor = { kind: 'assign' } | { kind: 'delegation' | 'customize' | 'revoke'; assignment: WorkspaceAgentAssignment };

function WorkspaceAssignments({ client, workspace, platformAdmin, showTaskHistory, onAccessLost, canCustomize }: {
  client: AdminClient; workspace: ScopeWorkspace & Pick<Workspace, 'project_id'>; platformAdmin: boolean;
  showTaskHistory: boolean; onAccessLost?: () => void; canCustomize: boolean;
}) {
  const { project_id: projectId, id: workspaceId } = workspace;
  const resource = useAdminRead(useCallback(signal => client.workspaceAgents(projectId, workspaceId, signal), [client, projectId, workspaceId]));
  const denied = useAccessRecovery(resource.failure, onAccessLost);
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

  async function assign(agentId: string, settings: WorkspaceAssignmentSettings) {
    const saved = await client.assignCompanyAgent(projectId, workspaceId, agentId,
      settings.allow_project_customization, settings.agent_resource_delegation);
    finish(editor?.kind === 'assign' ? `已分配「${saved.agent.name}」。` : `已儲存「${saved.agent.name}」的委派設定。`);
  }

  if (denied && onAccessLost) return null;
  return <Panel title="Agent 分配" flush actions={<div className="ag-actions">
    <Button compact disabled={Boolean(editor || resource.loading)} onClick={() => { setMessage(''); resource.reload(); }}>重新整理</Button>
    {platformAdmin ? <Button compact variant="primary" disabled={locked} onClick={() => open({ kind: 'assign' })}>分配公司 Agent</Button> : null}
  </div>}>
    {resource.error || (resource.loading && !resource.data) ? <div className="ag-panel-body"><ReadFeedback resource={resource} label="Agent 分配" /></div> : null}
    {message ? <p className="admin-table-feedback admin-success" role="status">{message}</p> : null}
    {editor ? <div className="ag-panel-body admin-inline-editor">
      {editor.kind === 'assign' ? <AssignAgentForm client={client} project={projectId} workspace={workspaceId}
        assignments={resource.data ?? []} onSave={assign} onCancel={() => setEditor(undefined)} /> : null}
      {editor.kind === 'delegation' || editor.kind === 'customize' ? <WorkspaceAssignmentForm
        title={editor.kind === 'delegation' ? `設定 ${editor.assignment.agent_id} 的委派` : `編輯 ${editor.assignment.agent_id} 的專案自訂`}
        submit={editor.kind === 'delegation' ? '儲存委派設定' : '儲存專案自訂'}
        mode={editor.kind === 'delegation' ? 'delegation' : 'customization'} request={client.request}
        target={{ project: projectId, workspace: workspaceId, agent: editor.assignment.agent_id }}
        agent={editor.assignment.agent} assignmentRevision={editor.assignment.revision} initial={editor.assignment}
        onCancel={() => setEditor(undefined)} onSave={async settings => {
          if (editor.kind === 'delegation') return assign(editor.assignment.agent_id, settings);
          const saved = await client.customizeCompanyAgent(projectId, workspaceId, editor.assignment.agent_id, settings.customization);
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
          {showTaskHistory ? <a href={agentTaskHistoryHref(assignment.agent_id, { project_id: projectId, workspace_id: workspaceId })}
            aria-label={`查看任務快照（${assignment.agent_id}）`}>查看任務快照</a> : null}
          {canCustomize && assignment.allow_project_customization ? <Button compact disabled={locked} aria-label={`編輯 ${assignment.agent_id} 的專案自訂`}
            onClick={() => open({ kind: 'customize', assignment })}>編輯自訂</Button> : null}
          {platformAdmin ? <>
            <Button compact disabled={locked} aria-label={`設定 ${assignment.agent_id} 的委派`}
              onClick={() => open({ kind: 'delegation', assignment })}>設定委派</Button>
            <Button compact variant="danger-outline" disabled={locked} aria-label={`撤銷 ${assignment.agent_id} 的分配`}
              onClick={() => open({ kind: 'revoke', assignment })}>撤銷分配</Button>
          </> : null}
        </div><AssignmentSettings assignment={assignment} request={client.request} /></td>
      </tr>)}</tbody>
    </DataTable> : resource.data && !editor ? <EmptyState title="這個 Workspace 尚未分配 Agent"
      text={platformAdmin ? '從公司 Agent 目錄選擇要分配的項目。' : '請聯絡平台管理者以取得 Agent 分配。'} heading="h3" /> : null}
  </Panel>;
}

function AssignAgentForm({ client, project, workspace, assignments, onSave, onCancel }: {
  client: AdminClient; project: string; workspace: string; assignments: WorkspaceAgentAssignment[];
  onSave: (id: string, settings: WorkspaceAssignmentSettings) => Promise<void>; onCancel: () => void;
}) {
  const catalog = useAdminRead(client.companyAgents);
  const [selected, setSelected] = useState('');
  const assigned = new Set(assignments.map(assignment => assignment.agent_id));
  const candidates = catalog.data?.filter(agent => !assigned.has(agent.id));
  if (catalog.error || !candidates?.length) return <div className="ag-stack">
    <ReadFeedback resource={catalog} label="公司 Agent 目錄" />
    {candidates && !catalog.error ? <p>{catalog.data?.length ? '這個 Workspace 已分配目錄中的所有 Agent。' : '請先在目錄新增公司 Agent。'}</p> : null}
    <div className="ag-actions"><Button onClick={onCancel}>取消</Button><a href="#company-agents">前往公司 Agent 目錄</a></div>
  </div>;

  return <WorkspaceAssignmentForm title="新增 Workspace 分配" submit="儲存分配" mode="delegation"
    request={client.request} target={{ project, workspace, agent: selected }} assignmentRevision={0}
    agent={candidates.find(agent => agent.id === selected)} onCancel={onCancel} onSave={settings => onSave(selected, settings)}>
    <Field label="公司 Agent" required>{control => <select {...control} name="agent_id" value={selected}
      onChange={event => setSelected(event.currentTarget.value)}>
      <option value="" disabled>選擇公司 Agent</option>
      {candidates.map(agent => <option key={agent.id} value={agent.id}>
        {agent.name} · {agent.id}{agent.enabled ? '' : '（已停用）'}
      </option>)}
    </select>}</Field>
  </WorkspaceAssignmentForm>;
}

function AssignmentSettings({ assignment, request }: { assignment: WorkspaceAgentAssignment; request: AdminRequest }) {
  const { agent } = assignment;
  return <details className="admin-details admin-assignment-settings">
    <summary>檢視設定</summary>
    <p className="ag-hint">平台 Harness</p>
    <p className="agent-inspector-instructions">{agent.harness || '未設定'}</p>
    <AssignmentSources assignment={assignment} request={request} />
  </details>;
}
