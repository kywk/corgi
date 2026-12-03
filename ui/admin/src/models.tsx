import { useCallback, useMemo, useState } from 'react';
import { Button, DataTable, EmptyState, Field, StatusBadge } from '@agent-gateway/ui';
import type { AdminClient, Model, ModelSettings } from './api';
import { AdminForm, field, idHint, identifier, Panel, ReadFeedback, TextField, useAdminRead } from './components';
import { providerAPI } from './workbench-api';

export function ProjectModels({ client, projectId, readOnly = false, providerCatalog = false }: {
  client: AdminClient; projectId: string; readOnly?: boolean; providerCatalog?: boolean;
}) {
  const resource = useAdminRead(useCallback(signal => client.models(projectId, signal), [client, projectId]));
  const [editing, setEditing] = useState<Model | 'new'>();
  const [message, setMessage] = useState('');
  const locked = Boolean(editing || resource.loading || resource.error);
  return <Panel title="模型與憑證" flush actions={!readOnly ? <Button compact variant="primary" disabled={locked}
    onClick={() => { setEditing('new'); setMessage(''); }}>新增模型</Button> : undefined}>
    <div className="ag-panel-body ag-stack">
      <ReadFeedback resource={resource} label="模型" />
      {message ? <p className="admin-success" role="status">{message}</p> : null}
      {editing && !readOnly && !resource.error ? <ModelForm key={editing === 'new' ? 'new' : editing.id}
        client={client} providerCatalog={providerCatalog} model={editing === 'new' ? undefined : editing}
        onCancel={() => setEditing(undefined)} onSave={async (id, settings) => {
          const createOnly = editing === 'new';
          const saved = await client.saveModel(projectId, id, settings, createOnly);
          const models = resource.data ?? [];
          resource.replace(createOnly ? [...models, saved] : models.map(item => item.id === id ? saved : item));
          setEditing(undefined);
          setMessage(`已儲存模型「${saved.name}」。`);
        }} /> : null}
    </div>
    {resource.data?.length ? <DataTable caption="Project 模型">
      <thead><tr><th scope="col">模型</th><th scope="col">端點／Provider</th><th scope="col">狀態</th><th scope="col">憑證</th>
        {!readOnly ? <th scope="col">操作</th> : null}</tr></thead>
      <tbody>{resource.data.map(model => <tr key={model.id}>
        <td><strong>{model.name}</strong><code className="admin-subline">{model.provider_model?.model_id ?? model.model}</code></td>
        <td><code>{model.provider_model?.provider_id ?? model.endpoint}</code></td>
        <td><StatusBadge tone={model.enabled ? 'success' : 'neutral'}>{model.enabled ? '已啟用' : '已停用'}</StatusBadge></td>
        <td><StatusBadge tone={model.credential_configured ? 'success' : 'neutral'}>{model.credential_configured ? '已設定' : '尚未設定'}</StatusBadge></td>
        {!readOnly ? <td><Button compact aria-label={`編輯模型 ${model.id}`} disabled={locked}
          onClick={() => { setEditing(model); setMessage(''); }}>編輯</Button></td> : null}
      </tr>)}</tbody>
    </DataTable> : resource.data && !editing ? <EmptyState title="尚無模型" heading="h3" /> : null}
  </Panel>;
}

function ModelForm({ client, model, providerCatalog, onCancel, onSave }: {
  client: AdminClient; model?: Model; providerCatalog: boolean; onCancel: () => void;
  onSave: (id: string, values: ModelSettings) => Promise<void>;
}) {
  const [credentialMode, setCredentialMode] = useState('keep');
  const [source, setSource] = useState(model?.provider_model ? 'provider' : 'endpoint');
  const [providerId, setProviderId] = useState('');
  const provider = source === 'provider';
  const api = useMemo(() => providerAPI(client.request), [client]);
  const choices = useAdminRead(api.list, undefined, provider && !model);
  const models = useAdminRead(useCallback(signal => api.models(providerId, signal), [api, providerId]),
    undefined, provider && Boolean(providerId) && !model);
  const eligible = models.data?.filter(item => item.present && item.enabled) ?? [];
  return <AdminForm title={model ? `編輯 ${model.id}` : '新增模型設定'} submit="儲存模型" onCancel={onCancel}
    disabled={provider && !model && (!eligible.length || models.loading || Boolean(models.error || choices.error))}
    onSave={data => {
      const shared = { name: field(data, 'name').trim(), enabled: data.has('enabled') };
      const id = model?.id ?? field(data, 'id');
      if (provider) return onSave(id, { ...shared, provider_model: model?.provider_model ?? {
        provider_id: providerId, model_id: field(data, 'provider_model'),
      } });
      const credential = field(data, 'credential');
      return onSave(id, { ...shared, endpoint: field(data, 'endpoint'), model: field(data, 'model').trim(),
        credential: model && credentialMode === 'clear' ? '' : credential || undefined });
    }}>
    {model ? null : <TextField label="模型 ID" name="id" required hint={idHint} {...identifier} />}
    <TextField label="名稱" name="name" required defaultValue={model?.name} />
    {providerCatalog && !model ? <Field label="模型來源">{control => <select {...control} value={source}
      onChange={event => setSource(event.currentTarget.value)}>
      <option value="endpoint">自訂 Chat Completions 端點</option><option value="provider">Provider 清冊</option>
    </select>}</Field> : null}
    {provider ? model?.provider_model ? <p>Provider <code>{model.provider_model.provider_id}</code> · 模型 <code>{model.provider_model.model_id}</code></p>
      : <>
        <ReadFeedback resource={choices} label="Provider 清冊" />
        <ReadFeedback resource={models} label="Provider 模型" />
        <div className="admin-filter-bar">
          <Field label="Provider" required>{control => <select {...control} value={providerId} onChange={event => setProviderId(event.currentTarget.value)}>
            <option value="">選擇 Provider</option>
            {(choices.data ?? []).filter(item => item.enabled && item.available).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>}</Field>
          <Field label="來源模型" required>{control => <select {...control} key={providerId} name="provider_model" defaultValue="" disabled={!eligible.length}>
            <option value="">選擇模型</option>
            {eligible.map(item => <option key={item.model_id} value={item.model_id}>{item.model_id}</option>)}
          </select>}</Field>
        </div>
      </> : <>
      <TextField label="供應商模型名稱" name="model" required spellCheck={false} defaultValue={model?.model} />
      <TextField label="Chat Completions URL" name="endpoint" type="url" required spellCheck={false} defaultValue={model?.endpoint} />
    </>}
    <label className="admin-check"><input type="checkbox" name="enabled" defaultChecked={model?.enabled ?? true} />啟用模型</label>
    {model && !provider ? <Field label="模型憑證">{control => <select {...control} name="credential_mode" value={credentialMode}
      onChange={event => setCredentialMode(event.currentTarget.value)}>
      <option value="keep">沿用目前設定</option>
      <option value="replace">設定新憑證</option>
      {model.credential_configured ? <option value="clear">清除現有憑證</option> : null}
    </select>}</Field> : null}
    {!provider && (!model || credentialMode === 'replace') ? <TextField label="供應商憑證" name="credential" type="password"
      autoComplete="new-password" required={credentialMode === 'replace'} /> : null}
  </AdminForm>;
}
