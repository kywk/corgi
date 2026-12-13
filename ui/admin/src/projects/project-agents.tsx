import { useCallback, useState } from 'react';
import { Button, DataTable, EmptyState, Field, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, AdminRequest, AdminScope, AdminSession, WorkspaceAgentAssignment, WorkspaceAssignmentSettings } from '../api';
import { AssignmentSources } from '../enterprise/agent-inspector';
import type { EnterpriseResources } from '../enterprise/model';
import { releaseTargetEnabled } from '../enterprise/release-api';
import { GovernedAssignments } from '../enterprise/releases';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { WorkspaceAssignmentForm } from '../assignment-form';
import { CompanyAgentRuntimeSettings, CompanyAgentStatus } from '../company-agents';
import { AdminForm, Panel, ReadFeedback, useAdminRead } from '../components';
import { RemoteCatalogPanel, RemoteDetail, RemoteAssignment, RemoteWorkspaceGrant } from '../remote-agent/remote-agent';
import { agentTaskHistoryHref, projectHref, useRoute } from '../routes';
import type { AdminRoute } from '../routes';
import { workbenchAction } from '../workbench/workbench-auth';

export function ProjectAgents({ client, scope, enterprise, session, onAccessLost }: {
  client: AdminClient; scope: Required<AdminScope>; enterprise?: EnterpriseResources;
  session: AdminSession; onAccessLost?: () => void;
}) {
  const route = useRoute();
  const directRelease = Boolean(route.agentId && (route.query.has('draft_id') ||
    route.query.has('revision') || route.query.get('view') === 'release'));
  const inspect = useCallback((signal: AbortSignal) => enterprise!.releaseEnabled!(scope, signal), [enterprise, scope.workspace_id, scope.project_id]);
  const canManageAssignments = workbenchAction(session, 'platform.policy.write', scope);
  const projectModeAvailable = Boolean(!directRelease && enterprise?.releaseEnabled && canManageAssignments);
  const mode = useAdminRead(inspect, undefined, projectModeAvailable);
  const canCustomize = workbenchAction(session, 'agent.write', scope);

  if (projectModeAvailable && mode.data === undefined) return <ReadFeedback resource={mode} label="發布治理設定" />;
  return <WorkspaceAgentSection client={client} enterprise={enterprise} session={session} route={route}
    scope={scope} platformAdmin={canManageAssignments} checkAssignment={!directRelease && Boolean(enterprise?.releaseEnabled) && !projectModeAvailable}
    projectMode={mode.data} onAccessLost={onAccessLost} canCustomize={canCustomize} />;
}

export function WorkspaceAgentSection({ client, enterprise, session, route, scope, platformAdmin, checkAssignment, projectMode,
  onAccessLost, canCustomize = true }: {
  client: AdminClient; enterprise?: EnterpriseResources; session: AdminSession;
  route: AdminRoute; scope: Required<AdminScope>; platformAdmin: boolean;
  checkAssignment: boolean; projectMode?: boolean; onAccessLost?: () => void; canCustomize?: boolean;
}) {
  const { workspace_id: workspace, project_id: project } = scope;
  const list = useCallback((signal: AbortSignal) => (enterprise?.workspaceAgents ?? client.workspaceAgents)(workspace, project, signal),
    [enterprise, client, workspace, project]);
  const [revision, reload] = useState(0);
  const selected = route.query.get('agent_id');
  const inspectSelection = Boolean(selected && canCustomize);
  const assignments = useAdminRead(list, undefined, checkAssignment || inspectSelection);
  const remote = assignments.data?.find(item => item.agent_id === selected && item.agent.kind === 'remote');
  const manageRemote = platformAdmin && session.actor.kind === 'human';
  const denied = useAccessRecovery(assignments.failure, onAccessLost);
  const agent = selected || assignments.data?.find(item => item.agent.kind !== 'remote')?.agent_id;
  const inspect = useCallback((signal: AbortSignal) => releaseTargetEnabled(
    enterprise!.governance!, { agent_id: agent!, workspace_id: workspace, project_id: project }, signal), [enterprise, agent, workspace, project]);
  const mode = useAdminRead(inspect, undefined, Boolean(checkAssignment && agent && assignments.data && !remote));
  if (denied && onAccessLost) return null;
  if ((checkAssignment || inspectSelection) && !assignments.data) return <ReadFeedback resource={assignments} label="Agent 分配" />;
  if (remote) return <Panel title={remote.agent.name} actions={<a href={projectHref(scope, 'agents')}>返回 Agent 分配</a>}>
    <RemoteAssignment assignment={remote} />
    {manageRemote ? <RemoteDetail key={JSON.stringify([workspace, project, selected])} id={remote.agent_id}
      client={client} session={session} scope={scope} onChanged={assignments.reload} /> : null}
  </Panel>;
  if (checkAssignment && agent && mode.data === undefined) return <ReadFeedback resource={mode} label="分配發布治理設定" />;
  const governed = checkAssignment ? (agent ? mode.data !== false : platformAdmin) : projectMode !== false;
  return <>
    {manageRemote && !selected ? <RemoteCatalogPanel key={JSON.stringify([workspace, project])}
      client={client} scope={scope} session={session} onChanged={() => reload(value => value + 1)} /> : null}
    {!manageRemote && !selected ? <RemoteWorkspaceGrant key={workspace} client={client} session={session}
      workspace={workspace} onChanged={() => reload(value => value + 1)} /> : null}
    {governed && enterprise?.governance && enterprise.workspaceAgents
    ? <GovernedAssignments key={revision} resources={enterprise} project={project} workspace={workspace} session={session}
      canCustomize={canCustomize} onAccessLost={onAccessLost} />
    : <WorkspaceAssignments key={revision} client={client} scope={scope} platformAdmin={platformAdmin}
      showTaskHistory={Boolean(enterprise?.taskAgentConfiguration)} canCustomize={canCustomize} onAccessLost={onAccessLost} />}
  </>;
}

type AssignmentEditor = { kind: 'assign' } | { kind: 'delegation' | 'customize' | 'revoke'; assignment: WorkspaceAgentAssignment };

function WorkspaceAssignments({ client, scope, platformAdmin, showTaskHistory, onAccessLost, canCustomize }: {
  client: AdminClient; scope: Required<AdminScope>; platformAdmin: boolean;
  showTaskHistory: boolean; onAccessLost?: () => void; canCustomize: boolean;
}) {
  const { workspace_id: workspaceId, project_id: projectId } = scope;
  const resource = useAdminRead(useCallback(signal => client.workspaceAgents(workspaceId, projectId, signal), [client, workspaceId, projectId]));
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  const [editor, setEditor] = useState<AssignmentEditor>();
  const [message, setMessage] = useState('');
  const locked = Boolean(editor || resource.loading || resource.error);

  function open(next: AssignmentEditor) {
    setMessage('');
    setEditor(next);
  }

  function finish(msg: string) {
    setEditor(undefined);
    setMessage(msg);
    resource.reload();
  }

  async function assign(agentId: string, settings: WorkspaceAssignmentSettings) {
    const saved = await client.assignCompanyAgent(workspaceId, projectId, agentId,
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
      {editor.kind === 'assign' ? <AssignAgentForm client={client} workspace={workspaceId} project={projectId}
        assignments={resource.data ?? []} onSave={assign} onCancel={() => setEditor(undefined)} /> : null}
      {editor.kind === 'delegation' || editor.kind === 'customize' ? <WorkspaceAssignmentForm
        title={editor.kind === 'delegation' ? `設定 ${editor.assignment.agent_id} 的委派` : `編輯 ${editor.assignment.agent_id} 的專案自訂`}
        submit={editor.kind === 'delegation' ? '儲存委派設定' : '儲存專案自訂'}
        mode={editor.kind === 'delegation' ? 'delegation' : 'customization'} request={client.request}
        target={{ project: projectId, workspace: workspaceId, agent: editor.assignment.agent_id }}
        agent={editor.assignment.agent} assignmentRevision={editor.assignment.revision} initial={editor.assignment}
        onCancel={() => setEditor(undefined)} onSave={async settings => {
          if (editor.kind === 'delegation') return assign(editor.assignment.agent_id, settings);
          const { domain_instructions, ...customization } = settings.customization;
          const saved = await client.customizeCompanyAgent(workspaceId, projectId, editor.assignment.agent_id, {
            ...customization,
            ...(settings.agent_resource_delegation?.write_domain_instructions ? { domain_instructions } : {}),
          });
          finish(`已儲存「${saved.agent.name}」的專案自訂。`);
        }} /> : null}
      {editor.kind === 'revoke' ? <div className="admin-confirm">
        <AdminForm title="撤銷 Agent 分配" submit="確認撤銷分配" danger focusOnMount onCancel={() => setEditor(undefined)} onSave={async () => {
          await client.revokeCompanyAgent(workspaceId, projectId, editor.assignment.agent_id);
          finish(`已撤銷「${editor.assignment.agent.name}」的分配。`);
        }}>
          <p>「{workspaceId}／{projectId}」將無法再使用「{editor.assignment.agent.name}」。</p>
        </AdminForm>
      </div> : null}
    </div> : null}
    {resource.data?.length ? <DataTable caption="Workspace 已分配的 Agent" className="admin-assignment-table">
      <thead><tr><th scope="col">Agent</th><th scope="col">Provider／Model 與版本</th><th scope="col">目錄狀態</th><th scope="col">專案自訂</th><th scope="col">操作</th></tr></thead>
      <tbody>{resource.data.map(assignment => assignment.agent.kind === 'remote' ? <tr key={assignment.agent_id}>
        <th scope="row"><a href={projectHref(scope, 'agents', { agent_id: assignment.agent_id })}>{assignment.agent.name}</a></th>
        <td><RemoteAssignment assignment={assignment} /></td>
        <td><CompanyAgentStatus enabled={assignment.agent.enabled} /></td>
        <td>不適用</td>
        <td>{platformAdmin ? <Button compact variant="danger-outline" disabled={locked}
          onClick={() => open({ kind: 'revoke', assignment })}>撤銷分配</Button> : null}</td>
      </tr> : <tr key={assignment.agent_id}>
        <th scope="row">{assignment.agent.name}<code className="admin-subline">{assignment.agent_id}</code></th>
        <td><code>{assignment.provider_id}／{assignment.model_id}</code>
          <span className="admin-subline">公司 {version(assignment.agent.revision)} · 分配 {version(assignment.revision)}</span>
          {assignment.provider_id !== assignment.agent.provider_id || assignment.model_id !== assignment.agent.model_id
            ? <strong>與目前公司模型不符，請重新確認分配。</strong> : null}</td>
        <td><CompanyAgentStatus enabled={assignment.agent.enabled} /></td>
        <td><StatusBadge tone={assignment.allow_project_customization ? 'active' : 'neutral'}>
          {assignment.allow_project_customization ? '開放自訂' : '平台設定'}
        </StatusBadge></td>
        <td><div className="ag-actions">
          {showTaskHistory ? <a href={agentTaskHistoryHref(assignment.agent_id, scope)}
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

function version(revision?: number) {
  return revision ? `v${revision}` : '尚未發布';
}

function AssignAgentForm({ client, workspace, project, assignments, onSave, onCancel }: {
  client: AdminClient; workspace: string; project: string; assignments: WorkspaceAgentAssignment[];
  onSave: (id: string, settings: WorkspaceAssignmentSettings) => Promise<void>; onCancel: () => void;
}) {
  const catalog = useAdminRead(client.companyAgents);
  const [selected, setSelected] = useState('');
  const assigned = new Set(assignments.map(assignment => assignment.agent_id));
  const candidates = catalog.data?.filter(agent => agent.kind !== 'remote' && !assigned.has(agent.id));
  if (catalog.error || !candidates?.length) return <div className="ag-stack">
    <ReadFeedback resource={catalog} label="公司 Agent 目錄" />
    {candidates && !catalog.error ? <p>{catalog.data?.length ? '沒有可新增的受管 Agent。遠端 Agent 請由遠端目錄分配。' : '請先在目錄新增公司 Agent。'}</p> : null}
    <div className="ag-actions"><Button onClick={onCancel}>取消</Button><a href="#company-agents">前往公司 Agent 目錄</a></div>
  </div>;

  return <WorkspaceAssignmentForm title="新增 Workspace 分配" submit="儲存分配" mode="delegation"
    request={client.request} target={{ project, workspace, agent: selected }} assignmentRevision={0}
    agent={candidates.find(agent => agent.id === selected)} onCancel={onCancel} onSave={settings => onSave(selected, settings)}>
    <Field label="公司 Agent" required>{control => <select {...control} name="agent_id" value={selected}
      onChange={event => setSelected(event.currentTarget.value)}>
      <option value="" disabled>選擇公司 Agent</option>
      {candidates.map(agent => <option key={agent.id} value={agent.id}>
        {agent.name} · {agent.id} · {version(agent.revision)} · {agent.provider_id}／{agent.model_id}{agent.enabled ? '' : '（已停用）'}
      </option>)}
    </select>}</Field>
  </WorkspaceAssignmentForm>;
}

function AssignmentSettings({ assignment, request }: { assignment: WorkspaceAgentAssignment; request: AdminRequest }) {
  return <details className="admin-details admin-assignment-settings">
    <summary>檢視設定</summary>
    <CompanyAgentRuntimeSettings agent={assignment.agent} showSkills={false} />
    <AssignmentSources assignment={assignment} request={request} />
  </details>;
}
