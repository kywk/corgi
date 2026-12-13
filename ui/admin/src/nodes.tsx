import { useCallback, useId, useState } from 'react';
import { Button, DataTable, EmptyState, Field, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { BadgeTone } from '@agent-gateway/ui';
import type { NodeAgentResourceCapabilities } from './agent-resources/agent-resource-metadata';
import type { AdminClient, AdminRequest, AdminScope, GatewayNode, NodeProjectScope, NodeSettings } from './api';
import { ConnectionSummary, WorkerPools } from './outbound-sessions/outbound-sessions-view';
import { AdminForm, DateTime, field, idHint, identifier, IdentifierList, isIdentifier, OneTimeToken, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from './components';

const health: Record<GatewayNode['status'], { label: string; tone: BadgeTone }> = {
  online: { label: '在線', tone: 'success' },
  busy: { label: '忙碌', tone: 'active' },
  draining: { label: '排空中', tone: 'active' },
  offline: { label: '離線', tone: 'neutral' },
};

const seatRefreshMs = 5000;

type NodeWithAgentResources = GatewayNode & { agent_resource_capabilities?: NodeAgentResourceCapabilities | null };
type AvailableNode = Pick<GatewayNode, 'node_id' | 'name' | 'kind' | 'mode' | 'status' | 'capacity' |
  'available_slots' | 'last_heartbeat_at' | 'ready_model_ids'> & { model_route: string };

export function ProjectNodeAvailability({ request, scope, embedded = false }: {
  request: AdminRequest; scope: AdminScope; embedded?: boolean;
}) {
  const { workspace_id, project_id } = scope;
  const read = useCallback(async (signal: AbortSignal) => {
    const query = new URLSearchParams({ workspace_id: workspace_id!, ...(project_id ? { project_id } : {}) });
    return (await request<{ nodes: AvailableNode[] }>(`/nodes/availability?${query}`, { signal })).nodes;
  }, [request, workspace_id, project_id]);
  const nodes = useAdminRead(read, seatRefreshMs);
  return <>
    {!embedded ? <PageHeader title="Project 節點席位" /> : null}
    <Panel title="執行節點可用量" flush actions={<Button compact onClick={nodes.reload} disabled={nodes.loading}>重新整理</Button>}>
      <ReadFeedback resource={nodes} label="Project 節點席位" />
      {nodes.data?.length ? <DataTable caption="Project 節點席位">
        <thead><tr><th scope="col">節點</th><th scope="col">狀態</th><th scope="col">可用／上限</th>
          <th scope="col">就緒模型</th><th scope="col">最後心跳</th></tr></thead>
        <tbody>{nodes.data.map(node => <tr key={node.node_id}>
          <th scope="row">{node.name}<code className="admin-subline">{node.node_id}</code>
            <small className="admin-subline">{node.kind} · {node.model_route}</small></th>
          <td><StatusBadge tone={health[node.status]?.tone ?? 'neutral'}>{health[node.status]?.label ?? node.status}</StatusBadge></td>
          <td className="admin-seat-count"><strong>{node.available_slots}</strong>／{node.capacity}</td>
          <td><IdentifierList values={node.ready_model_ids ?? []} /></td>
          <td><DateTime value={node.last_heartbeat_at} /></td>
        </tr>)}</tbody>
      </DataTable> : nodes.data ? <EmptyState heading="h3" title="此 Project 尚無可用的執行節點" /> : null}
    </Panel>
  </>;
}

export function NodesPage({ client }: { client: AdminClient }) {
  const resource = useAdminRead<NodeWithAgentResources[]>(client.nodes, seatRefreshMs);
  const [editing, setEditing] = useState<{ id: string } | 'new'>();
  const [issued, setIssued] = useState<{ node: GatewayNode; token: string }>();
  const [message, setMessage] = useState('');
  const [query, setQuery] = useState('');
  const keyword = query.trim().toLowerCase();
  const nodeScopeLabels = (node: GatewayNode) => (node.projects ?? []).map(item => `${item.workspace_id}/${item.project_id}`);
  const nodes = resource.data?.filter(node => [node.node_id, node.name, node.pool_id, ...nodeScopeLabels(node),
    ...(node.capabilities ?? []), ...(node.ready_model_ids ?? [])].some(value => value.toLowerCase().includes(keyword)));
  const editedNode = editing && editing !== 'new' ? resource.data?.find(node => node.node_id === editing.id) : undefined;
  const showEditor = editing === 'new' || Boolean(editedNode);
  const locked = Boolean(issued || showEditor || resource.loading || resource.error);
  return <>
    <PageHeader title="執行節點" description="配置 Manager 與 Worker 的資源池、席位及 Project 授權。"
      actions={<Button variant="primary" disabled={locked} onClick={() => { setEditing('new'); setMessage(''); }}>登錄節點</Button>} />
    {issued ? <OneTimeToken key={issued.node.node_id} title={`節點「${issued.node.name}」的憑證`} token={issued.token} onDismiss={() => setIssued(undefined)} /> : null}
    {message ? <p className="admin-success" role="status">{message}</p> : null}
    {showEditor ? <Panel title={editedNode?.name ?? '登錄節點'}>
      <NodeForm key={editedNode?.node_id ?? 'new'} node={editedNode}
        onCancel={() => setEditing(undefined)} onSave={async (id, settings, enabled) => {
          if (editing === 'new') setIssued(await client.createNode({ id, ...settings }));
          else {
            const saved = await client.updateNode(id, { ...settings, enabled });
            setMessage(`已儲存節點「${saved.name}」。`);
          }
          setEditing(undefined);
          resource.reload();
        }} />
    </Panel> : null}
    {resource.data ? <dl className="project-summary" aria-label="節點總覽">
      <div><dt>節點總數</dt><dd>{resource.data.length}</dd></div>
      <div><dt>已啟用節點</dt><dd>{resource.data.filter(node => node.enabled).length}</dd></div>
      <div><dt>資源池</dt><dd>{new Set(resource.data.map(node => node.pool_id)).size}</dd></div>
    </dl> : null}
    <ReadFeedback resource={resource} label="執行節點" />
    {nodes ? <Panel title="節點清單" flush actions={<Button compact disabled={resource.loading} onClick={resource.reload}>重新整理</Button>}>
      <div className="admin-list-tools">
        <TextField label="搜尋節點" type="search" placeholder="節點、資源池、能力或模型" value={query}
          onChange={event => setQuery(event.currentTarget.value)} />
        <span className="admin-result-count" role="status">{nodes.length} 個節點</span>
      </div>
      {nodes.length ? <DataTable caption="執行節點清單">
        <thead><tr><th scope="col">節點</th><th scope="col">資源池／Project</th><th scope="col">狀態</th><th scope="col">連線</th><th scope="col">可用席位／節點上限</th>
          <th scope="col">最後心跳</th><th scope="col">操作</th></tr></thead>
        <tbody>{nodes.map(node => {
          const state = node.enabled ? health[node.status] : { label: '已停用', tone: 'neutral' as const };
          return <tr key={node.node_id}>
            <th scope="row"><strong>{node.name}</strong><code className="admin-subline">{node.node_id}</code>
              <span className="admin-subline ag-hint">{node.kind === 'manager' ? 'Manager' : 'Worker'} · {node.mode === 'managed' ? '受管' : '自管'}</span>
              <NodeCapabilities node={node} /></th>
            <td><code>{node.pool_id}</code><IdentifierList values={nodeScopeLabels(node)} /></td>
            <td><StatusBadge tone={state.tone}>{state.label}</StatusBadge></td>
            <td><ConnectionSummary source={node} /></td>
            <td className="admin-seat-count"><strong>{node.available_slots}</strong>／{node.capacity}<WorkerPools pools={node.worker_pools} /></td>
            <td><DateTime value={node.last_heartbeat_at} /></td>
            <td><Button compact disabled={locked} aria-label={`編輯節點 ${node.node_id}`} onClick={() => { setEditing({ id: node.node_id }); setMessage(''); }}>編輯</Button></td>
          </tr>;
        })}</tbody>
      </DataTable> : <EmptyState title={keyword ? '沒有符合條件的節點' : '尚無執行節點'} text={keyword ? '調整搜尋文字，或清除搜尋以查看全部節點。' : '登錄節點後，將憑證部署到執行環境完成報到。'} heading="h3" />}
    </Panel> : null}
    <ResourcePoolPanel client={client} poolIds={[...new Set(resource.data?.map(node => node.pool_id))].sort()} onSaved={resource.reload} />
  </>;
}

function NodeCapabilities({ node }: { node: NodeWithAgentResources }) {
  const resources = node.agent_resource_capabilities;
  return <details className="admin-details">
    <summary>能力與就緒模型</summary>
    <dl>
      <div><dt>能力</dt><dd><IdentifierList values={node.capabilities} /></dd></div>
      <div><dt>就緒模型</dt><dd><IdentifierList values={node.ready_model_ids} /></dd></div>
      <div><dt>Agent 資源能力</dt><dd>{resources ? '已協商' : '未協商'}</dd></div>
      {resources ? <>
        <div><dt>Manifest 版本</dt><dd><IdentifierList values={resources.manifest_versions.map(String)} /></dd></div>
        <div><dt>內容格式</dt><dd><IdentifierList values={resources.content_formats} /></dd></div>
        <div><dt>正文容量上限</dt><dd>{resources.max_resolved_text_bytes.toLocaleString('zh-TW')} 位元組</dd></div>
      </> : null}
    </dl>
  </details>;
}

function ResourcePoolPanel({ client, poolIds, onSaved }: {
  client: AdminClient; poolIds: string[]; onSaved: () => void;
}) {
  const listId = useId();
  const [lookup, setLookup] = useState<{ id: string }>();
  return <Panel title="實體資源池">
    <div className="ag-stack">
      <search>
        <form className="admin-pool-lookup" aria-label="查詢資源池" method="get" onSubmit={event => {
          event.preventDefault();
          setLookup({ id: field(new FormData(event.currentTarget), 'pool_id') });
        }}>
          <TextField label="資源池 ID" name="pool_id" required {...identifier} list={listId}
            hint="可選擇現有節點的資源池，或輸入新資源池的 ID。" />
          <datalist id={listId}>{poolIds.map(id => <option key={id} value={id} />)}</datalist>
          <Button type="submit">查詢資源池</Button>
        </form>
      </search>
      {lookup ? <ResourcePoolEditor key={lookup.id} client={client} lookup={lookup} onSaved={onSaved} /> : null}
    </div>
  </Panel>;
}

function ResourcePoolEditor({ client, lookup, onSaved }: {
  client: AdminClient; lookup: { id: string }; onSaved: () => void;
}) {
  const resource = useAdminRead(useCallback(signal => client.resourcePool(lookup.id, signal), [client, lookup]), seatRefreshMs);
  const [success, setSuccess] = useState('');
  const pool = resource.data;
  return <>
    <ReadFeedback resource={resource} label="資源池" />
    {pool ? <>
      <div className="ag-actions">
        <code>{pool.pool_id}</code>
        {pool.capacity === 0 ? <StatusBadge tone="active">暫停新派工</StatusBadge> : null}
      </div>
      {pool.capacity !== null && pool.capacity > 0 ? <div className="admin-pool-usage">
        <label>席位使用量 <strong>{pool.occupied_slots}／{pool.capacity}</strong>
          <meter min={0} max={pool.capacity} value={Math.min(pool.capacity, pool.occupied_slots)}
            aria-valuetext={`已用 ${pool.occupied_slots} 席，上限 ${pool.capacity} 席`} />
        </label>
        {pool.occupied_slots > pool.capacity ? <p className="ag-hint">已用席位超過目前上限，待任務釋放席位後才能繼續派工。</p> : null}
      </div> : null}
      <dl className="admin-pool-stats">
        <div><dt>池總容量</dt><dd>{pool.capacity ?? '未設上限'}</dd></div>
        <div><dt>已用席位</dt><dd>{pool.occupied_slots}</dd></div>
        <div><dt>池內可用席位</dt><dd>{pool.available_slots ?? '依節點及 Project 限制'}</dd></div>
      </dl>
      <AdminForm title="設定池總容量" submit="儲存容量" success={success} onSave={async data => {
        setSuccess('');
        const value = field(data, 'capacity');
        const saved = await client.saveResourcePool(pool.pool_id, value === '' ? null : Number(value));
        resource.replace(saved);
        resource.reload();
        onSaved();
        setSuccess(saved.capacity === null ? '已取消池容量上限。' : `已儲存池總容量 ${saved.capacity}。`);
      }}>
        <TextField label="池總容量" name="capacity" type="number" min={0} max={2_147_483_647} step={1}
          defaultValue={pool.capacity ?? ''} hint="同池節點共用席位。留空可取消上限。輸入 0 會暫停新派工，已保留的席位仍計入使用量。" />
      </AdminForm>
    </> : null}
  </>;
}

function parseNodeProjects(raw: string): NodeProjectScope[] {
  const seen = new Set<string>();
  const scopes: NodeProjectScope[] = [];
  for (const token of raw.split(/[\s,]+/).filter(Boolean)) {
    const slash = token.indexOf('/');
    const workspace_id = slash > 0 ? token.slice(0, slash) : '';
    const project_id = slash > 0 ? token.slice(slash + 1) : '';
    if (!isIdentifier(workspace_id) || !isIdentifier(project_id)) {
      throw new Error(`「${token}」格式無效，請使用 workspace_id/project_id（每行或逗號分隔）。`);
    }
    const key = `${workspace_id}/${project_id}`;
    if (!seen.has(key)) {
      seen.add(key);
      scopes.push({ workspace_id, project_id });
    }
  }
  return scopes;
}

function NodeForm({ node, onCancel, onSave }: {
  node?: GatewayNode; onCancel: () => void; onSave: (id: string, values: NodeSettings, enabled: boolean) => Promise<void>;
}) {
  return <AdminForm title={node ? '編輯節點設定' : '新增節點設定'} submit={node ? '儲存節點' : '登錄並核發憑證'} onCancel={onCancel}
    onSave={data => {
      const textarea = document.querySelector<HTMLTextAreaElement>('textarea[name="projects"]');
      let projects: NodeProjectScope[];
      try {
        projects = parseNodeProjects(field(data, 'projects'));
        textarea?.setCustomValidity('');
      } catch (cause) {
        const message = cause instanceof Error ? cause.message : '授權範圍格式無效。';
        textarea?.setCustomValidity(message);
        textarea?.reportValidity();
        return Promise.reject(cause);
      }
      return onSave(node?.node_id ?? field(data, 'id'), {
        name: field(data, 'name').trim(),
        kind: field(data, 'kind') === 'manager' ? 'manager' : 'worker',
        mode: field(data, 'mode') === 'self_managed' ? 'self_managed' : 'managed',
        pool_id: field(data, 'pool_id'),
        capacity: Number(field(data, 'capacity')),
        projects,
      }, data.has('enabled'));
    }}>
    {node ? null : <TextField label="節點 ID" name="id" required hint={idHint} {...identifier} />}
    <TextField label="名稱" name="name" required defaultValue={node?.name} />
    <div className="admin-numeric">
      <Field label="節點類型" required>{control => <select {...control} name="kind" defaultValue={node?.kind ?? 'worker'}>
        <option value="worker">Worker</option><option value="manager">Manager</option>
      </select>}</Field>
      <Field label="管理模式" required>{control => <select {...control} name="mode" defaultValue={node?.mode ?? 'managed'}>
        <option value="managed">受管</option><option value="self_managed">自管</option>
      </select>}</Field>
    </div>
    <TextField label="資源池 ID" name="pool_id" required {...identifier} defaultValue={node?.pool_id} />
    <TextField label="席位總數" name="capacity" type="number" min={1} step={1} required defaultValue={node?.capacity ?? 1} />
    <TextAreaField label="授權範圍（workspace_id/project_id）" name="projects" rows={3}
      hint="每行填一個 workspace_id/project_id，也可用逗號分隔。external 節點須恰有一項。"
      defaultValue={node?.projects?.map(item => `${item.workspace_id}/${item.project_id}`).join('\n')}
      onInput={event => event.currentTarget.setCustomValidity('')} />
    {node ? <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={node.enabled} />啟用節點</label> : null}
  </AdminForm>;
}
