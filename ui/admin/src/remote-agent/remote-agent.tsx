import { useCallback, useMemo, useState } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import type { AdminClient, AdminScope, AdminSession, WorkspaceAgentAssignment } from '../api';
import { AdminForm, field, identifier, ReadFeedback, TextAreaField, TextField, useAdminRead } from '../components';
import { contractTemplate, remoteAPI, reviewProblem, type RemoteAgent } from './remote-agent-api';
import { useUnsavedChanges } from '../unsaved-changes';
import { workbenchAction } from '../workbench/workbench-auth';
import './remote-agent.css';

type Scope = Required<AdminScope>;
type API = ReturnType<typeof remoteAPI>;
type Props = { client: AdminClient; scope?: Scope; session?: AdminSession; onChanged: () => void };

export function RemoteCatalogPanel(props: Props) {
  const [opened, setOpened] = useState(false);
  return <details className="admin-details remote-agent" onToggle={event => {
    if (event.currentTarget.open) setOpened(true);
  }}>
    <summary>{props.scope ? '遠端 Agent 登錄、覆核與分配' : '遠端 Agent 登錄與覆核'}</summary>
    {opened ? <RemoteCatalog {...props} /> : null}
  </details>;
}

function RemoteCatalog({ client, scope, session, onChanged }: Props) {
  const catalog = useAdminRead(client.companyAgents);
  const agents = catalog.data?.filter(agent => agent.kind === 'remote');
  const [id, select] = useState('');
  const [adding, setAdding] = useState(false);
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  function refresh() {
    catalog.reload();
    onChanged();
  }
  if (adding) return <div className="remote-agent" onChange={() => setDirty(true)}>
    <AdminForm title="登錄遠端 Agent" submit="確認登錄" focusOnMount onCancel={() => { setAdding(false); setDirty(false); }}
      onSave={async data => {
        const ref = field(data, 'credential_ref');
        const saved = await remoteAPI(client.request).register({
          id: field(data, 'id'), name: field(data, 'name').trim(), enabled: data.has('enabled'),
          capability: field(data, 'capability') || field(data, 'id'),
          remote: {
            card_url: field(data, 'card_url'), ...(ref ? { credential_ref: ref } : {}),
            connection_mode: field(data, 'connection_mode') === 'connector' ? 'connector' : 'direct',
            timeout_seconds: Number(field(data, 'timeout_seconds')), cost_policy_id: field(data, 'cost_policy_id'),
          },
        });
        setDirty(false);
        setAdding(false);
        select(saved.id);
        refresh();
      }}>
      <p>登錄至全公司目錄。連線與成本設定須符合 Gateway 設定，登錄後固定。完成後請同步名片。</p>
      <div className="remote-pair">
        <TextField label="Agent ID" name="id" required {...identifier} />
        <TextField label="名稱" name="name" required maxLength={256} />
      </div>
      <TextField label="能力" name="capability" {...identifier} hint="留空時沿用 Agent ID。" />
      <TextField label="Agent Card URL" name="card_url" required type="url" autoCapitalize="none" spellCheck={false}
        pattern="https://[^\/@?#]+(/[^?#]*)?" hint="使用 HTTPS，不含帳密、查詢參數或片段。" />
      <div className="remote-pair">
        <Field label="連線模式">{control => <select {...control} className="ag-input admin-native-select" name="connection_mode">
          <option value="direct">直連</option><option value="connector">受管連線（Connector）</option>
        </select>}</Field>
        <TextField label="逾時（秒）" name="timeout_seconds" type="number" min={1} max={300} required defaultValue={60} />
      </div>
      <TextField label="成本政策 ID" name="cost_policy_id" required {...identifier} />
      <TextField label="憑證參照 ID" name="credential_ref" autoComplete="off" {...identifier} hint="無認證時留空。請勿輸入權杖。" />
      <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked />啟用目錄項目</label>
    </AdminForm>
  </div>;
  return <div className="remote-agent ag-stack">
    <ReadFeedback resource={catalog} label="遠端目錄" />
    <div className="remote-pair">
      <Field label="公司遠端 Agent">{control => <select {...control} className="ag-input admin-native-select" name="remote_agent_id" value={id} disabled={dirty}
        onChange={event => select(event.target.value)}>
        <option value="">選擇遠端 Agent</option>
        {agents?.map(agent => <option key={agent.id} value={agent.id}>{agent.name} · {agent.id}</option>)}
      </select>}</Field>
      <Button disabled={dirty} onClick={() => setAdding(true)}>登錄遠端 Agent</Button>
    </div>
    {id && !catalog.error && agents?.some(agent => agent.id === id) ? <RemoteDetail key={id} id={id} client={client} scope={scope} session={session}
      onChanged={refresh} onEditing={setDirty} /> : null}
  </div>;
}

export function RemoteDetail({ client, scope, session, onChanged, id, onEditing }: Props & {
  id: string; onEditing?: (editing: boolean) => void;
}) {
  const api = useMemo(() => remoteAPI(client.request), [client]);
  const resource = useAdminRead(useCallback(signal => api.read(id, signal), [api, id]));
  const [editing, setEditing] = useState(false);
  useUnsavedChanges(editing && !onEditing);
  function edit(value: boolean) {
    setEditing(value);
    onEditing?.(value);
  }
  return <div className="remote-agent ag-stack">
    <ReadFeedback resource={resource} label="遠端 Agent" />
    {resource.data && !resource.error ? <RemoteReview agent={resource.data} api={api} loading={resource.loading}
      scope={scope} session={session} edit={edit} refresh={() => { resource.reload(); onChanged(); }} /> : null}
  </div>;
}

type Action = 'sync' | 'approve' | 'toggle' | 'grant' | 'revoke' | 'assign';

function RemoteReview({ agent, api, loading, refresh, scope, session, edit }: {
  agent: RemoteAgent; api: API; loading: boolean; refresh: () => void; scope?: Scope; session?: AdminSession; edit: (editing: boolean) => void;
}) {
  const { remote: r, id } = agent;
  const { candidate, approved_revision: approved, discovered_revision: discovered } = r;
  const [action, setAction] = useState<Action>();
  const [message, setMessage] = useState('');
  const [contract, setContract] = useState('');
  const problem = action === 'approve' ? reviewProblem(contract, agent) : '';
  const healthy = r.health === 'healthy' && r.sync_status === 'succeeded';
  const canGrant = scope && session && workbenchAction(session, 'provider.grant.write', { workspace_id: scope.workspace_id });
  const workspace = scope?.workspace_id;
  const grantRead = useAdminRead(useCallback(signal => api.readGrant(workspace!, id, signal), [api, workspace, id]),
    undefined, Boolean(canGrant));
  const grant = grantRead.loading || grantRead.error ? undefined : grantRead.data;
  const selfSync = session && candidate?.diff.submitted_by === session.actor.id;
  const canAssign = agent.enabled && healthy && approved && !r.incompatible && (!canGrant || grant?.enabled);
  const labels = {
    sync: '同步名片', approve: '核准候選版本', toggle: agent.enabled ? '停用遠端 Agent' : '啟用遠端 Agent',
    grant: '授權 Workspace', revoke: '撤回 Workspace 授權', assign: '分配至 Project',
  };
  function open(next?: Action) {
    setAction(next);
    setMessage('');
    if (next === 'approve') setContract(contractTemplate(agent));
    edit(Boolean(next));
  }
  function reload() {
    refresh();
    if (canGrant) grantRead.reload();
  }
  async function save(data: FormData) {
    const reason = field(data, 'reason').trim();
    let result: string;
    switch (action) {
      case 'sync': {
        const sync = await api.sync(id);
        result = (sync.sync_status === 'succeeded' ? '同步成功' : '同步失敗，保留上次成功的名片') + ' · ' + sync.sync_id;
        break;
      }
      case 'toggle': {
        const saved = await api.enable(id, !agent.enabled);
        result = saved.enabled ? '已啟用目錄項目。' : '已停用目錄項目。';
        break;
      }
      case 'approve': {
        const saved = await api.approve(agent, reason, JSON.parse(contract));
        result = `${saved.approved_by} 已核准 v${saved.approved_revision}。既有分配與發布版維持原版本。`;
        break;
      }
      case 'grant':
      case 'revoke': {
        if (!scope || !grant) return;
        const saved = await api.grant(scope.workspace_id, id, action === 'grant', grant.revision, reason);
        grantRead.replace(saved);
        result = `${scope.workspace_id} 已${saved.enabled ? '授權' : '撤權'}，授權版本 v${saved.revision}。`;
        break;
      }
      case 'assign': {
        if (!scope || !approved) return;
        const saved = await api.assign(scope, id, approved);
        result = `${scope.workspace_id}／${scope.project_id} 分配 v${saved.revision} 已固定遠端 v${saved.remote_revision}。`;
        break;
      }
      default: return;
    }
    open();
    setMessage(result);
    refresh();
  }

  return <>
    <h3>{agent.name} · <code>{id}</code></h3>
    <p>公司目錄 v{agent.revision} · {agent.enabled ? '已啟用' : '已停用'} · 能力 {agent.capability}</p>
    <dl className="enterprise-values">
      <div><dt>名片網址</dt><dd>{r.card_url}</dd></div>
      <div><dt>連線</dt><dd>{r.connection_mode === 'direct' ? '直連' : 'Connector'} · {r.timeout_seconds} 秒 · {r.credential_configured ? '已設定憑證' : '未設定憑證'}</dd></div>
      <div><dt>成本政策</dt><dd>{r.cost_policy_id}</dd></div>
      <div><dt>健康與同步</dt><dd>{r.health} · {r.sync_status} · {r.incompatible ? '不相容，暫停新分配' : '相容'}</dd></div>
      <div><dt>上次成功</dt><dd>{r.last_success_at ?? '尚未成功同步'}</dd></div>
      <div><dt>目前核准</dt><dd>{approved ? `v${approved} · ${r.approved_by}` : '尚未核准'}</dd></div>
    </dl>
    {candidate ? <>
      <h3>候選 v{discovered} · {candidate.diff.submitted_by} 同步</h3>
      <p>協議 {candidate.protocol_version} · {candidate.endpoint}</p>
      <p>SHA-256 <code>{candidate.digest}</code></p>
      {approved === discovered ? <p>此候選已核准。</p> : <>
        <strong>{approved ? `相較核准 v${approved} 的異動欄位` : '初次覆核名片欄位'}</strong>
        {candidate.diff.changes.length ? candidate.diff.changes.map(key => <details key={key}>
          <summary>{key}</summary>
          <pre>{JSON.stringify(key === 'card_url' ? r.card_url : candidate.card[key], null, 2) ?? '候選已移除此欄位'}</pre>
        </details>) : <p>名片欄位無異動。</p>}
      </>}
      <details><summary>檢視完整候選名片</summary><pre>{JSON.stringify(candidate.card, null, 2)}</pre></details>
    </> : null}
    {scope ? <p>Workspace <strong>{scope.workspace_id}</strong> ／ Project <strong>{scope.project_id}</strong>
      {grant ? ` · 授權 v${grant.revision}（${grant.enabled ? '有效' : grant.revision ? '已撤回' : '尚未授權'}）` : null}</p> : null}
    {selfSync && discovered !== approved ? <p>本次由你同步，請交由登錄者與同步者以外的具名管理者核准。</p> : null}
    {message ? <p role="status">{message}</p> : null}
    {canGrant ? <ReadFeedback resource={grantRead} label="Workspace 授權" /> : null}
    {!action ? <div className="ag-actions">
      <Button disabled={loading} onClick={() => open('sync')}>{labels.sync}</Button>
      {candidate && discovered !== approved ? <Button disabled={loading || !healthy || selfSync} onClick={() => open('approve')}>{labels.approve}</Button> : null}
      <Button disabled={loading} onClick={() => open('toggle')}>{labels.toggle}</Button>
      {canGrant ? <>
        <Button disabled={loading || !grant || grant.enabled} onClick={() => open('grant')}>{labels.grant}</Button>
        <Button disabled={loading || !grant?.enabled} onClick={() => open('revoke')}>{labels.revoke}</Button>
      </> : null}
      {scope ? <Button disabled={loading || !canAssign} onClick={() => open('assign')}>{labels.assign}</Button> : null}
      <Button disabled={loading} onClick={reload}>重新讀取</Button>
    </div> : <AdminForm title={labels[action]} submit={'確認' + labels[action]} onCancel={() => open()} onSave={save}
      onConflictReload={() => { open(); reload(); }}
      danger={action === 'revoke' || (action === 'toggle' && agent.enabled)} disabled={loading || !!problem} focusOnMount>
      <p>公司 Agent「{agent.name}」 · {id}</p>
      {action === 'sync' ? <p>成功同步會建立新候選版本，需由其他管理者覆核。</p> : null}
      {action === 'toggle' ? <p>變更將影響所有使用此 Agent 的 Workspace。</p> : null}
      {action === 'approve' ? <>
        <p>核准 v{discovered}。登錄者及本次同步者不可自核。請依實際輸入、輸出與互動能力修訂範本，發布時須使用相同契約。</p>
        <TextAreaField label="業務契約（JSON）" name="contract" rows={16} required spellCheck={false}
          value={contract} onChange={event => setContract(event.target.value)} />
        {problem ? <p role="alert">{problem}</p> : null}
        <label className="admin-check"><input type="checkbox" required />已核對名片差異與業務契約</label>
      </> : null}
      {(action === 'grant' || action === 'revoke') && grant ? <GrantFields workspace={grant.workspace_id} revision={grant.revision} /> : null}
      {action === 'assign' ? <p>將 {scope?.workspace_id}／{scope?.project_id} 固定至核准 v{approved}。請確認 Workspace 已授權且 Project 允許此能力。</p> : null}
      {action === 'approve' ? <TextField label="理由" name="reason" required maxLength={256} pattern=".*\S.*" /> : null}
    </AdminForm>}
  </>;
}

function GrantFields({ workspace, revision }: { workspace: string; revision: number }) {
  return <>
    <p>目前授權版本 v{revision}，適用 {workspace} 內所有 Project。撤權保留原分配並阻擋新分配。</p>
    <TextField label="理由" name="reason" required maxLength={256} pattern=".*\S.*" />
  </>;
}

// Grant-only managers cannot read the company catalog or the upstream connection.
export function RemoteWorkspaceGrant({ client, session, workspace, onChanged }: {
  client: AdminClient; session: AdminSession; workspace: string; onChanged?: () => void;
}) {
  const api = useMemo(() => remoteAPI(client.request), [client]);
  const [target, setTarget] = useState<Awaited<ReturnType<API['readGrant']>>>();
  const [message, setMessage] = useState('');
  useUnsavedChanges(Boolean(target));
  if (session.actor.kind !== 'human' || !workbenchAction(session, 'provider.grant.write', { workspace_id: workspace })) return null;
  return <details className="admin-details remote-agent">
    <summary>遠端 Agent 的 Workspace 授權</summary>
    {target ? <AdminForm key="confirm" title={target.enabled ? '撤回 Workspace 授權' : '授權 Workspace'} focusOnMount
      submit={target.enabled ? '確認撤權' : '確認授權'} danger={target.enabled} onCancel={() => setTarget(undefined)}
      onConflictReload={() => setTarget(undefined)}
      onSave={async data => {
        const result = await api.grant(workspace, target.agent_id, !target.enabled, target.revision, field(data, 'reason').trim());
        setMessage(`${workspace} ／ ${target.agent_id} 已${result.enabled ? '授權' : '撤權'}，授權版本 v${result.revision}。`);
        setTarget(undefined);
        onChanged?.();
      }}>
      <p>遠端 Agent · {target.agent_id} · {target.enabled ? '已授權' : '未授權'}</p>
      <GrantFields workspace={workspace} revision={target.revision} />
    </AdminForm> : <AdminForm key="target" title={workspace} submit="核對授權對象" success={message}
      onSave={async data => {
        setMessage('');
        setTarget(await api.readGrant(workspace, field(data, 'agent_id')));
      }}>
      <TextField label="遠端 Agent ID" name="agent_id" required {...identifier} />
    </AdminForm>}
  </details>;
}

export function RemoteAssignment({ assignment }: { assignment: WorkspaceAgentAssignment }) {
  return <p>遠端 A2A · {assignment.agent.capability} · 固定 v{assignment.remote_revision} · 分配 v{assignment.revision}
    {' · '}{assignment.grant_enabled ? 'Workspace 已授權' : 'Workspace 未授權'}</p>;
}
