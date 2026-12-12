import { useCallback, useMemo, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminScope } from './api';
import { AdminForm, DateTime, field, identifier, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from './components';
import { ConnectionSummary, ProviderCredentials } from './outbound-sessions-view';
import { scopedHref } from './routes';
import { RudyEntry, useRudyPageContext } from './rudy-context';
import { DetailHeader } from './workbench-shell';
import { providerAPI } from './workbench-api';
import type { Provider, ProviderConnectionMode, ProviderKind } from './workbench-api';
import './providers.css';

const kinds: Record<ProviderKind, string> = { openai_compatible: 'OpenAI 相容 API', mcp_manager: 'MCP AI Manager' };
const syncLabels: Record<string, string> = { pending: '待同步', succeeded: '同步成功', failed: '同步失敗' };

type ProviderAPI = ReturnType<typeof providerAPI>;

export function ProvidersPage({ request, scope, id, detail, creating, canReadCatalog, canConfigure, canGrant }: {
  request: AdminRequest; scope: AdminScope; id: string; detail?: string; creating: boolean; canReadCatalog: boolean; canConfigure: boolean; canGrant: boolean;
}) {
  const api = useMemo(() => providerAPI(request), [request]);
  const providers = useAdminRead(api.list, undefined, canReadCatalog);
  const workspace = scope.workspace_id;
  const readGrants = useCallback((signal: AbortSignal) => api.grants(workspace!, signal), [api, workspace]);
  const grants = useAdminRead(readGrants, undefined, Boolean(workspace && canGrant));
  const list = scopedHref('providers', scope);
  const href = (id: string, view?: string) => scopedHref('providers', scope, id, view);
  const selected = providers.data?.find(provider => provider.id === id);
  const createQuery = list.includes('?') ? '&create=1' : '?create=1';
  return <>
    {id ? <DetailHeader title={selected?.name ?? 'Provider'} id={selected?.id} backHref={list} backLabel="返回 Provider 清單" />
      : <PageHeader title="Provider 與模型" actions={canConfigure && providers.data && !providers.error
        ? <a className="button primary" href={list + createQuery}>新增 Provider</a> : undefined} />}
    <ReadFeedback resource={providers} label="Provider" />
    {!id && creating && canConfigure && providers.data && !providers.error ? <Panel title="新增 Provider">
      <ProviderForm api={api} onSaved={provider => {
        providers.reload();
        window.location.hash = href(provider.id);
      }} onCancel={() => { window.location.hash = list; }} />
    </Panel> : null}
    {!id && canGrant && workspace ? <WorkspaceProviderGrants api={api} workspace={workspace} read={grants} providers={providers.data} /> : null}
    {!id && !canReadCatalog && !workspace ? <EmptyState title="請選擇要管理 Provider 的 Workspace" /> : null}
    {!id && providers.data ? <Panel title="Provider 清單" flush actions={<Button compact onClick={() => {
      providers.reload();
      grants.reload();
    }} disabled={providers.loading}>重新整理</Button>}>
      {providers.data.length ? <DataTable caption="Provider 清單" className="provider-list">
        <thead><tr><th scope="col">Provider</th><th scope="col">類型</th><th scope="col">狀態</th><th scope="col">連線</th>
          <th scope="col">最近成功同步</th>{workspace && canGrant ? <th scope="col">Workspace 使用權</th> : null}</tr></thead>
        <tbody>{providers.data.map(provider => <tr key={provider.id}>
          <th scope="row"><a href={href(provider.id)}>{provider.name}</a><code className="admin-subline">{provider.id}</code></th>
          <td data-label="類型">{kinds[provider.kind] ?? provider.kind}</td><td data-label="狀態"><ProviderState provider={provider} /></td>
          <td data-label="連線">{provider.connection_mode === 'outbound' ? <ConnectionSummary source={provider} /> : <span className="ag-hint">主動連線</span>}</td>
          <td data-label="最近成功同步">{provider.last_sync_success_at ? <DateTime value={provider.last_sync_success_at} /> : '尚未同步成功'}</td>
          {workspace && canGrant ? <td data-label="Workspace 使用權">{grants.data
            ? grants.data.some(grant => grant.provider_id === provider.id && grant.enabled) ? '已授權' : '未授權'
            : '—'}</td> : null}
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="尚無 Provider" heading="h3" />}
    </Panel> : null}
    {id && (!canReadCatalog || providers.data && !selected) ? <Notice message="目前無法查閱這個 Provider。" /> : null}
    {selected && !providers.error ? <ProviderDetails key={selected.id} api={api} provider={selected} canConfigure={canConfigure}
      reload={providers.reload} editing={detail === 'edit'} editHref={href(id, 'edit')} viewHref={href(id)}
      grant={workspace && canGrant ? { workspace, read: grants } : undefined} /> : null}
  </>;
}

type GrantRead = ReturnType<typeof useAdminRead<Awaited<ReturnType<ProviderAPI['grants']>>>>;

function WorkspaceProviderGrants({ api, workspace, read, providers }: {
  api: ProviderAPI; workspace: string; read: GrantRead; providers?: Provider[];
}) {
  const [revocation, setRevocation] = useState<string>();
  const [message, setMessage] = useState('');
  const grants = read.data ?? [];
  return <Panel title="Workspace 使用權" actions={<Button compact disabled={read.loading} onClick={read.reload}>重新整理授權</Button>}>
    <p>Workspace <code>{workspace}</code></p>
    <ReadFeedback resource={read} label="Workspace 授權" />
    {message ? <p className="admin-success" role="status">{message}</p> : null}
    {read.data && !read.error ? <>
      {grants.length ? <DataTable caption="Workspace 的 Provider 授權" className="provider-grants">
        <thead><tr><th scope="col">Provider ID</th><th scope="col">使用權</th><th scope="col">操作</th></tr></thead>
        <tbody>{grants.map(grant => <tr key={grant.provider_id}>
          <th scope="row"><code>{grant.provider_id}</code></th>
          <td>{grant.enabled ? '已授權' : '已撤回'}</td>
          <td>{grant.enabled ? <Button compact disabled={read.loading} onClick={() => setRevocation(grant.provider_id)}>撤回</Button> : null}</td>
        </tr>)}</tbody>
      </DataTable> : <EmptyState heading="h3" title="此 Workspace 尚無 Provider 授權" />}
      {revocation ? <AdminForm key={revocation} title={`撤回 ${revocation} 的使用權`} submit="確認撤回" danger
        disabled={read.loading} onCancel={() => setRevocation(undefined)} onSave={async () => {
          await api.setGrant(workspace, revocation, false);
          setRevocation(undefined);
          setMessage(`已撤回 ${revocation} 的使用權。`);
          read.reload();
        }}>
        <p className="ag-hint">撤回後，此 Workspace 的新綁定與派工將無法使用這個 Provider。</p>
      </AdminForm> : <AdminForm title="授予 Provider 使用權" submit="授予使用權" disabled={read.loading} onSave={async (data, form) => {
        const id = field(data, 'provider');
        await api.setGrant(workspace, id, true);
        form.reset();
        setMessage(`已授權 ${id}。`);
        read.reload();
      }}>
        {providers ? <Field label="Provider" required>{control => <select {...control} name="provider" defaultValue="">
          <option value="">選擇 Provider</option>
          {providers.filter(provider => !grants.some(grant => grant.provider_id === provider.id && grant.enabled))
            .map(provider => <option key={provider.id} value={provider.id}>{provider.name} · {provider.id}</option>)}
        </select>}</Field> : <TextField label="Provider ID" name="provider" required {...identifier} />}
      </AdminForm>}
    </> : null}
  </Panel>;
}

function ProviderState({ provider }: { provider: Provider }) {
  return <StatusBadge tone={provider.enabled && provider.available ? 'success' : 'neutral'}>
    {provider.enabled ? provider.available ? '可用' : '未就緒' : '已停用'}
  </StatusBadge>;
}

function ProviderDetails({ api, provider, canConfigure, reload, editing, editHref, viewHref, grant }: {
  api: ProviderAPI; provider: Provider; canConfigure: boolean; reload: () => void;
  editing: boolean; editHref: string; viewHref: string;
  grant?: { workspace: string; read: GrantRead };
}) {
  const readModels = useCallback((signal: AbortSignal) => api.models(provider.id, signal), [api, provider.id]);
  const models = useAdminRead(readModels);
  const action = useAdminAction();
  const outbound = provider.connection_mode === 'outbound';
  const grantRow = !grant?.read.error ? grant?.read.data?.find(item => item.provider_id === provider.id) : undefined;
  const grantBlocker = grant?.read.data && !grant.read.error && !grantRow?.enabled
    ? grantRow ? 'workspace_grant_revoked' : 'workspace_grant_missing' : undefined;
  const providerBlocker = !provider.enabled ? 'provider_disabled' : !provider.available ? 'provider_unavailable' : undefined;
  const reasonCode = providerBlocker ?? grantBlocker;
  const rudySource = useMemo(() => ({ providerId: provider.id, reasonCode }), [provider.id, reasonCode]);
  useRudyPageContext(rudySource);
  const refresh = () => { reload(); models.reload(); };
  const sync = () => { void action.run(async () => {
    try { await api.sync(provider.id); } finally { refresh(); }
  }); };
  return <>
    <Panel title="連線與同步" actions={canConfigure && !editing ? <a className="button" href={editHref}>編輯 Provider</a> : undefined}>
      <dl className="workbench-facts">
        <div><dt>狀態</dt><dd><ProviderState provider={provider} /></dd></div>
        <div><dt>類型</dt><dd>{kinds[provider.kind] ?? provider.kind}</dd></div>
        <div><dt>連線模式</dt><dd>{provider.connection_mode === 'outbound' ? 'Outbound（服務主動連入）' : 'Inbound（Gateway 連出）'}</dd></div>
        {outbound ? <div><dt>連線狀態</dt><dd><ConnectionSummary source={provider} /></dd></div>
          : <div><dt>端點</dt><dd><code>{provider.endpoint}</code></dd></div>}
        <div><dt>憑證狀態</dt><dd>{provider.credential_configured ? '已設定' : '未設定'}</dd></div>
        <div><dt>設定版本</dt><dd>v{provider.version}</dd></div>
        <div><dt>同步結果</dt><dd>{syncLabels[provider.sync_status] ?? provider.sync_status}
          {provider.sync_error_code ? <code className="admin-subline">{provider.sync_error_code}</code> : null}</dd></div>
        {provider.last_sync_attempt_at ? <div><dt>最近同步嘗試</dt><dd><DateTime value={provider.last_sync_attempt_at} /></dd></div> : null}
        <div><dt>最近成功同步</dt><dd>{provider.last_sync_success_at ? <DateTime value={provider.last_sync_success_at} /> : '尚未同步成功'}</dd></div>
        {provider.manager_revision !== undefined ? <div><dt>Manager 版本</dt><dd>{provider.manager_revision}</dd></div> : null}
        {provider.max_workers !== undefined && provider.busy_workers !== undefined ? <div><dt>最近同步的推論容量</dt><dd>使用中 {provider.busy_workers} ／ 上限 {provider.max_workers}</dd></div> : null}
        {provider.available_until ? <div><dt>能力宣告有效至</dt><dd><DateTime value={provider.available_until} /></dd></div> : null}
      </dl>
      {action.error ? <Notice message={action.error} /> : null}
      <div className="ag-actions">
        {canConfigure && !outbound ? <Button onClick={sync} disabled={action.busy}>{action.busy ? '處理中…' : '同步模型清冊'}</Button> : null}
        <Button onClick={refresh}>重新整理</Button>
        {providerBlocker ? <RudyEntry source={{ providerId: provider.id, reasonCode: providerBlocker }} /> : null}
      </div>
      {editing && canConfigure ? <ProviderForm key={provider.version} api={api} provider={provider} onSaved={() => {
        refresh();
        window.location.hash = viewHref;
      }} onCancel={() => { window.location.hash = viewHref; }} onConflict={reload} /> : null}
    </Panel>
    {outbound && canConfigure ? <ProviderCredentials providerId={provider.id} api={{
      issue: api.issueCredential, rotate: api.rotateCredential, revoke: api.revokeCredential,
    }} /> : null}
    {grant ? <Panel title="Workspace 使用權">
      <p>Workspace <code>{grant.workspace}</code></p>
      <ReadFeedback resource={grant.read} label="Workspace 授權" />
      {grantBlocker ? <RudyEntry source={{ providerId: provider.id, reasonCode: grantBlocker }} /> : null}
      {grant.read.data && !grant.read.error ? (() => {
        const enabled = Boolean(grantRow?.enabled);
        return <AdminForm key={String(enabled)} title={enabled ? '已授權' : '未授權'}
          submit={enabled ? '撤回使用權' : '授予使用權'} danger={enabled}
          onSave={async () => {
            await api.setGrant(grant.workspace, provider.id, !enabled);
            grant.read.reload();
          }}>
          {enabled ? <p className="ag-hint">撤回後，此 Workspace 的新綁定與派工將無法使用這個 Provider。</p> : null}
        </AdminForm>;
      })() : null}
    </Panel> : null}
    <Panel title="已探索模型" flush>
      <ReadFeedback resource={models} label="模型清冊" />
      {models.data?.length ? <DataTable caption="Provider 模型清冊">
        <thead><tr><th scope="col">模型 ID</th><th scope="col">來源狀態</th><th scope="col">全域設定</th>{canConfigure ? <th scope="col">操作</th> : null}</tr></thead>
        <tbody>{models.data.map(model => {
          const reason = !model.present ? 'model_not_in_catalog' : !model.enabled ? 'model_disabled' : reasonCode;
          return <tr key={model.model_id}>
            <th scope="row"><code>{model.model_id}</code></th>
            <td>{model.present ? '來源已回報' : '最近成功清冊未包含'}</td>
            <td>{model.enabled ? '啟用' : '停用'}
              {reason ? <div><RudyEntry source={{ providerId: provider.id, modelId: model.model_id, reasonCode: reason }} /></div> : null}
            </td>
            {canConfigure ? <td><Button compact disabled={action.busy || models.loading || Boolean(models.error)}
              onClick={() => { void action.run(async () => { await api.setModel(provider.id, model.model_id, !model.enabled); models.reload(); }); }}>
              {model.enabled ? '停用模型' : '啟用模型'}
            </Button></td> : null}
          </tr>;
        })}</tbody>
      </DataTable> : models.data ? <EmptyState heading="h3" title="清冊尚無模型" /> : null}
    </Panel>
  </>;
}

function ProviderForm({ api, provider, onSaved, onCancel, onConflict }: {
  api: ProviderAPI; provider?: Provider; onSaved: (provider: Provider) => void; onCancel: () => void; onConflict?: () => void;
}) {
  const [kind, setKind] = useState<ProviderKind>(provider?.kind ?? 'openai_compatible');
  const [mode, setMode] = useState<ProviderConnectionMode>(provider?.connection_mode ?? 'inbound');
  const outbound = kind === 'mcp_manager' && mode === 'outbound';
  return <AdminForm title={provider ? 'Provider 設定' : 'Provider 基本資料'} submit="儲存 Provider"
    onCancel={onCancel} onConflictReload={onConflict} onSave={async (data, form) => {
      const credential = field(data, 'credential');
      const input = form.elements.namedItem('credential') as HTMLInputElement;
      input.value = '';
      const saved = await api.save(provider?.id ?? field(data, 'id'), {
        kind,
        name: field(data, 'name').trim(), endpoint: outbound ? '' : field(data, 'endpoint').trim(),
        ...(kind === 'mcp_manager' && (provider?.connection_mode || mode === 'outbound') ? { connection_mode: mode } : {}),
        enabled: data.has('enabled'), expected_version: provider?.version ?? 0,
        credential: outbound ? undefined : credential || (data.has('clear_credential') ? '' : undefined),
      });
      onSaved(saved);
    }}>
    {!provider ? <div className="admin-filter-bar">
      <TextField name="id" label="Provider ID" required {...identifier} />
      <Field label="類型" required>{control => <select {...control} name="kind" value={kind}
        onChange={event => setKind(event.currentTarget.value as ProviderKind)}>
        {Object.entries(kinds).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
      </select>}</Field>
    </div> : null}
    {kind === 'mcp_manager' ? <Field label="連線模式" required
      hint={provider ? '連線模式建立後不可變更。' : 'Inbound：Gateway 連到端點同步清冊。Outbound：推論供應服務主動連入，不填端點。'}>
      {control => <select {...control} name="connection_mode" value={mode} disabled={Boolean(provider)}
        onChange={event => setMode(event.currentTarget.value as ProviderConnectionMode)}>
        <option value="inbound">Inbound（Gateway 連出）</option><option value="outbound">Outbound（服務主動連入）</option>
      </select>}</Field> : null}
    <div className="admin-filter-bar">
      <TextField label="名稱" name="name" defaultValue={provider?.name} required maxLength={256} />
      {outbound ? null : <TextField label="端點" name="endpoint" type="url" required defaultValue={provider?.endpoint} />}
    </div>
    {outbound ? <p className="ag-hint">Outbound Provider 不設端點與憑證欄位；儲存後於詳情頁核發 outbound 憑證。</p> : <>
    <TextField label="新憑證" name="credential" type="password" autoComplete="new-password"
      hint={provider ? '端點未變更時，留空會保留目前憑證。變更端點時可同時提供新憑證。' : undefined} />
    {provider?.credential_configured ? <label className="admin-check"><input type="checkbox" name="clear_credential" />清除已設定的憑證</label> : null}
    </>}
    <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={provider?.enabled ?? true} />啟用 Provider</label>
  </AdminForm>;
}
