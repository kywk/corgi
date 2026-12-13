import { useCallback, useMemo, useRef, useState } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest } from '../api';
import { DateTime, field, Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { rudyChatAPI, rudyChatRequestKey } from './rudy-chat-api';
import type { RudyChatModelCheck, RudyChatRoute, RudyChatSettings as Settings } from './rudy-chat-api';
import { rudyChatError } from './rudy-chat';
import { providerAPI } from '../workbench/workbench-api';
import { adminHref } from '../routes';
import { RudyEntry } from './rudy-context';

type ChatAPI = ReturnType<typeof rudyChatAPI>;
const maxRoutes = 3;
const matched = (left: { provider_id: string; model_id: string }, right: { provider_id: string; model_id: string }) =>
  left.provider_id === right.provider_id && left.model_id === right.model_id;

export function RudyChatSettings({ request, actorID }: { request: AdminRequest; actorID?: string }) {
  const api = useMemo(() => rudyChatAPI(request), [request]);
  const resource = useAdminRead(api.settings, 2500);
  const catalog = useMemo(() => providerAPI(request), [request]);
  return <Panel title="客服模型與備援">
    <ReadFeedback resource={resource} label="客服選路" />
    {resource.data && !resource.failure ? <RoutingEditor key={resource.data.version} state={resource.data} catalog={catalog} api={api} named={Boolean(actorID)}
      reload={resource.reload} /> : null}
  </Panel>;
}

function RoutingEditor({ state, api, named, reload, catalog }: {
  catalog: ReturnType<typeof providerAPI>; state: Settings; api: ChatAPI; named: boolean; reload: () => void }) {
  const [routes, setRoutes] = useState(state.routes);
  const [confirm, setConfirm] = useState(false);
  const [dragging, setDragging] = useState<number>();
  const [target, setTarget] = useState<number>();
  const action = useAdminAction();
  const changed = JSON.stringify(routes) !== JSON.stringify(state.routes);

  function change(next: RudyChatRoute[]) {
    setRoutes(next);
    setConfirm(false);
    action.reset();
  }

  function move(index: number, offset: number) {
    const reordered = [...routes];
    const [route] = reordered.splice(index, 1);
    reordered.splice(index + offset, 0, route);
    change(reordered);
  }

  function useCheck(check: RudyChatModelCheck) {
    const current = routes.find(route => matched(route, check));
    if (current) {
      change(routes.map(route => route === current ? { ...route, verification_work_id: check.id } : route));
    } else {
      change([...routes, { provider_id: check.provider_id, model_id: check.model_id,
        verification_work_id: check.id, data_policy: 'platform_only' }]);
    }
  }

  return <div className="ag-stack">
    <p className="rudy-order-note" role="status">{changed ? '尚未儲存，現行設定仍然有效。' :
      state.routes.length ? '已設定主模型' + (state.routes.length > 1 ? `與 ${state.routes.length - 1} 個備援模型` : '，目前沒有備援') + '。' :
      '尚未設定回覆模型，Rudy 目前只提供固定導引。'}</p>
    {routes.length ? <>
      <p className="ag-hint">依序嘗試符合資料政策的模型。{named && routes.length > 1 ? '拖曳左側把手或使用移動按鈕調整順序。' : ''}</p>
      <ol className="rudy-order">
        {routes.map((route, index) => <li key={route.verification_work_id}
          data-target={target === index && dragging !== index || undefined}
          onDragOver={event => {
            if (dragging === undefined || action.busy) return;
            event.preventDefault();
            event.dataTransfer.dropEffect = 'move';
            setTarget(index);
          }}
          onDrop={event => {
            if (dragging === undefined || action.busy) return;
            event.preventDefault();
            if (dragging !== index) move(dragging, index - dragging);
            setDragging(undefined);
            setTarget(undefined);
          }}>
          <div className="rudy-model-name">
            {named && routes.length > 1 ? <span className="rudy-grip" aria-hidden="true" draggable={!action.busy}
              onDragStart={event => {
                event.dataTransfer.effectAllowed = 'move';
                event.dataTransfer.setData('text/plain', route.model_id);
                setDragging(index);
              }} onDragEnd={() => { setDragging(undefined); setTarget(undefined); }}>
              <svg width="16" height="24" fill="currentColor" viewBox="0 0 16 24">
                {[5, 11].map(x => [6, 12, 18].map(y => <circle key={x + '-' + y} cx={x} cy={y} r="1.6" />))}
              </svg>
            </span> : null}
            <div><strong>{index === 0 ? '主要模型' : '備援模型 ' + index}</strong>
              <div>{route.model_id}</div>
              <a href={adminHref('providers', { id: route.provider_id })}>{route.provider_id}</a>
            </div>
          </div>
          <Field label={`第 ${index + 1} 個模型的資料政策`}>{control => <select {...control} value={route.data_policy}
            disabled={!named || action.busy} onChange={event => {
              const policy = event.currentTarget.value === 'workspace_grant' ? 'workspace_grant' : 'platform_only';
              change(routes.map(item => item === route ? { ...route, data_policy: policy } : item));
            }}>
            <option value="platform_only">僅限平台提問</option>
            <option value="workspace_grant">平台與已授權的 Workspace</option>
          </select>}</Field>
          {named ? <div className="ag-actions" role="group" aria-label={`調整第 ${index + 1} 個模型`}>
            <Button compact disabled={action.busy || index === 0} onClick={() => move(index, -1)}>往前移</Button>
            <Button compact disabled={action.busy || index === routes.length - 1} onClick={() => move(index, 1)}>往後移</Button>
            <Button compact variant="quiet" disabled={action.busy} onClick={() => change(routes.filter(item => item !== route))}>移除</Button>
          </div> : null}
          <details><summary>實測工作編號</summary><code>{route.verification_work_id}</code></details>
        </li>)}
      </ol>
    </> : <p>{changed ? '儲存後將停用模型回覆，僅保留固定導引。' : '請選擇供應商與模型，實測通過後加入選路。'}</p>}
    {named && changed ? <form className="ag-stack" onSubmit={event => {
      event.preventDefault();
      if (action.busy || !confirm) return;
      void action.run(async () => { await api.save(state.version, routes); reload(); });
    }}>
      <p>套用後的順序：{routes.map(route => route.model_id).join(' → ') || '不使用模型'}</p>
      <label className="rudy-chat-confirm"><input type="checkbox" checked={confirm} required
        onChange={event => setConfirm(event.currentTarget.checked)} /> 確認套用這個客服順序與資料政策。</label>
      <div><Button type="submit" variant="primary" disabled={action.busy || !confirm}>儲存客服選路</Button>
        <Button disabled={action.busy} onClick={() => change(state.routes)}>還原變更</Button></div>
    </form> : null}
    {action.failure ? <Notice message={rudyChatError(action.failure)} retry={reload} retryLabel="讀取目前設定" /> : null}
    {named ? <ModelCheckForm catalog={catalog} api={api} state={state} reload={reload} routes={routes} saving={action.busy} useCheck={useCheck} /> : <p className="ag-hint">請以具名平台管理帳號調整客服模型。</p>}
    {state.verifications.length ? <details>
      <summary>客服模型實測紀錄</summary>
      <ul className="rudy-history">{state.verifications.map(check => {
        const route = routes.find(item => matched(item, check));
        return <li key={check.id} className="ag-stack">
          <div><code>{check.provider_id} / {check.model_id}</code> · v{check.provider_version} · <DateTime value={check.started_at} /></div>
          <div><StatusBadge tone={check.status === 'succeeded' ? 'success' : check.status === 'failed' ? 'danger' : 'active'}>
            {check.status === 'succeeded' ? '通過' : check.status === 'failed' ? '失敗' : '實測中'}
          </StatusBadge> <code>{check.id}</code>{check.reason_code ? <> · <code>{check.reason_code}</code></> : null}</div>
          {check.usage_status === 'unknown' ? <p>上游用量待確認，配額已保留 {check.accounted_tokens} Token。</p> : null}
          {check.usage_status === 'measured' ? <p>實測輸入 {check.input_tokens}、輸出 {check.output_tokens} Token。</p> : null}
          {check.status === 'succeeded' && named && route?.verification_work_id !== check.id ? <div>
            <Button compact disabled={action.busy || (!route && routes.length >= maxRoutes)} onClick={() => useCheck(check)}>
              {route ? '更新實測證據' : '加入客服選路'}
            </Button>
          </div> : check.status === 'failed' ? <div><RudyEntry source={{ verificationWorkId: check.id }} /></div> : null}
        </li>;
      })}</ul>
    </details> : null}
  </div>;
}

function ModelCheckForm({ api, state, reload, catalog, routes, saving, useCheck }: {
  routes: RudyChatRoute[]; saving: boolean; useCheck: (check: RudyChatModelCheck) => void;
  catalog: ReturnType<typeof providerAPI>; api: ChatAPI; state: Settings; reload: () => void }) {
  const action = useAdminAction();
  const providers = useAdminRead(catalog.list, 15000);
  const candidates = providers.data?.filter(item => item.enabled && item.available) ?? [];
  const [selected, setSelected] = useState('');
  const provider = selected || (candidates.length === 1 ? candidates[0].id : '');
  const enabled = candidates.some(item => item.id === provider) && !providers.failure;
  const read = useCallback((signal: AbortSignal) => catalog.models(provider, signal), [provider, catalog]);
  const models = useAdminRead(read, 15000, enabled);
  const options = models.data?.filter(item => item.present && item.enabled) ?? [];
  const [modelID, setModelID] = useState('');
  const ready = enabled && !models.failure && options.some(item => item.model_id === modelID);
  const latest = state.verifications.find(item => item.provider_id === provider && item.model_id === modelID);
  const current = latest && routes.find(route => matched(route, latest));
  const pending = useRef<{ intent: string; key: string } | undefined>(undefined);
  const { verification_quota: quota, verification_plan: plan } = state;
  const blocked = quota.remaining_tokens < plan.hard_limit_tokens;
  return <form className="ag-stack" onSubmit={event => {
    event.preventDefault();
    if (action.busy || blocked || !ready || latest?.status === 'running') return;
    const values = new FormData(event.currentTarget);
    const model = { provider_id: field(values, 'provider'), model_id: field(values, 'model').trim() };
    const accepted = values.has('accept_unknown_usage');
    const intent = JSON.stringify([model, plan.hard_limit_tokens, accepted]);
    if (pending.current?.intent !== intent) pending.current = { intent, key: rudyChatRequestKey() };
    const key = pending.current.key;
    void action.run(async () => {
      try {
        const check = await api.verify(model, plan.hard_limit_tokens, accepted, key);
        if (check.status !== 'running') pending.current = undefined;
      } finally { reload(); }
    });
  }}>
    <h3>實測客服模型</h3>
    <ReadFeedback resource={providers} label="供應商" />
    {enabled ? <ReadFeedback resource={models} label="模型清單" /> : null}
    <div className="rudy-fields">
      <Field label="供應商" required>{control => <select {...control} name="provider" disabled={action.busy || !candidates.length}
        value={enabled ? provider : ''} onChange={event => { setSelected(event.currentTarget.value); setModelID(''); action.reset(); }}>
        <option value="">選擇供應商</option>
        {candidates.map(item => <option value={item.id} key={item.id}>{item.name}（{item.id}）</option>)}
      </select>}</Field>
      <Field label="模型" required>{control => <select {...control} name="model" disabled={action.busy || !options.length}
        value={ready ? modelID : ''} onChange={event => { setModelID(event.currentTarget.value); action.reset(); }}>
        <option value="">選擇模型</option>
        {options.map(item => <option value={item.model_id} key={item.model_id}>{item.model_id}</option>)}
      </select>}</Field>
    </div>
    {providers.data && !providers.failure && !candidates.length ? <p>目前沒有可用的供應商。<a href={adminHref('providers')}>查看供應商連線</a></p> :
      models.data && !options.length ? <p>這個供應商沒有已啟用的模型。<a href={adminHref('providers', { id: provider })}>查看模型清單</a></p> : null}
    <p className="ag-hint">每次實測最多使用 {plan.hard_limit_tokens} Token，平台驗證配額剩餘 {quota.remaining_tokens} Token。</p>
    {blocked ? <p role="status">配額不足，將於 <DateTime value={quota.resets_at} utc /> 重設。</p> : null}
    {latest?.usage_status === 'unknown' ? <label key={latest.id} className="rudy-chat-confirm"><input type="checkbox" required name="accept_unknown_usage" />
      前次用量待確認，我接受可能的重複用量。</label> : null}
    <div className="ag-actions"><Button type="submit" disabled={action.busy || blocked || !ready || latest?.status === 'running'}>{action.busy ? '實測中…' : '實測客服模型'}</Button>
      {latest ? <span role="status">最近一次實測{latest.status === 'succeeded' ? '通過' : latest.status === 'failed' ? '失敗，請展開下方紀錄查看原因' : '進行中'}</span> : null}
      {ready && latest?.status === 'succeeded' && current?.verification_work_id !== latest.id ? (
        !current && routes.length >= maxRoutes ? <span>已達 {maxRoutes} 個模型上限，請先移除一個模型。</span> :
          <Button type="button" disabled={saving || action.busy} onClick={() => useCheck(latest)}>
            {current ? '更新實測證據' : '加入客服選路'}
          </Button>
      ) : null}
    </div>
    {action.failure ? <Notice message={rudyChatError(action.failure)} /> : null}
  </form>;
}
