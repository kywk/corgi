import { useMemo, useRef, useState } from 'react';
import { Button, Field, Notice, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest } from './api';
import { DateTime, field, identifier, Panel, ReadFeedback, TextField, useAdminAction, useAdminRead } from './components';
import { rudyChatAPI, rudyChatRequestKey } from './rudy-chat-api';
import type { RudyChatModelCheck, RudyChatRoute, RudyChatSettings as Settings } from './rudy-chat-api';
import { rudyChatError } from './rudy-chat';
import { RudyEntry } from './rudy-context';

type ChatAPI = ReturnType<typeof rudyChatAPI>;
const maxRoutes = 3;
const matched = (left: { provider_id: string; model_id: string }, right: { provider_id: string; model_id: string }) =>
  left.provider_id === right.provider_id && left.model_id === right.model_id;

export function RudyChatSettings({ request, actorID }: { request: AdminRequest; actorID?: string }) {
  const api = useMemo(() => rudyChatAPI(request), [request]);
  const resource = useAdminRead(api.settings, 2500);
  return <Panel title="客服模型與備援">
    <ReadFeedback resource={resource} label="客服選路" />
    {resource.data && !resource.failure ? <RoutingEditor key={resource.data.version} state={resource.data} api={api} named={Boolean(actorID)}
      reload={resource.reload} /> : null}
  </Panel>;
}

function RoutingEditor({ state, api, named, reload }: { state: Settings; api: ChatAPI; named: boolean; reload: () => void }) {
  const [routes, setRoutes] = useState(state.routes);
  const [confirm, setConfirm] = useState(false);
  const action = useAdminAction();
  const changed = JSON.stringify(routes) !== JSON.stringify(state.routes);

  function change(next: RudyChatRoute[]) {
    setRoutes(next);
    setConfirm(false);
    action.reset();
  }

  function move(index: number, offset: number) {
    const reordered = [...routes];
    [reordered[index], reordered[index + offset]] = [reordered[index + offset], reordered[index]];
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
    {routes.length ? <ol className="rudy-history">
      {routes.map((route, index) => <li key={route.verification_work_id} className="ag-stack">
        <div><strong>{index === 0 ? '主要模型' : '備援模型'}</strong> · <code>{route.provider_id} / {route.model_id}</code></div>
        <p className="ag-hint">實測工作 <code>{route.verification_work_id}</code></p>
        <Field label={`第 ${index + 1} 個模型的資料政策`}>{control => <select {...control} value={route.data_policy}
          disabled={!named || action.busy} onChange={event => {
            const policy = event.currentTarget.value === 'workspace_grant' ? 'workspace_grant' : 'platform_only';
            change(routes.map(item => item === route ? { ...route, data_policy: policy } : item));
          }}>
          <option value="platform_only">限全平台提問</option>
          <option value="workspace_grant">全平台與已授權的 Workspace</option>
        </select>}</Field>
        {named ? <div className="ag-actions" aria-label={`調整第 ${index + 1} 個模型`}>
          <Button compact disabled={action.busy || index === 0} onClick={() => move(index, -1)}>往前移</Button>
          <Button compact disabled={action.busy || index === routes.length - 1} onClick={() => move(index, 1)}>往後移</Button>
          <Button compact disabled={action.busy} onClick={() => change(routes.filter(item => item !== route))}>移除</Button>
        </div> : null}
      </li>)}
    </ol> : <p>先實測可用模型，再加入客服選路。</p>}
    {named && changed ? <form className="ag-stack" onSubmit={event => {
      event.preventDefault();
      if (action.busy || !confirm) return;
      void action.run(async () => { await api.save(state.version, routes); reload(); });
    }}>
      <label className="rudy-chat-confirm"><input type="checkbox" checked={confirm} required
        onChange={event => setConfirm(event.currentTarget.checked)} /> 確認套用這個客服順序與資料政策。</label>
      <div><Button type="submit" variant="primary" disabled={action.busy || !confirm}>儲存客服選路</Button></div>
    </form> : null}
    {action.failure ? <Notice message={rudyChatError(action.failure)} retry={reload} retryLabel="讀取目前設定" /> : null}
    {named ? <ModelCheckForm api={api} state={state} reload={reload} /> : <p className="ag-hint">請以具名平台管理帳號調整客服模型。</p>}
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

function ModelCheckForm({ api, state, reload }: { api: ChatAPI; state: Settings; reload: () => void }) {
  const action = useAdminAction();
  const pending = useRef<{ intent: string; key: string } | undefined>(undefined);
  const { verification_quota: quota, verification_plan: plan } = state;
  const blocked = quota.remaining_tokens < plan.hard_limit_tokens;
  return <form className="ag-stack" onSubmit={event => {
    event.preventDefault();
    if (action.busy || blocked) return;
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
    <div className="rudy-fields">
      <TextField label="客服 Provider ID" name="provider" required {...identifier} />
      <TextField label="客服模型 ID" name="model" required maxLength={256} />
    </div>
    <p>平台驗證配額剩餘 {quota.remaining_tokens} Token。本次預估輸入 {plan.estimated_input_tokens} Token，硬上限 {plan.hard_limit_tokens} Token。</p>
    <label className="rudy-chat-confirm"><input type="checkbox" name="accept_unknown_usage" />
      前次用量待確認時，我接受可能的重複用量。</label>
    <div><Button type="submit" disabled={action.busy || blocked}>{action.busy ? '實測中…' : '實測客服模型'}</Button></div>
    {action.failure ? <Notice message={rudyChatError(action.failure)} /> : null}
  </form>;
}
