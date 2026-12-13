import { Fragment, useCallback, useMemo, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { RemoteWorkspaceGrant } from '../remote-agent/remote-agent';
import type { AdminClient, AdminScope, AdminSession } from '../api';
import { AdminForm, DateTime, field, identifier, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from '../components';
import { ConnectionSummary, ProviderCredentials } from '../outbound-sessions/outbound-sessions-view';
import { adminHref, scopedHref } from '../routes';
import { RudyEntry, useRudyPageContext } from '../rudy/rudy-context';
import { DetailHeader } from '../workbench/workbench-shell';
import { providerAPI } from '../workbench/workbench-api';
import type { Provider, ProviderConnectionMode, ProviderKind } from '../workbench/workbench-api';
import { isSuperadmin, workbenchAction } from '../workbench/workbench-auth';
import { useUnsavedChanges } from '../unsaved-changes';
import { newIdentifier, providerOperations } from './providers-api';
import type { Operations } from './providers-api';
import { ConnectionSteps, ProviderModels } from './providers-models';
import { rudyChatAPI } from '../rudy/rudy-chat-api';
import './providers.css';

const kinds: Record<ProviderKind, string> = { openai_compatible: 'OpenAI 相容 API', mcp_manager: 'MCP AI Manager' };
const syncLabels: Record<string, string> = { pending: '待同步', succeeded: '同步成功', failed: '同步失敗' };

type ProviderAPI = ReturnType<typeof providerAPI>;

export function ProvidersPage({ client, session, scope, id, detail, creating, canReadCatalog, canConfigure, canGrant }: {
  client: AdminClient; session: AdminSession; scope: AdminScope; id: string; detail?: string; creating: boolean; canReadCatalog: boolean; canConfigure: boolean; canGrant: boolean;
}) {
  const { request } = client;
  const api = useMemo(() => providerAPI(request), [request]);
  const operations = useMemo(() => providerOperations(request), [request]);
  const chat = useMemo(() => rudyChatAPI(request), [request]);
  const providers = useAdminRead(api.list, id && detail !== 'edit' ? 15000 : undefined, canReadCatalog);
  const workspace = scope.workspace_id;
  const readGrants = useCallback((signal: AbortSignal) => api.grants(workspace!, signal), [api, workspace]);
  const grants = useAdminRead(readGrants, id && detail !== 'edit' ? 15000 : undefined, Boolean(workspace && canGrant));
  const list = scopedHref('providers', scope);
  const href = (id: string, view?: string) => scopedHref('providers', scope, id, view);
  const selected = providers.data?.find(provider => provider.id === id);
  const createQuery = list.includes('?') ? '&create=1' : '?create=1';
  return <>
    {id ? <DetailHeader title={selected?.name ?? 'Provider'} id={selected?.id} backHref={list} backLabel="返回 Provider 清單" />
      : <PageHeader title="AI Manager 與模型" actions={!creating && canConfigure && providers.data && !providers.error
        ? <a className="button primary" href={list + createQuery}>新增推論服務</a> : undefined} />}
    <ReadFeedback resource={providers} label="Provider" />
    {!id && creating && canConfigure && providers.data && !providers.error ? <Panel title="新增推論服務">
      <ProviderForm operations={operations} onSaved={provider => {
        providers.reload();
        window.location.hash = href(provider.id);
      }} onCancel={() => { window.location.hash = list; }} />
    </Panel> : null}
    {!id && !creating && canGrant && workspace ? <Fragment key={workspace}>
      <RemoteWorkspaceGrant client={client} session={session} workspace={workspace} />
      <WorkspaceProviderGrants api={api} workspace={workspace} read={grants} providers={providers.data} />
    </Fragment> : null}
    {!id && !canReadCatalog && !workspace ? <EmptyState title="請選擇要管理 Provider 的 Workspace" /> : null}
    {!id && !creating && providers.data ? <Panel title="Provider 清單" flush actions={<Button compact onClick={() => {
      providers.reload();
      grants.reload();
    }} disabled={providers.loading}>重新整理</Button>}>
      {providers.data.length ? <DataTable caption="Provider 清單" className="provider-list">
        <thead><tr><th scope="col">Provider</th><th scope="col">類型</th><th scope="col">狀態</th><th scope="col">連線</th>
          <th scope="col">最近成功同步</th>{workspace && canGrant ? <th scope="col">Workspace 使用權</th> : null}</tr></thead>
        <tbody>{providers.data.map(provider => <tr key={provider.id}>
          <th scope="row"><a href={href(provider.id)}>{provider.name}</a><code className="admin-subline">{provider.id}</code></th>
          <td data-label="類型">{kinds[provider.kind] ?? provider.kind}</td><td data-label="狀態"><ProviderState provider={provider} /><span className="admin-subline">{syncLabels[provider.sync_status]}</span></td>
          <td data-label="連線">{provider.connection_mode === 'outbound' ? <ConnectionSummary source={provider} /> : <span className="ag-hint">Gateway 連出</span>}</td>
          <td data-label="最近成功同步">{provider.last_sync_success_at ? <DateTime value={provider.last_sync_success_at} /> : '尚未同步成功'}</td>
          {workspace && canGrant ? <td data-label="Workspace 使用權">{grants.data && !grants.error
            ? grants.data.some(grant => grant.provider_id === provider.id && grant.enabled) ? '已授權' : '未授權'
            : '—'}</td> : null}
        </tr>)}</tbody>
      </DataTable> : <EmptyState title="尚無 Provider" heading="h3" />}
    </Panel> : null}
    {id && (!canReadCatalog || providers.data && !providers.loading && !selected) ? <Notice message="目前無法查閱這個 Provider。" /> : null}
    {selected ? <ProviderDetails key={JSON.stringify([selected.id, workspace, scope.project_id])} api={api} operations={operations}
      stale={Boolean(providers.error || providers.loading)} workspace={workspace} chat={chat} provider={selected} canConfigure={canConfigure}
      reload={providers.reload} editing={detail === 'edit'} editHref={href(id, 'edit')} viewHref={href(id)}
      grant={workspace && canGrant ? { workspace, read: grants } : undefined} /> : null}
  </>;
}

type GrantRead = ReturnType<typeof useAdminRead<Awaited<ReturnType<ProviderAPI['grants']>>>>;

function WorkspaceProviderGrants({ api, workspace, read, providers }: {
  api: ProviderAPI; workspace: string; read: GrantRead; providers?: Provider[];
}) {
  const [revocation, setRevocation] = useState<string>();
  const [change, setChange] = useState<{ id: string; enabled: boolean }>();
  const grants = read.data ?? [];
  return <Panel title="Workspace 使用權" actions={<Button compact disabled={read.loading} onClick={read.reload}>重新整理授權</Button>}>
    <p>Workspace <code>{workspace}</code></p>
    <ReadFeedback resource={read} label="Workspace 授權" />
    {change && !read.loading && !read.error && read.data && <p role="status">
      {grants.some(row => row.provider_id === change.id && row.enabled) === change.enabled
        ? change.id + (change.enabled ? ' 已授權。' : ' 已撤回使用權。') : '讀回的授權與預期不符，請重新確認。'}
    </p>}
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
          setChange({ id: revocation, enabled: false });
          read.reload();
        }}>
        <p className="ag-hint">撤回後，此 Workspace 的新綁定與派工將無法使用這個 Provider。</p>
      </AdminForm> : <AdminForm title="授予 Provider 使用權" submit="授予使用權" disabled={read.loading} onSave={async (data, form) => {
        const id = field(data, 'provider');
        await api.setGrant(workspace, id, true);
        form.reset();
        setChange({ id, enabled: true });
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
    {provider.enabled ? provider.available ? '已啟用 · 可用' : '已啟用 · 未就緒' : '已停用'}
  </StatusBadge>;
}

function ProviderDetails({ api, operations, stale, workspace, chat, provider, canConfigure, reload, editing, editHref, viewHref, grant }: {
  operations: Operations; stale: boolean; workspace?: string; chat: ReturnType<typeof rudyChatAPI>;
  api: ProviderAPI; provider: Provider; canConfigure: boolean; reload: () => void;
  editing: boolean; editHref: string; viewHref: string;
  grant?: { workspace: string; read: GrantRead };
}) {
  const readModels = useCallback((signal: AbortSignal) => api.models(provider.id, signal), [api, provider.id]);
  const session = useAdminRead(operations.session, 15000);
  const actor = session.data;
  const human = !session.error && actor?.actor.kind === 'human';
  const canPreview = Boolean(human && actor && (isSuperadmin(actor) || workbenchAction(actor, 'provider.read')));
  const writable = Boolean(canPreview && canConfigure && actor &&
    (isSuperadmin(actor) || workbenchAction(actor, 'provider.settings.write')));
  const canSeeEligible = Boolean(workspace && actor && !session.error &&
    (isSuperadmin(actor) || workbenchAction(actor, 'agent.write', { workspace_id: workspace })));
  const readEligible = useCallback((signal: AbortSignal) => api.eligibleModels(workspace!, signal), [api, workspace]);
  const eligible = useAdminRead(readEligible, 15000, canSeeEligible);
  const checks = useAdminRead(chat.settings, undefined, writable && !editing);
  const models = useAdminRead(readModels, editing ? undefined : 15000);
  const action = useAdminAction();
  const outbound = provider.connection_mode === 'outbound';
  const grantRow = !grant?.read.error ? grant?.read.data?.find(item => item.provider_id === provider.id) : undefined;
  const grantBlocker = grant?.read.data && !grant.read.error && !grantRow?.enabled
    ? grantRow ? 'workspace_grant_revoked' : 'workspace_grant_missing' : undefined;
  const providerBlocker = !provider.enabled ? 'provider_disabled' : !provider.available ? 'provider_unavailable' : undefined;
  const reasonCode = providerBlocker ?? grantBlocker;
  const rudySource = useMemo(() => ({ providerId: provider.id, reasonCode }), [provider.id, reasonCode]);
  useRudyPageContext(rudySource);
  const refresh = () => {
    reload();
    models.reload();
    eligible.reload();
    grant?.read.reload();
    checks.reload();
    session.reload();
  };
  const waiting = outbound && provider.enabled && provider.connection_state !== 'connected';
  const evidence = JSON.stringify([actor?.actor.id, writable, provider.version, provider.enabled, provider.available, provider.manager_revision,
    provider.sync_status, provider.session_epoch, grantRow?.enabled, grant?.read.error,
    models.data?.map(m => [m.model_id, m.enabled, m.present]), eligible.data, eligible.error]);
  const verified = !checks.error && checks.data?.verifications.filter(work =>
    work.provider_id === provider.id && work.provider_version === provider.version);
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
      {canPreview && !editing && !models.data?.length &&
        <ConnectionSteps step={2} />}
      {waiting && <p role="status">等候 Manager 主動連線並宣告清冊。{provider.credential_configured ? '請確認服務已使用有效憑證。' : '請先核發一次性憑證。'}
        每 15 秒續查，可離開再從清單返回。離開不會撤銷服務或憑證。</p>}
      {!provider.enabled && <p>服務已停用。請先編輯並確認啟用，才可取得新清冊。</p>}
      {provider.sync_status === 'failed' && <Notice message={provider.last_sync_success_at
        ? '同步失敗。下方保留最近成功清冊，無法據此確認目前可用。請檢查端點、憑證與服務狀態後重試。'
        : '同步失敗，尚無成功清冊。請檢查端點、憑證與服務狀態後重試。'} />}
      {!outbound && provider.enabled && <p className="ag-hint">同步會連線至上游讀取清冊，不執行推論。首次發現的模型預設啟用。</p>}
      <ReadFeedback resource={session} label="操作身分" />
      {canConfigure && actor && !writable && <p>批次變更需要具名帳號及全域讀寫權限。</p>}
      {action.error ? <Notice message={action.error} /> : null}
      <div className="ag-actions">
        {canConfigure && provider.enabled && !outbound && !editing ? <Button onClick={sync} disabled={action.busy || stale}>{action.busy ? '處理中…' : '同步模型清冊'}</Button> : null}
        <Button disabled={action.busy || editing} onClick={refresh}>{waiting ? "續查連線與清冊" : "重新整理"}</Button>
        {providerBlocker ? <RudyEntry source={{ providerId: provider.id, reasonCode: providerBlocker }} /> : null}
      </div>
      {editing && canConfigure ? <ProviderForm key={provider.version} operations={operations} provider={provider} onSaved={() => {
        refresh();
        window.location.hash = viewHref;
      }} onCancel={() => { window.location.hash = viewHref; }} onConflict={reload} /> : null}
    </Panel>
    {writable && !editing && <Panel title="Rudy 客服模型實測">
      <p>連線與清冊同步不代表推論通過。實測需確認平台驗證配額，可能產生費用。</p>
      <ReadFeedback resource={checks} label="實測紀錄" />
      {verified && (verified.length ? <ul>{verified.map(work => <li key={work.id}>
        {provider.id} / {work.model_id} · {work.status === 'succeeded' ? '實測通過' : work.status === 'running' ? '實測中' : '實測失敗'}
        {work.usage_status === 'unknown' && ' · 用量待對帳'} · <DateTime value={work.started_at} />
      </li>)}</ul> : <p>近期無此設定版本的客服實測紀錄。</p>)}
      <a href={adminHref('rudy')}>前往 Rudy 選擇來源與模型、核對配額並實測</a>
    </Panel>}
    {outbound && canConfigure && !editing ? <ProviderCredentials providerId={provider.id} api={{
      issue: api.issueCredential, rotate: api.rotateCredential, revoke: api.revokeCredential,
    }} /> : null}
    {grant && !editing ? <Panel title="Workspace 使用權">
      <p>Workspace <code>{grant.workspace}</code></p>
      <ReadFeedback resource={grant.read} label="Workspace 授權" />
      {grantBlocker ? <RudyEntry source={{ providerId: provider.id, reasonCode: grantBlocker }} /> : null}
      {grant.read.data && !grant.read.error ? (() => {
        const enabled = Boolean(grantRow?.enabled);
        return <AdminForm disabled={grant.read.loading || stale} key={String(enabled)} title={enabled ? '已授權' : '未授權'}
          submit={enabled ? '撤回使用權' : '授予使用權'} danger={enabled}
          onSave={async () => {
            await api.setGrant(grant.workspace, provider.id, !enabled);
            refresh();
          }}>
          {enabled ? <p className="ag-hint">撤回後，此 Workspace 的新綁定與派工將無法使用這個 Provider。</p> : null}
        </AdminForm>;
      })() : null}
    </Panel> : null}
    {!editing && <>
      <ReadFeedback resource={models} label="模型清冊" />
      {canSeeEligible && <ReadFeedback resource={eligible} label="Workspace 可選模型" />}
      {models.data && <ProviderModels key={actor?.actor.id} canPreview={canPreview} provider={provider} operations={operations} models={models.data} workspace={workspace}
        eligible={!eligible.error && !eligible.loading && eligible.data ? new Set(eligible.data.filter(m => m.provider_id === provider.id).map(m => m.model_id)) : undefined}
        reasonCode={reasonCode} writable={writable} evidence={evidence} refresh={refresh} editHref={editHref}
        busy={stale || action.busy || models.loading || session.loading || Boolean(models.error || grant?.read.loading || eligible.loading)} />}
    </>}
  </>;
}

function ProviderForm({ operations, provider, onSaved, onCancel, onConflict }: {
  operations: Operations; provider?: Provider; onSaved: (provider: Provider) => void; onCancel: () => void; onConflict?: () => void;
}) {
  const [kind, setKind] = useState<ProviderKind>(provider?.kind ?? 'openai_compatible');
  const [mode, setMode] = useState<ProviderConnectionMode>(provider?.connection_mode ?? 'inbound');
  const [configured, setConfigured] = useState(Boolean(provider));
  const [dirty, setDirty] = useState(false);
  const [id] = useState(() => provider?.id ?? 'provider-' + newIdentifier());
  const [enabled, setEnabled] = useState(provider?.enabled ?? true);
  const outbound = kind === 'mcp_manager' && mode === 'outbound';
  useUnsavedChanges(dirty);

  if (!configured) return <div className="ag-stack">
    <ConnectionSteps step={1} />
    <Field label="推論來源">{control => <select {...control} value={kind}
      onChange={event => setKind(event.currentTarget.value as ProviderKind)}>
      {Object.entries(kinds).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
    </select>}</Field>
    {kind === 'mcp_manager' ? <Field label="連線方向">{control => <select {...control} value={mode}
      onChange={event => setMode(event.currentTarget.value as ProviderConnectionMode)}>
      <option value="inbound">Inbound（Gateway 連出至 MCP 端點）</option>
      <option value="outbound">Outbound（Manager 主動連入 Gateway）</option>
    </select>}</Field> : <p>若要首次啟用 Rudy 客服模型，請走
      <a href={adminHref('rudy', { query: { gateway_setup: '1' } })}>OpenAI 相容草稿、探索與實測</a>。一般接入直接建立正式服務。</p>}
    <div className="ag-actions"><Button variant="primary" onClick={() => setConfigured(true)}>下一步，設定連線</Button>
      <Button onClick={onCancel}>取消</Button></div>
  </div>;

  return <div className="ag-stack" onChange={() => setDirty(true)}>
    {!provider && <ConnectionSteps step={2} />}
    <AdminForm title={kinds[kind] + (outbound ? ' · 服務主動連入' : ' · Gateway 連出')}
      submit={provider ? '確認儲存設定' : enabled ? '確認建立並啟用服務' : '確認建立停用的服務'}
      onCancel={onCancel} onConflictReload={onConflict} onSave={async (data, form) => {
        const credential = field(data, 'credential');
        const input = form.elements.namedItem('credential');
        if (input instanceof HTMLInputElement) input.value = '';
        const result = await operations.save(provider?.id ?? field(data, 'id'), {
          kind, name: field(data, 'name').trim(), enabled, expected_version: provider?.version ?? 0,
          ...(kind === 'mcp_manager' ? { connection_mode: mode } : {}),
          ...(!outbound ? { endpoint: field(data, 'endpoint').trim(),
            credential: credential || (data.has('clear_credential') ? '' : undefined) } : {}),
        });
        setDirty(false);
        onSaved(result);
      }}>
      {!provider && <TextField name="id" label={kind === 'mcp_manager' ? 'Manager ID（須與服務宣告一致）' : 'Provider ID'}
        required {...identifier} defaultValue={kind === 'openai_compatible' ? id : undefined} />}
      <TextField label="名稱" name="name" defaultValue={provider?.name} required maxLength={256} />
      {outbound ? <p>建立後另行核發一次性憑證，再等候 Manager 主動連線。Gateway 不會連出或手動同步。</p> : <>
        <TextField label={kind === 'mcp_manager' ? 'MCP 端點' : 'API 基底 URL'} name="endpoint" type="url" required
          maxLength={2048} defaultValue={provider?.endpoint} pattern="https?://[^@?# ]+"
          hint="請使用 HTTPS，僅本機可用 HTTP。網址不得包含帳密、查詢參數或片段。" />
        <TextField label="新憑證" name="credential" type="password" autoComplete="new-password"
          hint="憑證不回填。端點未變更時留空保留原憑證，變更端點將清除原憑證。變更端點或憑證後需重新同步並取得新實測證據。" />
        {provider?.credential_configured && <label className="admin-check"><input type="checkbox" name="clear_credential" />清除原憑證</label>}
      </>}
      <label className="admin-check"><input type="checkbox" checked={enabled} onChange={e => setEnabled(e.currentTarget.checked)} />全平台啟用服務</label>
      <p>{provider ? '儲存後立即更新正式設定。' : '送出前只留在本頁。確認後立即建立正式服務，離開不會撤銷。'}
        {enabled ? (outbound ? '連線後接收清冊。' : kind === 'mcp_manager' ? 'Gateway 將定期連線同步清冊。' : '建立後請手動同步清冊。')
          : '停用會阻擋同步及新調度，影響所有獲授權的團隊。'}
        首次發現的模型預設全域啟用，不自動授權團隊。同步不執行付費實測。</p>
      {!provider && <Button onClick={() => {
        if (!dirty || window.confirm('放棄尚未儲存的連線設定並重選來源？')) {
          setConfigured(false);
          setDirty(false);
        }
      }}>重選來源</Button>}
    </AdminForm>
  </div>;
}
