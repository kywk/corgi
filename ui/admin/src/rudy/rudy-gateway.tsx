import { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError, describeAdminError } from '../api';
import type { AdminRequest } from '../api';
import { field, Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { adminHref, useRoute } from '../routes';
import { RudyChatSettings } from './rudy-chat-settings';
import { RudyEntry, useRudyPageContext } from './rudy-context';
import type { RudyPageContext } from './rudy-context';
import { rudyGatewayAPI } from './rudy-gateway-api';
import type { RudyGatewayDraft, RudyGatewayState, RudyVerification } from './rudy-gateway-api';
import { RudyModelComparison } from './rudy-model-comparison';
import { RudyWorkspace } from './rudy-workspace';
import { useUnsavedChanges } from '../unsaved-changes';
import './rudy-gateway.css';

const problems: Record<string, string> = {
  rudy_provider_exists: '這個 Provider ID 已有正式設定，請使用另一個 ID。',
  rudy_discovery_required: '請先探索目前連線，並選擇清冊中的模型。',
  rudy_evidence_required: '目前的 Gateway 連線和模型需要一筆通過的實測。',
  rudy_hard_limit: '請重新讀取本次實測的 Token 硬上限。',
  rudy_quota_exhausted: '平台驗證配額不足以預留本次的 Token 硬上限。',
  rudy_usage_unconfirmed: '上一筆可能已產生費用，請檢查該筆紀錄後再決定是否重試。',
  provider_authentication_failed: '上游拒絕憑證。請確認憑證與端點設定。',
  provider_credential_invalid: 'Gateway 無法讀取憑證，請重新設定。',
  provider_catalog_failed: '上游未提供模型清冊。',
  provider_catalog_invalid: '上游模型清冊的格式無效。',
  provider_unreachable: 'Gateway 無法連到上游端點。',
  provider_discovery_timeout: '探索模型清冊逾時。',
  provider_timeout: '指定模型回應逾時。',
  provider_connect_failed: 'Gateway 連線失敗，未送出模型請求。',
  provider_model_mismatch: '回應中的模型 ID 與指定模型不符。',
  provider_response_invalid: '上游未回傳有效的模型文字回應。',
  provider_usage_unavailable: '上游未提供可驗證的 Token 用量。',
  provider_usage_limit_exceeded: '上游回報的用量超過核定的 Token 上限。',
  verification_interrupted: '實測已中斷，仍須確認上游用量。',
};

const workHref = (id: string) => adminHref('rudy', { id });
const workStatus = { running: '實測中', succeeded: '通過', failed: '失敗' } as const;
const number = new Intl.NumberFormat('zh-TW');
const formatTime = (value: string) => new Date(value).toLocaleString('zh-TW');

type GatewayAPI = ReturnType<typeof rudyGatewayAPI>;

export function RudyGatewayPage({ request, workID, actorID, canConfigureGateway, canCreateWorkspace, workspaces }: {
  request: AdminRequest; workID: string; actorID?: string; canConfigureGateway: boolean;
  canCreateWorkspace: boolean; workspaces: readonly { id: string }[];
}) {
  const api = useMemo(() => rudyGatewayAPI(request), [request]);
  const { query } = useRoute();
  const preflight = query.has('workspace_preflight');
  return <div className="rudy-gateway ag-stack">
    <PageHeader title={workID ? 'Rudy 實測紀錄' : 'Rudy 接入設定'}
      description={canConfigureGateway ? '設定全平台的回覆模型與備援順序。Workspace 仍需取得個別供應商的使用權。' : undefined} />
    {workID && canConfigureGateway ? <RudyWork api={api} id={workID} /> : null}
    {!workID && canConfigureGateway ? <>
      <RudyChatSettings request={request} actorID={actorID} />
      <details className="rudy-setup" open={query.has('gateway_setup')}>
        <summary>接入新的 OpenAI 相容 Gateway</summary>
        <RudySetup api={api} actorID={actorID} />
      </details>
    </> : null}
    {!workID && canCreateWorkspace && actorID ? <details className="rudy-setup" open={preflight || !canConfigureGateway}>
      <summary>預檢並建立 Workspace</summary>
      <RudyWorkspace request={request} visible={workspaces} />
    </details> : null}
  </div>;
}

function RudySetup({ api, actorID }: { api: GatewayAPI; actorID?: string }) {
  const resource = useAdminRead(api.read);
  const action = useAdminAction();
  const state = resource.data;
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const running = state?.verifications.some(work => work.status === 'running');
  const { reload, loading } = resource;
  useEffect(() => {
    if (!running || loading || resource.error) return;
    const timer = window.setTimeout(reload, 900);
    return () => window.clearTimeout(timer);
  }, [running, loading, reload, resource.error]);

  function change(update: () => Promise<unknown>) {
    void action.run(async () => {
      try { await update(); } finally { resource.reload(); }
    });
  }

  const failure = action.failure;
  const message = failure instanceof AdminError && failure.code ? problems[failure.code] : undefined;
  const draft = state?.draft;
  const draftID = actorID && !resource.failure && !state?.activation ? draft?.id : undefined;
  const version = draft?.version;
  const source = useMemo<RudyPageContext | undefined>(() => draftID && version ? { draft: { kind: 'gateway', id: draftID, version } } : undefined,
    [draftID, version]);
  useRudyPageContext(source);
  return <>
    <ReadFeedback resource={resource} label="Gateway 接入進度" />
    {failure ? <Notice message={message ?? describeAdminError(failure)} /> : null}
    {state?.activation ? <Panel title="首個客服模型已啟用">
      <dl className="rudy-facts">
        <div><dt>Provider</dt><dd><a href={adminHref('providers', { id: state.activation.provider_id })}>{state.activation.provider_id}</a></dd></div>
        <div><dt>客服模型</dt><dd><code>{state.activation.model_id}</code></dd></div>
        <div><dt>確認者</dt><dd><code>{state.activation.confirmed_by}</code></dd></div>
        <div><dt>啟用時間</dt><dd>{formatTime(state.activation.confirmed_at)}</dd></div>
        <div><dt>實測工作</dt><dd><a href={workHref(state.activation.work_id)}>{state.activation.work_id}</a></dd></div>
      </dl>
    </Panel> : state ? <>
      {!draft ? <p className="ag-hint">需要接入新端點時，先儲存草稿，再探索並實測模型。</p> : null}
      <RudyDraft key={draft?.version ?? 0} draft={draft ?? undefined} disabled={action.busy}
        source={source} onEdit={() => setDirty(true)} save={input => change(async () => {
          await api.save(input);
          setDirty(false);
        })} />
      {dirty && <p role="status">請先儲存變更，再依新設定探索、實測與啟用。</p>}
      {draft && !dirty ? <>
        <Panel title="探索模型">
          <p role="status">{draft.discovery_status === 'succeeded' ? `連線成功，已找到 ${draft.models.length} 個模型。` :
            draft.discovery_status === 'failed' ? problems[draft.discovery_error_code ?? ''] ?? '探索失敗。' :
              draft.credential_configured ? '目前的端點與憑證尚待探索。' : '請先儲存 Gateway 憑證。'}</p>
          <p>探索會連線至上游讀取清冊，不發送推論請求。確認啟用後才建立正式服務，不會自動授權 Workspace。</p>
          <Button disabled={!draft.credential_configured || action.busy || loading || Boolean(resource.error)}
            onClick={() => change(() => api.discover(draft.version))}>探索模型清冊</Button>
        </Panel>
        {draft.discovery_status === 'succeeded' && draft.models.length > 0 ?
          <RudyCheck key={draft.connection_version} state={state} draft={draft} actorID={actorID} busy={action.busy || loading || Boolean(resource.error)}
            verify={(input, key) => change(() => api.verify(input, key))}
            activate={id => change(() => api.activate(draft.version, id))} /> : null}
      </> : null}
    </> : null}
    {draft && (state?.activation || draft.discovery_status !== 'succeeded') ?
      <RudyModelComparison draft={draft} records={state?.verifications ?? []} selectedModel={state?.activation?.model_id} /> : null}
    {state?.verifications.length ? <Panel title="近期實測紀錄">
      <ul className="rudy-history">{state.verifications.slice(0, 20).map(work => <li key={work.id}>
        <a href={workHref(work.id)}>{work.id}</a> <code>{work.model_id}</code> · {workStatus[work.status]}
      </li>)}</ul>
    </Panel> : null}
  </>;
}

function RudyDraft({ draft, disabled, source, save, onEdit }: {
  onEdit: () => void;
  draft?: RudyGatewayDraft; disabled: boolean; source?: RudyPageContext; save: (input: Parameters<GatewayAPI['save']>[0]) => void;
}) {
  return <Panel title="Gateway 草稿" actions={source ? <RudyEntry source={source} label="用 Rudy 詢問草稿" /> : undefined}>
    <form method="post" className="ag-stack" onChange={onEdit} onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const data = new FormData(form);
      const secret = form.elements.namedItem('upstream_credential') as HTMLInputElement;
      const credential = secret.value || undefined;
      secret.value = '';
      save({ provider_id: field(data, 'provider_id'), name: field(data, 'name'), endpoint: field(data, 'endpoint'),
        expected_version: draft?.version ?? 0, credential });
    }}>
      <div className="rudy-fields">
        <Field label="Provider ID" required>{control => <input {...control} name="provider_id" maxLength={128}
          pattern={'[A-Za-z0-9][A-Za-z0-9._:\\-]{0,127}'} defaultValue={draft?.provider_id} disabled={disabled} />}</Field>
        <Field label="顯示名稱" required>{control => <input {...control} name="name" maxLength={256}
          defaultValue={draft?.name} disabled={disabled} />}</Field>
        <Field label="Gateway API 基底 URL" required hint="OpenAI 相容 API，例如 https://gateway.example.com/v1。">
          {control => <input {...control} name="endpoint" type="url" pattern="https?://[^@?# ]+" maxLength={2048} spellCheck={false}
            defaultValue={draft?.endpoint} disabled={disabled} />}</Field>
        <Field label="Gateway 憑證" hint={draft?.credential_configured ? '已設定。更換端點會清除原憑證，請一併填入新憑證。更換端點或憑證後須重新探索與實測。' : '尚未設定。可先儲存草稿，再填入憑證。'}>
          {control => <input {...control} name="upstream_credential" type="password" autoComplete="new-password"
            autoCapitalize="none" spellCheck={false} maxLength={8192} disabled={disabled} />}</Field>
      </div>
      <div><Button type="submit" variant="primary" disabled={disabled}>儲存 Gateway 草稿</Button></div>
    </form>
  </Panel>;
}

function RudyCheck({ state, draft, actorID, busy, verify, activate }: {
  state: RudyGatewayState; draft: RudyGatewayDraft; actorID?: string; busy: boolean;
  verify: (...args: Parameters<GatewayAPI['verify']>) => void; activate: (id: string) => void;
}) {
  const [selection, setSelection] = useState<string>();
  const pending = useRef<{ intent: string; key: string } | undefined>(undefined);
  const runs = state.verifications.filter(work => work.connection_version === draft.connection_version);
  const last = runs.find(work => draft.models.includes(work.model_id));
  const model = selection ?? last?.model_id ?? '';
  const currentModel = draft.models.includes(model) ? model : '';
  const current = runs.find(work => work.model_id === currentModel);
  const { quota, verification_plan: plan } = state;
  const quotaBlocked = quota.remaining_tokens < plan.hard_limit_tokens;
  const waitingForUsage = current?.usage_status === 'unknown';

  return <>
    <Panel title="指定模型實測">
      <form method="post" className="ag-stack" onSubmit={event => {
        event.preventDefault();
        if (!new FormData(event.currentTarget).has('confirm_cost') || !currentModel || busy || quotaBlocked || current?.status === 'running') return;
        const input = { model_id: currentModel, connection_version: draft.connection_version, hard_limit_tokens: plan.hard_limit_tokens,
          previous_work_id: current?.id, accept_unknown_usage: waitingForUsage };
        const intent = JSON.stringify(input);
        if (pending.current?.intent !== intent) {
          const entropy = crypto.getRandomValues(new Uint8Array(16));
          pending.current = { intent, key: Array.from(entropy, value => value.toString(16).padStart(2, '0')).join('') };
        }
        verify(input, pending.current.key);
      }}>
        <Field label="指定模型" required>{control => <select {...control} value={currentModel} disabled={busy}
          onChange={event => setSelection(event.currentTarget.value)}>
          <option value="">選擇模型</option>
          {draft.models.map(id => <option key={id} value={id}>{draft.provider_id} / {id}</option>)}
        </select>}</Field>
        <dl className="rudy-facts">
          <div><dt>負擔方</dt><dd>平台驗證配額</dd></div>
          <div><dt>剩餘配額</dt><dd>{number.format(quota.remaining_tokens)} / {number.format(quota.limit_tokens)} Token</dd></div>
          <div><dt>配額重置</dt><dd>{formatTime(quota.resets_at)}</dd></div>
          <div><dt>預估輸入</dt><dd>{plan.estimated_input_tokens} Token</dd></div>
          <div><dt>硬上限</dt><dd>{plan.hard_limit_tokens} Token，最多輸出 {plan.output_limit_tokens} Token</dd></div>
        </dl>
        <p role="status">{current ? `目前結果為${workStatus[current.status]}。` : '尚未實測所選模型。'}</p>
        {current ? <VerificationReceipt work={current} link /> : null}
        {quotaBlocked ? <p className="ag-hint">剩餘配額低於本次硬上限。請在配額重置後實測。</p> : null}
        <label className="rudy-confirm" key={JSON.stringify([currentModel, current?.id, quota.remaining_tokens, plan.hard_limit_tokens])}>
          <input type="checkbox" name="confirm_cost" required disabled={busy || !currentModel || quotaBlocked || current?.status === 'running'} />
          我確認向上游發送實際推論，使用平台驗證配額並可能產生費用。
        </label>
        <div><Button type="submit" disabled={busy || !currentModel || quotaBlocked || current?.status === 'running'}>
          {waitingForUsage ? '接受可能的重複費用並重新實測' : current ? '重新實測指定模型' : '實測指定模型'}
        </Button></div>
      </form>
    </Panel>
    <RudyModelComparison draft={draft} records={state.verifications} selectedModel={currentModel} />
    <Panel title="具名確認啟用">
      {current?.status === 'succeeded' ? <ActivationReview key={`${draft.version}/${current.id}`} draft={draft} work={current}
        actorID={actorID} disabled={busy} activate={activate} /> : <p>取得指定模型的通過紀錄後，即可確認啟用。</p>}
    </Panel>
  </>;
}

function ActivationReview({ draft, work, actorID, disabled, activate }: {
  draft: RudyGatewayDraft; work: RudyVerification; actorID?: string; disabled: boolean; activate: (id: string) => void;
}) {
  return <form method="post" className="ag-stack" onSubmit={event => {
    event.preventDefault();
    if (actorID && !disabled && new FormData(event.currentTarget).has('confirmed')) activate(work.id);
  }}>
    <dl className="rudy-facts">
      <div><dt>變更</dt><dd>啟用 <code>{draft.provider_id} / {work.model_id}</code> 為首個 Rudy 客服模型</dd></div>
      <div><dt>Provider 名稱</dt><dd>{draft.name}</dd></div>
      <div><dt>正式端點</dt><dd>{draft.endpoint}</dd></div>
      <div><dt>草稿版本</dt><dd>{draft.version}</dd></div>
      <div><dt>實測證據</dt><dd><a href={workHref(work.id)}>{work.id}</a></dd></div>
      <div><dt>確認者</dt><dd>{actorID ? <code>{actorID}</code> : '請使用具名平台管理者帳號登入。'}</dd></div>
    </dl>
    {actorID ? <>
      <label className="rudy-confirm"><input type="checkbox" name="confirmed" required disabled={disabled} />
        我確認在全平台啟用這個 Rudy 客服模型。</label>
      <div><Button type="submit" variant="primary" disabled={disabled}>確認並啟用</Button></div>
    </> : null}
  </form>;
}

function RudyWork({ api, id }: { api: GatewayAPI; id: string }) {
  const read = useMemo(() => (signal: AbortSignal) => api.work(id, signal), [api, id]);
  const resource = useAdminRead(read, 2000);
  const workID = resource.data?.id;
  const source = useMemo(() => workID ? { verificationWorkId: workID } : undefined, [workID]);
  useRudyPageContext(source);
  return <Panel title="指定模型實測結果">
    <p><a href={adminHref('rudy')}>返回 Gateway 接入</a></p>
    <ReadFeedback resource={resource} label="實測結果" />
    {resource.data ? <>
      <VerificationReceipt work={resource.data} />
      {resource.data.status !== 'failed' ? <RudyEntry label="用 Rudy 交接實測" source={source} /> : null}
    </> : null}
  </Panel>;
}

function VerificationReceipt({ work, link = false }: { work: RudyVerification; link?: boolean }) {
  return <div className="rudy-receipt">
    <StatusBadge tone={work.status === 'succeeded' ? 'success' : work.status === 'failed' ? 'danger' : 'active'}>{workStatus[work.status]}</StatusBadge>
    {work.error_code ? <p>{problems[work.error_code] ?? '上游實測失敗。'}</p> : null}
    {work.status === 'failed' ? <div><RudyEntry source={{ verificationWorkId: work.id }} /></div> : null}
    <dl className="rudy-facts">
      <div><dt>工作 ID</dt><dd>{link ? <a href={workHref(work.id)}>{work.id}</a> : <code>{work.id}</code>}</dd></div>
      <div><dt>指定目標</dt><dd><code>{work.provider_id} / {work.model_id}</code></dd></div>
      <div><dt>預留與計量</dt><dd>平台驗證配額 {work.accounted_tokens} Token，單次硬上限 {work.hard_limit_tokens} Token</dd></div>
      <div><dt>實際用量</dt><dd>{work.usage_status === 'measured' ? `輸入 ${work.input_tokens}、輸出 ${work.output_tokens} Token` :
        work.usage_status === 'not_sent' ? '未送出，0 Token' : work.usage_status === 'unknown' ? '待確認，保留全額配額' : '等待上游回報'}</dd></div>
      {work.finished_at ? <div><dt>完成時間</dt><dd>{formatTime(work.finished_at)}</dd></div> : null}
    </dl>
  </div>;
}
