import { useContext, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { Button, Notice } from '@agent-gateway/ui';
import { AdminError, describeAdminError } from './api';
import type { AdminRequest, AdminScope } from './api';
import { DateTime, ReadFeedback, TextAreaField, useAdminAction, useAdminRead } from './components';
import { adminHref } from './routes';
import { rudyChatAPI, rudyChatRequestKey } from './rudy-chat-api';
import type { RudyChatContext, RudyChatGuidance, RudyChatRequest, RudyChatTurn } from './rudy-chat-api';
import { RudyActions } from './rudy-actions';
import { Rudy } from './rudy-context';
import type { RudyPageContext } from './rudy-context';
import { rudyHistoryAPI } from './rudy-history-api';
import type { RudyEvidenceRef } from './rudy-history-api';
import './rudy-chat.css';

const chatErrors: Record<string, string> = {
  rudy_chat_hard_limit: '客服模型或硬上限已變更。請核對最新用量後再次送出。',
  rudy_chat_quota_exhausted: '平台客服配額不足以預留本次硬上限。',
  rudy_chat_in_progress: '本範圍仍有客服工作進行中。可依工作編號取回結果。',
  rudy_chat_usage_unconfirmed: '相同問題的前一筆用量待確認。請先核對原工作，再確認是否重新提問。',
  rudy_chat_draft_changed: '草稿版本已更新。請重新整理草稿頁後再詢問 Rudy。',
  rudy_conversation_unavailable: '目前無法連結私人對話，請重新開啟 Rudy。',
  rudy_chat_connection_unavailable: '請選擇已就緒且已啟用的 OpenAI 相容 Provider 與模型。',
  rudy_evidence_required: '選路中的模型需要目前端點與憑證的通過實測。',
  rudy_usage_unconfirmed: '前一筆實測用量待確認。請核對原工作後再確認是否重新實測。',
  rudy_quota_exhausted: '平台驗證配額不足以預留這筆實測。',
};
export function rudyChatError(error: unknown) {
  return error instanceof AdminError && error.code && chatErrors[error.code] || describeAdminError(error);
}

const attemptStatus = { skipped: '略過', running: '送出中', succeeded: '已回覆', failed: '失敗' } as const;
const targetStatus: Record<string, string> = {
  succeeded: '通過', passed: '通過', failed: '失敗', running: '進行中', not_verified: '尚未驗證',
  completed: '試跑完成', expired: '已逾時', queued: '等候指定 Worker', prepared: '待確認費用',
};
const routeReasons: Record<string, string> = {
  data_policy_denied: '資料傳送政策未允許', provider_unavailable: 'Provider 未就緒',
  verification_required: '目前連線需要實測', provider_timeout: '上游回應逾時', context_limit_exceeded: '引用與問題超過輸入上限',
  provider_usage_limit_exceeded: '上游用量超出上限', provider_model_mismatch: '上游回報的模型不符',
};
const number = new Intl.NumberFormat('zh-TW');

function pageReference(page: string, scope: AdminScope, source: RudyPageContext, canReadTasks: boolean): RudyChatContext {
  if (source.verificationWorkId && !scope.workspace_id) return { page, verification_work_id: source.verificationWorkId };
  if (source.sandboxRunId && scope.workspace_id) return { page, sandbox_run_id: source.sandboxRunId };
  const draft = source.draft;
  if (draft?.kind === 'gateway' && !scope.workspace_id) return { page, gateway_draft_id: draft.id, draft_version: draft.version };
  if (draft?.kind === 'resource' && (source.scope?.project_id ? scope.project_id : !scope.workspace_id)) {
    return { page: 'agent-resources', resource_id: draft.id, draft_version: draft.version };
  }
  if (source.taskId && scope.workspace_id && canReadTasks) return { page, task_id: source.taskId, attempt_id: source.attemptId };
  return { page, provider_id: source.providerId, model_id: source.modelId };
}

function historyEvidence(context: RudyChatContext, project?: string): RudyEvidenceRef | undefined {
  if (context.task_id) return { kind: 'task', project_id: project, work_id: context.task_id, attempt_id: context.attempt_id };
  if (context.sandbox_run_id && project) return { kind: 'sandbox', project_id: project, work_id: context.sandbox_run_id };
  if (context.provider_id && context.model_id) return { kind: 'model', project_id: project, provider_id: context.provider_id, model_id: context.model_id };
}

export function RudyChatPanel({ request, scope, page, source, canReadTasks, conversationId, saveHistory = false, onTurn }: {
  request: AdminRequest; scope: AdminScope; page: string; source: RudyPageContext; canReadTasks: boolean;
  conversationId?: string; saveHistory?: boolean; onTurn?: (turn: RudyChatTurn) => void;
}) {
  const heading = useId();
  const api = useMemo(() => rudyChatAPI(request), [request]);
  const workspace = scope.workspace_id;
  const project = scope.project_id;
  const [createdConversation, setCreatedConversation] = useState<string>();
  const currentConversation = conversationId ?? createdConversation;
  const read = useCallback((signal: AbortSignal) => api.read({ workspace_id: workspace, project_id: project }, currentConversation, signal),
    [api, workspace, project, currentConversation]);
  const access = useContext(Rudy);
  const resource = useAdminRead(read, 2500, Boolean(access?.expanded));
  const action = useAdminAction();
  const pending = useRef<{ key: string; body: RudyChatRequest } | undefined>(undefined);
  const inFlight = useRef<AbortController | undefined>(undefined);
  const [question, setQuestion] = useState('');
  const [validation, setValidation] = useState('');
  const [acceptUnknown, setAcceptUnknown] = useState(false);
  useEffect(() => () => inFlight.current?.abort(), []);

  const state = resource.data;
  const last = state?.latest_turn;
  const [turns, setTurns] = useState<RudyChatTurn[]>([]);
  const transcript = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (resource.failure instanceof AdminError && [401, 403, 404].includes(resource.failure.status)) {
      setTurns([]);
      return;
    }
    if (!last) return;
    setTurns(previous => [...previous.filter(item => item.work_id !== last.work_id), last].slice(-40));
  }, [last, resource.failure]);
  useEffect(() => {
    const log = transcript.current;
    if (log && last) log.scrollTop = log.scrollHeight;
  }, [last?.work_id, last?.status, turns.length, access?.expanded]);
  const awaiting = last?.status === 'running';
  const quotaBlocked = Boolean(state && state.quota.remaining_tokens < state.plan.hard_limit_tokens);
  const repeatedUnknown = Boolean(last?.usage.status === 'unknown' && question.trim() === last.question);
  const context = pageReference(page, scope, source, canReadTasks);
  const reference = context.verification_work_id ?? context.sandbox_run_id ?? context.gateway_draft_id ?? context.resource_id ??
    context.task_id ?? context.provider_id;

  function send(intent: { key: string; body: RudyChatRequest }) {
    void action.run(async () => {
      const controller = new AbortController();
      inFlight.current = controller;
      try {
        const workspaceID = intent.body.scope.workspace_id;
        if (saveHistory && workspaceID && !intent.body.conversation_id) {
          const history = rudyHistoryAPI(request, workspaceID, intent.body.scope.project_id);
          const evidence = historyEvidence(intent.body.context, intent.body.scope.project_id);
          const created = await history.create(evidence, controller.signal);
          if (controller.signal.aborted) return;
          intent.body.conversation_id = created.conversation_id;
          setCreatedConversation(created.conversation_id);
        }
        const turn = await api.ask(intent.body, intent.key, controller.signal);
        if (controller.signal.aborted) return;
        if (state) resource.replace({ ...state, latest_turn: turn });
        pending.current = undefined;
        setQuestion('');
        setAcceptUnknown(false);
        if (turn.status !== 'running') onTurn?.(turn);
      } finally {
        if (!controller.signal.aborted) resource.reload();
      }
    });
  }

  const retryIntent = pending.current;
  const mayReplay = retryIntent && action.failure && (!(action.failure instanceof AdminError) || action.failure.status >= 500);
  return <section className="rudy-chat" aria-labelledby={heading}>
    <h3 className="ag-sr-only" id={heading}>與 Rudy 對話</h3>
    <div className="rudy-scroll" ref={transcript}>
    <ReadFeedback resource={resource} label="客服狀態" />
    {state && !resource.failure ? <>
      {state.guidance && (last?.status !== 'guidance' || last.guidance?.code !== state.guidance.code) ?
        <RudyGuidance guidance={state.guidance} /> : null}
      {!last && !turns.length ? <div className="rudy-welcome">
        <h3>想先處理什麼？</h3>
        <p>告訴我你想做的事，或直接選擇下一步。</p>
      </div> : null}
      <div role="log" aria-label="對話記錄">{turns.map(turn => <RudyChatReceipt key={turn.work_id} turn={turn} />)}</div>
    </> : null}
    <RudyActions question={last?.question} />
    </div>
    <p className="rudy-status" role="status">{action.busy || awaiting ? 'Rudy 正在處理問題…' : ''}</p>
    {validation ? <Notice message={validation} /> : null}
    {action.failure ? <Notice message={rudyChatError(action.failure)}
      retry={mayReplay ? () => send(retryIntent) : undefined} retryLabel="查回或重送同一筆工作" /> : null}
    {state && !resource.failure ? <>
      {state.can_ask ? <form className="rudy-compose" onSubmit={event => {
        event.preventDefault();
        if (action.busy || awaiting || quotaBlocked || repeatedUnknown && !acceptUnknown) return;
        const content = question.trim();
        if (!content || new TextEncoder().encode(content).length > state.max_question_bytes) {
          setValidation(`請輸入問題，最多 ${state.max_question_bytes} 個 UTF-8 位元組。`);
          return;
        }
        if (mayReplay && retryIntent) {
          send(retryIntent);
          return;
        }
        const intent = { key: rudyChatRequestKey(), body: { scope, context, question: content, conversation_id: currentConversation,
          hard_limit_tokens: state.plan.hard_limit_tokens, accept_unknown_usage: acceptUnknown } };
        pending.current = intent;
        send(intent);
      }}>
        <TextAreaField label="詢問 Rudy" required name="rudy_question" rows={2} placeholder="詢問 Rudy…" onKeyDown={event => {
            if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing && event.keyCode !== 229) {
              event.preventDefault();
              event.currentTarget.form?.requestSubmit();
            }
          }} autoComplete="off" value={question}
          maxLength={state.max_question_bytes} disabled={action.busy || awaiting} aria-invalid={Boolean(validation)}
          aria-label="詢問 Rudy" onChange={event => {
            setQuestion(event.currentTarget.value);
            setValidation('');
            setAcceptUnknown(false);
            pending.current = undefined;
            action.reset();
          }} />
        {reference ? <p className="ag-hint">送出時由 Gateway 核對 <code>{reference}</code>
          {context.draft_version ? ` v${context.draft_version}` : ''} 的資料。</p> : null}
        <div className="rudy-compose-footer">
        <details><summary>{state.plan.hard_limit_tokens ? '上限 ' + number.format(state.plan.hard_limit_tokens) + ' Token' : '用量說明'}</summary>
        <dl className="rudy-facts">
          <div><dt>負擔方</dt><dd>平台客服配額</dd></div>
          <div><dt>今日剩餘</dt><dd>{number.format(state.quota.remaining_tokens)} / {number.format(state.quota.limit_tokens)} Token</dd></div>
          {state.plan.hard_limit_tokens ? <div><dt>每次呼叫預估</dt><dd>輸入約 {number.format(state.plan.estimated_input_tokens)}、輸出最多 {state.plan.output_limit_tokens} Token</dd></div> : null}
          <div><dt>本次硬上限</dt><dd>{number.format(state.plan.hard_limit_tokens)} Token</dd></div>
        </dl></details>
        <Button type="submit" variant="primary" disabled={!question.trim() || action.busy || awaiting || quotaBlocked || repeatedUnknown && !acceptUnknown}>
          {mayReplay ? '重送原問題' : state.plan.hard_limit_tokens || access?.preview ? '送出問題' : '取得固定導引'}
        </Button></div>
        <p className="ag-hint">Shift + Enter 換行。請勿輸入憑證。</p>
        {quotaBlocked ? <p>剩餘配額不足。下次重置為 <DateTime value={state.quota.resets_at} utc />。</p> : null}
        {repeatedUnknown ? <label className="rudy-chat-confirm"><input type="checkbox" checked={acceptUnknown}
          onChange={event => setAcceptUnknown(event.currentTarget.checked)} /> 我已核對原工作，接受可能的重複用量。</label> : null}
      </form> : <p className="ag-hint">請使用具名管理帳號登入後提問。</p>}
    </> : null}
  </section>;
}

function RudyGuidance({ guidance }: { guidance: RudyChatGuidance }) {
  const settings = useContext(Rudy)?.links.find(link => link.id === 'rudy');
  return <div className="rudy-chat-guide">
    <p>{guidance.message}</p>
    {guidance.action === 'support_settings' && settings ? <a href={settings.href}>開啟 Rudy 接入與模型設定</a> : null}
  </div>;
}

function RudyChatReceipt({ turn }: { turn: RudyChatTurn }) {
  const access = useContext(Rudy);
  const sourcePage = access?.links.find(link => link.id === turn.references.page)?.label;
  const { target, draft, diagnosis, provider } = turn.references;
  const task = diagnosis?.task;
  const usage = turn.usage;
  const targetResult = target?.evidence ?? target?.status;
  return <article className="rudy-chat-receipt" aria-label="客服工作">
    <p className="rudy-chat-text"><strong className="ag-sr-only">你的問題</strong>{turn.question}</p>
    <small className="ag-hint">{sourcePage ?? 'Rudy'} · {[turn.scope.workspace_id, turn.scope.project_id].filter(Boolean).join(' / ') || '全平台'}</small>
    {target && targetResult ? <dl className="rudy-facts" aria-label="受測目標結果">
      <div><dt>受測目標結果</dt><dd><strong>{targetStatus[targetResult] ?? targetResult}</strong>
        {target.status !== targetResult ? <> · {targetStatus[target.status] ?? target.status}</> : null}
        {target.reason_code ? <> · <code>{target.reason_code}</code></> : null}</dd></div>
      <div><dt>指定目標</dt><dd><code>{[target.worker_id ?? target.provider_id, target.model_id].filter(Boolean).join(' / ')}</code></dd></div>
      {target.actual_worker_id ? <div><dt>實際 Worker</dt><dd><code>{target.actual_worker_id}</code></dd></div> : null}
      <div><dt>受測工作</dt><dd>{target.kind === 'gateway_verification' ? <a href={adminHref('rudy', { id: target.work_id })}>{target.work_id}</a> : <code>{target.work_id}</code>}</dd></div>
    </dl> : null}
    {task ? <dl className="rudy-facts" aria-label="受測目標結果">
      <div><dt>當次任務結果</dt><dd><strong>{targetStatus[task.status] ?? task.status}</strong>{task.reason_code ? <> · <code>{task.reason_code}</code></> : null}</dd></div>
      <div><dt>任務與 Attempt</dt><dd><code>{[task.task_id, task.attempt_id].filter(Boolean).join(' / ')}</code></dd></div>
    </dl> : null}
    {turn.answer ? <p className="rudy-chat-text"><strong>Rudy</strong>{turn.answer}</p> : null}
    {turn.guidance ? <RudyGuidance guidance={turn.guidance} /> : null}
    <details>
      <summary>Gateway 引用與客服選路</summary>
    <dl className="rudy-facts">
      <div><dt>客服工作</dt><dd><code>{turn.work_id}</code></dd></div>
      <div><dt>客服用量</dt><dd>{usage.input_tokens !== null ? <>已回報輸入 {usage.input_tokens}、輸出 {usage.output_tokens} Token。 </> : null}
        {usage.status === 'unknown' ? '仍有用量待確認。 ' : usage.status === 'not_sent' ? '未送出模型請求。 ' : null}
        入帳或預留 {number.format(usage.accounted_tokens)} / {number.format(usage.hard_limit_tokens)} Token</dd></div>
    </dl>
      <dl className="rudy-facts" aria-label="本次使用資料">
        <div><dt>作用範圍</dt><dd><code>{[turn.scope.workspace_id, turn.scope.project_id].filter(Boolean).join(' / ') || '全平台'}</code></dd></div>
        <div><dt>選路版本</dt><dd>v{turn.settings_version}</dd></div>
        {target?.draft_version ? <div><dt>受測草稿版本</dt><dd>v{target.draft_version}</dd></div> : null}
        {target?.connection_version ? <div><dt>受測連線版本</dt><dd>v{target.connection_version}</dd></div> : null}
        {target?.resource_id ? <div><dt>試跑資源</dt><dd><code>{target.resource_id}</code></dd></div> : null}
        {draft ? <>
          <div><dt>草稿資源</dt><dd>{draft.kind === 'gateway' ? 'Gateway' : draft.kind === 'harness' ? 'Harness' : 'Skill'} <code>{draft.resource_id}</code></dd></div>
          <div><dt>草稿版本</dt><dd>v{draft.draft_version}</dd></div>
        </> : null}
        {diagnosis?.scope.project_id && diagnosis.scope.project_id !== turn.scope.project_id ? <div><dt>診斷 Project</dt>
          <dd><code>{diagnosis.scope.project_id}</code></dd></div> : null}
        {diagnosis?.project?.policy_version ? <div><dt>目前政策版本</dt><dd>v{diagnosis.project.policy_version}</dd></div> : null}
        {task?.policy_version ? <div><dt>當時政策版本</dt><dd>v{task.policy_version}</dd></div> : null}
        {diagnosis?.blockers.length ? <div><dt>Gateway 阻擋</dt><dd><code>{diagnosis.blockers.join('、')}</code></dd></div> : null}
        {turn.references.has_eligible_models !== undefined ? <div><dt>Workspace 模型</dt>
          <dd>{turn.references.has_eligible_models ? '有可用模型' : '目前無可用模型'}</dd></div> : null}
        {provider || diagnosis?.model ? <div><dt>引用 Provider</dt><dd><code>{provider?.provider_id ?? diagnosis?.model?.provider_id}</code>
          {' '}v{provider?.provider_version ?? diagnosis?.model?.provider_version}
          {' · '}{(provider?.provider_available ?? diagnosis?.model?.provider_available) ? '可用' : '未就緒'}</dd></div> : null}
        {provider ? <div><dt>憑證狀態</dt><dd>{provider.credential_configured ? '已設定' : '尚未設定'}</dd></div> : null}
        {diagnosis ? <div><dt>檢查時間</dt><dd><DateTime value={diagnosis.checked_at} /></dd></div> : null}
      </dl>
      {turn.attempts.length ? <ol className="rudy-chat-routes" aria-label="客服選路">
        {turn.attempts.map(attempt => <li key={attempt.position}><code>{attempt.provider_id} / {attempt.model_id}</code>
          {attempt.provider_version ? <> v{attempt.provider_version}</> : null} · {attemptStatus[attempt.status]}
          {attempt.reason_code ? <> · {routeReasons[attempt.reason_code] ?? attempt.reason_code}</> : null}</li>)}
      </ol> : null}
    </details>
  </article>;
}
