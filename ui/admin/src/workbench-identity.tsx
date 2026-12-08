import { useMemo, useState } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest } from './api';
import { AdminForm, DateTime, field, identifier, IdentifierList, Panel, ReadFeedback, TextField, useAdminRead } from './components';
import { identityAPI } from './workbench-api';
import type { WorkbenchAssignment, WorkbenchRole, WorkbenchScope, WorkbenchSession } from './workbench-auth';
import { workbenchRoles } from './workbench-auth';

type IdentityAPI = ReturnType<typeof identityAPI>;

function AssignmentScope({ scope }: { scope: WorkbenchScope }) {
  return scope.workspace_id || scope.project_id
    ? <><code>{scope.workspace_id}</code>{scope.project_id ? <>／<code>{scope.project_id}</code></> : null}</>
    : <>全域</>;
}

function AssignmentSource({ assignment }: { assignment: WorkbenchAssignment }) {
  return <>{assignment.group_id ? '目錄群組' : '個人指派'} <code>{assignment.group_id ?? assignment.actor_id}</code>
    {assignment.issuer ? <code className="admin-subline">{assignment.issuer}</code> : null}</>;
}

export function IdentityPage({ request, projection, scope, canAssign, canRevokeSessions }: {
  request: AdminRequest; projection: WorkbenchSession; scope: WorkbenchScope; canAssign: boolean; canRevokeSessions: boolean;
}) {
  const api = useMemo(() => identityAPI(request), [request]);
  const [decision, setDecision] = useState<Awaited<ReturnType<IdentityAPI['effective']>>>();
  const [sessionNotice, setSessionNotice] = useState('');
  const assignments = projection.assignments.filter(assignment =>
    !scope.workspace_id || !assignment.scope.workspace_id || assignment.scope.workspace_id === scope.workspace_id);
  const actions = [...new Set(assignments.flatMap(assignment => assignment.actions))].sort();
  return <>
    <PageHeader title="身分與存取權" />
    <Panel title="我的有效指派" flush>
      {assignments.length ? <DataTable caption="我的有效角色與授權來源">
        <thead><tr><th scope="col">角色</th><th scope="col">範圍</th><th scope="col">來源</th><th scope="col">動作</th></tr></thead>
        <tbody>{assignments.map(assignment => <tr key={assignment.id}>
          <th scope="row">{workbenchRoles[assignment.role] ?? assignment.role}<code className="admin-subline">{assignment.id}</code></th>
          <td><AssignmentScope scope={assignment.scope} /></td><td><AssignmentSource assignment={assignment} /></td>
          <td><details><summary>查看 {assignment.actions.length} 個動作</summary><IdentifierList values={assignment.actions} /></details></td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState heading="h3" title="此範圍沒有新版角色指派" />}
    </Panel>
    {actions.length ? <Panel title="查詢有效授權">
      <AdminForm title="選擇動作與目前範圍" submit="查詢授權" onSave={async data => {
        setDecision(undefined);
        setDecision(await api.effective(field(data, 'action'), scope));
      }}>
        <Field label="動作" required>{control => <select {...control} name="action">
          {actions.map(action => <option key={action} value={action}>{action}</option>)}
        </select>}</Field>
      </AdminForm>
      {decision ? <dl className="workbench-facts" aria-live="polite">
        <div><dt>動作</dt><dd><code>{decision.action}</code></dd></div>
        <div><dt>有效範圍</dt><dd><AssignmentScope scope={decision.scope} /></dd></div>
        <div><dt>授權來源</dt><dd>{decision.reason_code === 'legacy_global_grant' ? '既有全域指派'
          : <IdentifierList values={decision.assignment_ids} />}</dd></div>
      </dl> : null}
    </Panel> : null}
    {canAssign ? <RoleAssignments api={api} workspaces={projection.workspaces} /> : null}
    {canRevokeSessions ? <Panel title="撤銷登入會話">
      <AdminForm title="依人員撤銷所有會話" submit="撤銷會話" danger success={sessionNotice} onSave={async (data, form) => {
        setSessionNotice('');
        await api.revokeSessions(field(data, 'actor').trim());
        form.reset();
        setDecision(undefined);
        setSessionNotice('已撤銷該人員的登入會話。');
      }}>
        <TextField name="actor" label="人員 ID" required {...identifier} />
      </AdminForm>
    </Panel> : null}
  </>;
}

function RoleAssignments({ api, workspaces }: { api: IdentityAPI; workspaces: WorkbenchSession['workspaces'] }) {
  const assignments = useAdminRead(api.list);
  const [creating, setCreating] = useState(false);
  const [selected, setSelected] = useState<{ id: string; action: 'revoke' | 'restore' | 'actor' }>();
  const target = assignments.data?.find(assignment => assignment.id === selected?.id);
  const close = () => { setSelected(undefined); setCreating(false); };
  const saved = () => { close(); assignments.reload(); };
  return <Panel title="管理角色指派" flush actions={<Button compact disabled={!assignments.data || Boolean(assignments.error) || Boolean(selected)}
    onClick={() => setCreating(value => !value)} aria-expanded={creating}>新增指派</Button>}>
    <ReadFeedback resource={assignments} label="角色指派" />
    {assignments.data && !assignments.error && (creating || target && selected) ? <div className="ag-panel-body">
      {creating ? <CreateAssignment api={api} workspaces={workspaces} onCancel={close} onSaved={saved} /> : null}
      {target && selected ? <AdminForm key={`${target.id}/${selected.action}`}
        title={selected.action === 'actor' ? `調整「${target.id}」的個人群組授權` : `${selected.action === 'revoke' ? '撤銷' : '恢復'}「${target.id}」`}
        submit={selected.action === 'actor' ? '儲存例外' : selected.action === 'revoke' ? '撤銷指派' : '恢復指派'}
        danger={selected.action === 'revoke'} onCancel={close} onSave={async data => {
          const reason = field(data, 'reason').trim();
          if (selected.action === 'actor') {
            await api.setActorRevocation(field(data, 'actor'), target.id, field(data, 'state') === 'revoked', reason);
          } else if (selected.action === 'revoke') {
            await api.revoke(target.id, reason);
          } else {
            await api.save(target.id, { role: target.role, scope: target.scope, actor_id: target.actor_id,
              group_id: target.group_id, permissions: target.permissions, reason });
          }
          saved();
        }}>
        <p><AssignmentSource assignment={target} /> · <AssignmentScope scope={target.scope} /></p>
        {selected.action === 'actor' ? <div className="admin-filter-bar">
          <TextField name="actor" label="人員 ID" required {...identifier} />
          <Field label="個人授權狀態" required>{control => <select {...control} name="state">
            <option value="revoked">撤銷此人的群組授權</option>
            <option value="restored">恢復此人的群組授權</option>
          </select>}</Field>
        </div> : null}
        <TextField name="reason" label="異動理由" required maxLength={512} />
      </AdminForm> : null}
    </div> : null}
    {assignments.data?.length ? <DataTable caption="角色指派清單">
      <thead><tr><th scope="col">指派</th><th scope="col">範圍與來源</th><th scope="col">狀態</th><th scope="col">操作</th></tr></thead>
      <tbody>{assignments.data.map(assignment => <tr key={assignment.id}>
        <th scope="row"><code>{assignment.id}</code><span className="admin-subline">{workbenchRoles[assignment.role]}</span></th>
        <td><AssignmentScope scope={assignment.scope} /><span className="admin-subline"><AssignmentSource assignment={assignment} /></span></td>
        <td><StatusBadge tone={assignment.revoked_at ? 'neutral' : 'success'}>{assignment.revoked_at ? '已撤銷' : '有效'}</StatusBadge>
          {assignment.permissions?.includes('audit.export') ? <small className="admin-subline">含稽核匯出</small> : null}
          {assignment.permissions?.includes('key.leak.report') ? <small className="admin-subline">含外洩通報</small> : null}
          {assignment.revoked_at ? <span className="admin-subline"><DateTime value={assignment.revoked_at} /></span> : null}</td>
        <td><div className="ag-actions">
          <Button compact disabled={creating || assignments.loading || Boolean(assignments.error)} onClick={() =>
            setSelected({ id: assignment.id, action: assignment.revoked_at ? 'restore' : 'revoke' })}>
            {assignment.revoked_at ? '恢復指派' : '撤銷指派'}
          </Button>
          {assignment.group_id && !assignment.revoked_at ? <Button compact disabled={creating || assignments.loading || Boolean(assignments.error)}
            onClick={() => setSelected({ id: assignment.id, action: 'actor' })}>調整個人授權</Button> : null}
        </div></td>
      </tr>)}</tbody>
    </DataTable> : assignments.data ? <EmptyState title="尚無角色指派" heading="h3" /> : null}
  </Panel>;
}

function CreateAssignment({ api, workspaces, onCancel, onSaved }: {
  api: IdentityAPI; workspaces: WorkbenchSession['workspaces']; onCancel: () => void; onSaved: () => void;
}) {
  const [role, setRole] = useState<WorkbenchRole>('workspace admin');
  const [source, setSource] = useState<'actor_id' | 'subject' | 'group_id'>('actor_id');
  const needsWorkspace = role === 'workspace admin' || role === 'workspace manager';
  return <AdminForm title="新增角色指派" submit="建立指派" onCancel={onCancel} focusOnMount onSave={async data => {
    await api.save(field(data, 'id'), {
      role, scope: { workspace_id: field(data, 'workspace') || undefined },
      [source]: field(data, 'assignee').trim(), reason: field(data, 'reason').trim(),
      permissions: role === 'audit' ? data.getAll('permissions').map(String) : undefined,
    });
    onSaved();
  }}>
    <div className="admin-filter-bar">
      <TextField name="id" label="指派 ID" required {...identifier} />
      <Field label="角色" required>{control => <select {...control} name="role" value={role} onChange={event =>
        setRole(event.currentTarget.value as WorkbenchRole)}>
        {Object.entries(workbenchRoles).map(([value, name]) => <option key={value} value={value}>{name}（{value}）</option>)}
      </select>}</Field>
      <Field label="授權 Workspace" required={needsWorkspace}>{control => <select {...control} key={role} name="workspace"
        disabled={role === 'superadmin'}>
        <option value="">{needsWorkspace ? '請選擇 Workspace' : '全域'}</option>
        {workspaces.map(workspace => <option key={workspace.id} value={workspace.id}>{workspace.id}</option>)}
      </select>}</Field>
    </div>
    <div className="admin-filter-bar">
      <Field label="指派來源" required>{control => <select {...control} value={source} onChange={event =>
        setSource(event.currentTarget.value as typeof source)}>
        <option value="actor_id">既有人員</option><option value="subject">OIDC subject</option><option value="group_id">目錄群組</option>
      </select>}</Field>
      <TextField key={source} name="assignee" label={source === 'actor_id' ? '人員 ID' : source === 'subject' ? 'OIDC subject' : '群組識別碼'}
        required {...(source === 'actor_id' ? identifier : { maxLength: source === 'subject' ? 255 : 512 })} />
    </div>
    {role === 'audit' ? <>
      <label className="admin-check"><input type="checkbox" name="permissions" value="audit.export" />
        授予所選範圍的稽核匯出權限（audit.export）</label>
      <label className="admin-check"><input type="checkbox" name="permissions" value="key.leak.report" />
        授予所選範圍的外洩通報權限（key.leak.report）</label>
    </> : null}
    <TextField name="reason" label="指派理由" required maxLength={512} />
  </AdminForm>;
}
