import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field, StatusBadge } from '@agent-gateway/ui';
import { AdminError, json, type AdminRequest, type AdminScope, type KeyEntry } from './api';
import { AdminForm, field, identifier, idHint, Panel, ReadFeedback, TextAreaField, TextField, useAdminRead } from './components';
import { useUnsavedChanges } from './unsaved-changes';
import type { PublicationTarget } from './workbench/workbench-api';
import './consumer-grants.css';

const actions = {
  discover: '探索目標', invoke: '呼叫', read: '讀取', resume: '續行', cancel: '取消任務',
};
type Action = keyof typeof actions;
type Grant = { enabled: boolean; actions: Action[]; targets: string[]; issuer?: string; client_id?: string };
type Consumer = Grant & { consumer_id: string };
type Scope = Required<AdminScope>;
type Publication = { alias: string; target: PublicationTarget };

function projectPath(scope: Scope) {
  return `/workspaces/${encodeURIComponent(scope.workspace_id)}/projects/${encodeURIComponent(scope.project_id)}`;
}

export function useConsumerGrants(request: AdminRequest, scope: Scope, enabled: boolean) {
  const path = projectPath(scope) + '/consumers';
  return useAdminRead(useCallback(async (signal: AbortSignal) =>
    (await request<{ consumers: Consumer[] }>(path, { signal })).consumers, [request, path]), undefined, enabled);
}

export function ConsumerGrants({ request, scope, resource, keys, archived, canReadPublication }: {
  request: AdminRequest; scope: Scope; resource: ReturnType<typeof useConsumerGrants>;
  keys?: KeyEntry[]; archived: boolean; canReadPublication: boolean;
}) {
  const [selected, select] = useState('');
  const [editing, edit] = useState<Consumer | 'new'>();
  const [message, setMessage] = useState('');
  const trigger = useRef<HTMLButtonElement | null>(null);
  const consumers = resource.data;
  const current = consumers?.find(item => item.consumer_id === selected) ?? consumers?.[0];
  const path = projectPath(scope);
  const publications = useAdminRead(useCallback(async (signal: AbortSignal) => {
    try {
      return (await request<{ publications?: Publication[] }>(path + '/publication', { signal })).publications ?? [];
    } catch (error) {
      if (error instanceof AdminError && error.status === 404) return [];
      throw error;
    }
  }, [request, path]), undefined, canReadPublication);

  useEffect(() => {
    if (!editing && trigger.current) {
      trigger.current.focus();
      trigger.current = null;
    }
  }, [editing]);

  function open(target: Consumer | 'new', button: HTMLButtonElement) {
    trigger.current = button;
    setMessage('');
    if (target !== 'new') select(target.consumer_id);
    edit(target);
  }

  const names = new Map(keys?.map(key => [key.lineage_id ?? key.id, key.name]));
  const writable = !archived && consumers && !resource.loading && !resource.error;
  const visible = current?.enabled && current.actions.includes('discover')
    ? publications.data?.filter(item => current.targets.includes('*') || current.targets.includes(item.alias))
    : [];
  return <Panel title="消費端身分與授權" actions={!archived && <Button disabled={!writable || !!editing}
    onClick={event => open('new', event.currentTarget)}>新增 OAuth 消費端</Button>}>
    <div className="ag-stack consumer-grants">
      <div className="admin-numeric">
        <p><strong>服務主體</strong>　Project Key 與 OAuth <code>client_credentials</code> 以各自的消費端識別服務。同一 Key 譜系共用授權與任務，輪替後沿用。</p>
        <p><strong>使用者委派</strong>　OAuth <code>authorization_code</code> 依消費端及已驗證的 <code>iss</code>、<code>sub</code> 隔離任務與對話。服務與其他使用者無法互讀。</p>
      </div>
      <ReadFeedback resource={resource} label="消費端授權" />
      {consumers && message && <p role="status" className="admin-success">{message}</p>}
      {consumers?.length === 0 && !editing && <p>尚無消費端。{!archived && '可新增 OAuth 消費端，或在下方核發 Key。'}</p>}
      {current && consumers && editing !== 'new' && <div className="admin-pool-lookup">
        <Field label="消費端">{control => <select {...control} className="ag-input admin-native-select" name="consumer" disabled={!!editing}
          value={current.consumer_id} onChange={event => { select(event.currentTarget.value); setMessage(''); }}>
          {consumers.map(item => <option key={item.consumer_id} value={item.consumer_id}>
            {item.issuer ? 'OAuth' : 'Key'} · {item.client_id ?? names.get(item.consumer_id) ?? '未命名譜系'} · {item.consumer_id}
          </option>)}
        </select>}</Field>
        {!archived && <Button disabled={!writable || !!editing} onClick={event => open(current, event.currentTarget)}>編輯授權</Button>}
      </div>}
      {current && editing !== 'new' && <div className="ag-stack">
        <p><StatusBadge tone={current.enabled ? 'success' : 'neutral'}>{current.enabled ? '授權已啟用' : '授權已停用'}</StatusBadge>
          {' '}{current.issuer ? 'OAuth 消費端' : 'Key 譜系'} <code>{current.consumer_id}</code></p>
        {current.issuer ? <p>發行者 <code>{current.issuer}</code> · Client ID <code>{current.client_id}</code></p>
          : <p className="ag-hint">每支 Key 仍須通過效期、暫停及撤銷檢查。</p>}
        <p>授權動作　{current.actions.map(action => actions[action]).join('、') || '無'}</p>
        <p>授權目標　{current.targets.includes('*') ? '本專案所有別名（含未來發布）' : current.targets.join('、') || '無'}</p>
        {publications.data && <p>授權可探索的目標　{visible?.map(item => item.alias).join('、') || '無'}</p>}
      </div>}
      {consumers && (current?.issuer || editing === 'new') && <p className="ag-hint">OAuth 實際可用動作限於授權與權杖 scope 的交集。</p>}
      {consumers && <ReadFeedback resource={publications} label="已發布目標" />}
      {consumers && editing && !archived && <GrantForm scope={scope} consumers={consumers} publications={publications.data}
        entry={editing === 'new' ? undefined : editing} onCancel={() => edit(undefined)}
        onSave={async (id, grant) => {
          let saved: Consumer;
          try {
            saved = await request<Consumer>(path + '/consumers/' + encodeURIComponent(id), json('PUT', grant));
          } catch (error) {
            if (error instanceof AdminError && [401, 403, 404].includes(error.status)) {
              edit(undefined);
              resource.reload();
            }
            throw error;
          }
          resource.replace([...consumers.filter(item => item.consumer_id !== id), saved]
            .sort((a, b) => a.consumer_id.localeCompare(b.consumer_id)));
          select(saved.consumer_id);
          edit(undefined);
          setMessage(`已儲存「${saved.consumer_id}」的授權。`);
        }} />}
    </div>
  </Panel>;
}

function GrantForm({ scope, entry, consumers, publications, onCancel, onSave }: {
  scope: Scope; entry?: Consumer; consumers: Consumer[]; publications?: Publication[];
  onCancel: () => void; onSave: (id: string, grant: Grant) => Promise<void>;
}) {
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const [enabled, setEnabled] = useState(entry?.enabled ?? true);
  const [all, setAll] = useState(entry?.targets.includes('*') ?? false);
  const [selected, setSelected] = useState(entry?.actions ?? []);
  const [aliases, setAliases] = useState(entry?.targets.filter(alias => alias !== '*').join(', ') ?? '');
  const [id, setId] = useState(entry?.consumer_id ?? '');
  const targets = [...new Set(aliases.split(/[\s,，]+/).filter(Boolean))];
  const duplicate = !entry && consumers.some(item => item.consumer_id === id);
  const invalid = !all && targets.some(alias => !/^[a-z0-9][a-z0-9_-]*$/.test(alias));
  const incomplete = enabled && (!selected.length || (!all && !targets.length));

  return <AdminForm title={entry ? '編輯消費端授權' : '登錄 OAuth 消費端'} focusOnMount
    failureDetails={error => error instanceof AdminError && error.status === 409
      ? <p>消費端 ID 或 OAuth 綁定有衝突，請確認發行者與 Client ID。</p> : null}
    submit={enabled ? '儲存授權' : '儲存並停用'} onCancel={onCancel} danger={!enabled}
    disabled={duplicate || invalid || incomplete} onSave={async data => {
      const binding = entry ? (entry.issuer ? { issuer: entry.issuer, client_id: entry.client_id } : {})
        : { issuer: field(data, 'issuer').trim(), client_id: field(data, 'client_id').trim() };
      if (entry && !window.confirm(`確定替換 ${scope.workspace_id}／${scope.project_id} 的「${id}」授權？\n${enabled
        ? '未勾選的動作與移除的目標將不再授權。' : '停用後將拒絕此消費端的請求。'}`)) return;
      await onSave(id, { ...binding, enabled, actions: selected, targets: all ? ['*'] : targets });
    }}>
    <div className="ag-stack" onChange={() => setDirty(true)}>
      <p>範圍 <code>{scope.workspace_id}</code>／<code>{scope.project_id}</code></p>
      {!entry && <>
        <TextField label="消費端 ID" name="consumer_id" {...identifier} required hint={idHint}
          value={id} onChange={event => setId(event.currentTarget.value)} />
        {duplicate && <p role="alert" className="ag-field-error">此 ID 已使用，請選取既有消費端編輯。</p>}
        <TextField label="發行者（issuer）" name="issuer" required pattern=".*\S.*" autoCapitalize="none" spellCheck={false}
          hint="須與 Gateway 設定的 OAuth 發行者完全一致。綁定後無法更換發行者或 Client ID。" />
        <TextField label="Client ID" name="client_id" required pattern=".*\S.*" maxLength={512} autoCapitalize="none" spellCheck={false} />
      </>}
      <div className="admin-numeric">
        <Field label="授權狀態">{control => <select {...control} className="ag-input admin-native-select" name="enabled" value={String(enabled)}
          onChange={event => setEnabled(event.currentTarget.value === 'true')}>
          <option value="true">啟用</option><option value="false">停用</option>
        </select>}</Field>
        <Field label="目標範圍">{control => <select {...control} className="ag-input admin-native-select" name="target_scope" value={all ? 'all' : 'selected'}
          onChange={event => setAll(event.currentTarget.value === 'all')}>
          <option value="selected">指定發布別名</option><option value="all">本專案全部目標</option>
        </select>}</Field>
      </div>
      <fieldset className="admin-options"><legend>授權動作</legend>
        <div className="admin-numeric">{(Object.keys(actions) as Action[]).map(action =>
          <label className="admin-check" key={action}><input type="checkbox" name="actions" value={action}
            checked={selected.includes(action)} onChange={event => setSelected(event.currentTarget.checked
              ? [...selected, action] : selected.filter(value => value !== action))} />{actions[action]} ({action})</label>)}</div>
      </fieldset>
      {all ? <p>全部目標（*）包含本專案未來發布的所有別名。</p> : <>
        {!!publications?.length && <fieldset className="admin-options"><legend>已發布目標</legend>
          {publications.map(({ alias, target }) => <label key={alias} className="admin-check">
            <input type="checkbox" name="targets" value={alias} checked={targets.includes(alias)}
              onChange={event => setAliases((event.currentTarget.checked
                ? [...targets, alias] : targets.filter(value => value !== alias)).join(', '))} />
            {alias}（{target.type} · {target.id}）
          </label>)}
        </fieldset>}
        <TextAreaField label="授權別名" name="aliases" rows={2} autoCapitalize="none" spellCheck={false}
          hint="可用逗號或空白分隔。未發布的別名會在發布後生效。"
          value={aliases} onChange={event => setAliases(event.currentTarget.value)} />
        {invalid && <p role="alert" className="ag-field-error">別名須以小寫英文字母或數字開頭，其餘可含底線及連字號。</p>}
      </>}
      {incomplete && <p role="status" className="ag-hint">啟用時至少須選擇一項動作與一個目標。</p>}
    </div>
  </AdminForm>;
}
