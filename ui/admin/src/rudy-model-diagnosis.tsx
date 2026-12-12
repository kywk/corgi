import { useCallback, useContext, useId, useLayoutEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError } from './api';
import type { AdminRequest, AdminScope } from './api';
import { DateTime, field, identifier, TextField, useAdminRead } from './components';
import { RudyChatPanel } from './rudy-chat';
import { Rudy, rudyDialogAllowed } from './rudy-context';
import { CorgiMark } from './brand';
import type { RudyTools, RudyPageContext } from './rudy-context';
import { scopedHref } from './routes';
import { RudyHistory, SaveRudyEvidence } from './rudy-history';
import type { RudyEvidenceRef } from './rudy-history-api';
import type { WorkbenchWorkspace } from './workbench-auth';
import type { ProviderModelRef } from './workbench-api';
import './rudy-model-diagnosis.css';

const blockers: Record<string, [string, string]> = {
  provider_disabled: ['平台已停用 Provider', '請由平台管理者確認 Provider 的啟用設定。'],
  provider_unavailable: ['Provider 目前未就緒', '請由平台管理者檢查上游連線、憑證狀態與最近一次同步。'],
  model_disabled: ['平台已停用模型', '請由平台管理者確認模型的啟用設定。'],
  model_not_in_catalog: ['最近成功清冊未包含此模型', '請由平台管理者確認上游清冊與模型識別碼。'],
  workspace_grant_missing: ['目前 Workspace 尚未取得此 Provider 的使用權', '請由具備此 Workspace 授權管理權限的 AI 管理者確認。'],
  workspace_grant_revoked: ['目前 Workspace 的 Provider 使用權已撤回', '請由具備此 Workspace 授權管理權限的 AI 管理者確認。'],
  project_mapping_missing: ['Project 尚無已確認的執行範圍對應', '請由平台管理者確認 Project 的範圍對應。'],
  project_workspace_disabled: ['Project 的執行範圍未啟用或未獲政策允許', '請由 Workspace 管理者核對 Project 政策。'],
  project_model_alias_missing: ['Project 尚未設定此模型的別名', '請由平台管理者確認 Project 的模型別名。'],
  project_model_alias_disabled: ['Project 的模型別名已停用', '請由平台管理者確認 Project 的模型別名。'],
  project_model_policy_denied: ['Project 政策未允許此模型別名', '請由 Workspace 管理者核對 Project 政策。'],
  model_ineligible: ['Gateway 判定此模型目前不可用', '請由平台管理者核對目前的模型資格。'],
};

type RudyQuery = ProviderModelRef | { task_id: string; attempt_id?: string };

export interface Diagnosis {
  scope: Required<Pick<AdminScope, 'workspace_id'>> & AdminScope;
  checked_at: string;
  status: 'eligible' | 'blocked' | 'unverified';
  blockers: string[];
  actions: string[];
  model?: ProviderModelRef & {
    provider_version: number;
    provider_enabled: boolean;
    provider_available: boolean;
    sync_status: string;
    sync_error_code?: string;
    last_sync_success_at?: string;
    manager_revision?: number;
    model_enabled: boolean;
    model_present: boolean;
    workspace_grant: 'missing' | 'granted' | 'revoked';
  };
  project?: {
    policy_version: number;
    workspace_enabled: boolean;
    workspace_allowed: boolean;
    model_alias?: string;
    alias_version?: number;
    alias_enabled: boolean;
    alias_allowed: boolean;
  };
  task?: {
    task_id: string;
    attempt_id?: string;
    status: string;
    reason_code?: string;
    updated_at: string;
    publication_revision?: number;
    policy_version: number;
    model_alias?: string;
    model_version?: number;
  };
}

export function RudyAssistant({ tools, request, workspaces, scope, address, page, pageId, available, canDiagnose, allowGlobalChat, source, canReadTasks, canUseHistory, children }: {
  request: AdminRequest; tools: RudyTools; workspaces: WorkbenchWorkspace[]; scope: AdminScope; address: string; page: string;
  pageId: string; available: boolean; canDiagnose: (scope: AdminScope) => boolean; allowGlobalChat: boolean;
  source?: RudyPageContext; canReadTasks: (scope: AdminScope) => boolean; canUseHistory: boolean; children: ReactNode;
}) {
  const current = useRef<RudyPageContext | undefined>(undefined);
  const [opening, setOpening] = useState<{ address: string; scope?: AdminScope; fixed: boolean; source: RudyPageContext }>();
  const [expanded, setExpanded] = useState(false);
  const active = opening && rudyDialogAllowed(available, opening.scope, canDiagnose) ? opening : undefined;
  if (opening && !active) {
    setOpening(undefined);
    setExpanded(false);
  }
  const trigger = useRef<HTMLElement | null>(null);
  function close() {
    setExpanded(false);
    const origin = trigger.current;
    requestAnimationFrame(() => (origin?.isConnected ? origin : document.querySelector<HTMLElement>('.rudy-entry'))?.focus());
  }
  useLayoutEffect(() => {
    if (active && active.address !== address) {
      bind();
      if (window.matchMedia('(max-width: 1099px)').matches) setExpanded(false);
    }
  });
  const register = useCallback((context: RudyPageContext) => {
    current.current = context;
    return () => { if (current.current === context) current.current = undefined; };
  }, []);

  function open(explicit?: RudyPageContext) {
    if (!available) return;
    trigger.current = document.activeElement as HTMLElement;
    setExpanded(true);
    if (explicit || !active || active.fixed) bind(explicit);
  }

  function bind(explicit?: RudyPageContext) {
    const context = explicit ?? current.current ?? source ?? {};
    const candidate = context.scope?.workspace_id ? context.scope : scope;
    if (candidate.workspace_id && (!canDiagnose(candidate) ||
      scope.workspace_id && scope.workspace_id !== candidate.workspace_id ||
      scope.project_id && scope.project_id !== candidate.project_id)) {
      const currentScope = canDiagnose(scope) ? scope : allowGlobalChat ? {} : undefined;
      setOpening({ address, scope: currentScope, fixed: Boolean(currentScope?.workspace_id), source: {} });
      return;
    }
    setOpening({ address, scope: candidate.workspace_id || allowGlobalChat ? candidate : undefined,
      fixed: Boolean(candidate.workspace_id), source: context });
  }

  return <Rudy.Provider value={available ? { ...tools, open, register, expanded, close } : null}>
    {children}
    {active ? <RudyDialog expanded={expanded} preview={tools.preview} request={request} workspaces={workspaces} target={active.scope} fixed={active.fixed} page={page}
      pageId={pageId} canDiagnose={canDiagnose} source={active.source} canReadTasks={canReadTasks} canUseHistory={canUseHistory}
      onSelect={scope => setOpening({ ...active, scope: scope.workspace_id || allowGlobalChat ? scope : undefined })} onClose={close} /> : null}
  </Rudy.Provider>;
}

function RudyDialog({ expanded, preview, request, workspaces, target, fixed, page, pageId, canDiagnose, source, canReadTasks, canUseHistory, onSelect, onClose }: {
  request: AdminRequest; expanded: boolean; preview: boolean; workspaces: WorkbenchWorkspace[]; target?: AdminScope; fixed: boolean; page: string; source: RudyPageContext;
  pageId: string; canDiagnose: (scope: AdminScope) => boolean;
  canReadTasks: (scope: AdminScope) => boolean; canUseHistory: boolean; onSelect: (scope: AdminScope) => void; onClose: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const scope = target ?? {};
  const workspace = workspaces.find(item => item.id === scope.workspace_id);
  const workspaceLevel = workspace && canDiagnose({ workspace_id: workspace.id });
  const globalChat = target && !target.workspace_id;
  useLayoutEffect(() => {
    const node = dialog.current!;
    if (!expanded) return;
    const compact = window.matchMedia('(max-width: 1099px)');
    function display() {
      node.close();
      if (compact.matches) node.showModal();
      else node.show();
      heading.current?.focus({ preventScroll: true });
    }
    display();
    compact.addEventListener('change', display);
    return () => {
      compact.removeEventListener('change', display);
      node.close();
    };
  }, [expanded]);

  return <dialog className="ag-ui rudy-panel" aria-labelledby={title} ref={dialog}
    onClick={event => {
      if (event.target instanceof Element && event.target.closest('a[href^="#"]') &&
        window.matchMedia('(max-width: 1099px)').matches && !event.metaKey && !event.ctrlKey && !event.shiftKey) onClose();
    }}
    onCancel={event => { if (event.target === event.currentTarget) { event.preventDefault(); onClose(); } }}
    onKeyDown={event => {
      if (event.key === 'Escape' && !event.defaultPrevented && !dialog.current?.querySelector('dialog[open]')) {
        event.preventDefault();
        onClose();
      }
    }}>
    <header>
      <h2 id={title} tabIndex={-1} ref={heading}><CorgiMark />Rudy</h2>
      {preview ? <span>模擬對話</span> : null}
      <Button compact variant="quiet" aria-label="關閉 Rudy" title="關閉 Rudy" onClick={onClose}>
        <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.8"><path d="M6 6l12 12M6 18 18 6"/></svg>
      </Button>
    </header>
    <div className="rudy-body">
      <div className="rudy-location">
        <strong>{page}</strong>
        <span>{[workspace?.id, scope.project_id].filter(Boolean).join(' / ') || (globalChat ? '全平台' : '請選擇範圍')}</span>
        {source.reasonCode ? <code>{source.reasonCode}</code> : null}
      </div>
      {!fixed && workspaces.length ? <details className="rudy-scopes" open={!target}><summary>切換對話範圍</summary><div className="rudy-fields">
        <Field label="診斷 Workspace">{control => <select {...control} value={scope.workspace_id ?? ''}
          onChange={event => {
            const target = workspaces.find(item => item.id === event.currentTarget.value);
            const next = { workspace_id: target?.id };
            onSelect(target && !canDiagnose(next) ? { ...next, project_id: target.project_ids[0] } : next);
          }}>
          <option value="">選擇 Workspace</option>
          {workspaces.map(item => <option value={item.id} key={item.id}>{item.id}</option>)}
        </select>}</Field>
        {workspace?.project_ids.length ? <Field label="診斷 Project">{control => <select {...control} value={scope.project_id ?? ''}
          onChange={event => onSelect({ workspace_id: workspace.id, project_id: event.currentTarget.value || undefined })}>
          {workspaceLevel ? <option value="">Workspace 範圍</option> : null}
          {workspace.project_ids.map(id => <option value={id} key={id}>{id}</option>)}
        </select>}</Field> : null}
      </div></details> : null}
      {workspace ? <RudyWorkspace key={JSON.stringify(scope)} request={request} workspace={workspace.id} project={scope.project_id}
        page={pageId} canReadTasks={canReadTasks(scope)} canUseHistory={canUseHistory} source={source} /> :
        globalChat ? <RudyChatPanel request={request} scope={scope} page={pageId} source={source} canReadTasks={canReadTasks(scope)} /> :
          !workspaces.length ? <p>目前沒有可診斷的 Workspace。</p> : null}
    </div>
  </dialog>;
}

function RudyWorkspace({ request, workspace, project, page, source, canReadTasks, canUseHistory }: {
  request: AdminRequest; workspace: string; project?: string; page: string; source: RudyPageContext; canReadTasks: boolean; canUseHistory: boolean;
}) {
  const [tool, setTool] = useState<'history' | 'diagnose' | 'chat'>('chat');
  const expanded = useContext(Rudy)?.expanded;
  useLayoutEffect(() => {
    if (!expanded) setTool('chat');
  }, [expanded]);
  const showHistory = tool === 'history';
  const [conversationID, setConversationID] = useState<string>();
  const [thread, setThread] = useState(0);
  function selectConversation(id?: string) {
    setConversationID(id);
    setThread(previous => previous + 1);
  }
  const visitHistory = (id: string) => { selectConversation(id); setTool('history'); };
  const evidence: RudyEvidenceRef | undefined = source.sandboxRunId && project
    ? { kind: 'sandbox', project_id: project, work_id: source.sandboxRunId }
    : source.verificationWorkId ? { kind: 'gateway', work_id: source.verificationWorkId } : undefined;

  return <>
    <div className="rudy-tools">
      {(['chat', 'diagnose', 'history'] as const).map(id => id !== 'history' || canUseHistory ?
        <Button key={id} compact variant="quiet" aria-pressed={tool === id} onClick={() => setTool(id)}>
          {{ chat: '對話', diagnose: '模型排錯', history: '私人歷程' }[id]}
        </Button> : null)}
    </div>
    {showHistory && canUseHistory ? <div className="rudy-scroll"><RudyHistory request={request} workspace={workspace} project={project} conversationID={conversationID}
      onConversationChange={selectConversation} /></div> : null}
    {tool === 'diagnose' ? <div className="rudy-scroll">
      {evidence && canUseHistory ? <SaveRudyEvidence request={request} workspace={workspace} project={project} evidence={evidence} onSaved={visitHistory} /> : null}
      <RudyForm key={JSON.stringify(source)} request={request} workspace={workspace} project={project} source={source} canReadTasks={canReadTasks}
        onSaved={canUseHistory ? visitHistory : undefined} />
    </div> : null}
    <div className="rudy-thread" hidden={tool !== 'chat'}>
      <RudyChatPanel key={thread} request={request} scope={{ workspace_id: workspace, project_id: project }}
        page={page} source={source} canReadTasks={canReadTasks} conversationId={conversationID} saveHistory={canUseHistory}
        onTurn={turn => { if (turn.conversation_id) setConversationID(turn.conversation_id); }} />
    </div>
  </>;
}

function RudyForm({ request, workspace, project, source, canReadTasks, onSaved }: {
  request: AdminRequest; workspace: string; project?: string; source: RudyPageContext; canReadTasks: boolean;
  onSaved?: (conversationID: string) => void;
}) {
  const [mode, setMode] = useState(canReadTasks && source.taskId ? 'task' : 'model');
  const [query, setQuery] = useState<RudyQuery | undefined>(() => {
    if (canReadTasks && source.taskId) return { task_id: source.taskId, attempt_id: source.attemptId };
    if (source.providerId && source.modelId) return { provider_id: source.providerId, model_id: source.modelId };
  });
  const read = useCallback((signal: AbortSignal) => {
    const params = new URLSearchParams();
    if (project) params.set('project_id', project);
    for (const [name, value] of Object.entries(query ?? {})) if (value) params.set(name, value);
    return request<Diagnosis>(`/workspaces/${encodeURIComponent(workspace)}/rudy/model-diagnosis?${params}`, { signal });
  }, [request, workspace, project, query]);
  const result = useAdminRead(read, undefined, Boolean(query));
  const task = mode === 'task';
  const summary = result.data && (result.data.status === 'eligible' ? '目前未發現模型設定阻擋' :
    result.data.status === 'blocked' ? '目前模型設定有阻擋' : '尚無可供核對的 Provider 模型紀錄');

  return <>
    <form className="rudy-query" onChange={() => setQuery(undefined)} onSubmit={event => {
      event.preventDefault();
      const data = new FormData(event.currentTarget);
      setQuery(task ? { task_id: field(data, 'task_id'), attempt_id: field(data, 'attempt_id') || undefined } :
        { provider_id: field(data, 'provider_id'), model_id: field(data, 'model_id') });
    }}>
      {canReadTasks ? <Field label="診斷依據">{control => <select {...control} value={mode} onChange={event => setMode(event.currentTarget.value)}>
        <option value="model">Provider 與模型</option><option value="task">任務 ID</option>
      </select>}</Field> : null}
      <div className="rudy-fields" key={mode}>
        {task ? <>
          <TextField label="任務 ID" name="task_id" defaultValue={source.taskId} required {...identifier} />
          {source.attemptId ? <TextField label="Attempt ID" name="attempt_id" defaultValue={source.attemptId} {...identifier} /> : null}
        </> : <>
          <TextField label="Provider ID" name="provider_id" defaultValue={source.providerId} required {...identifier} />
          <TextField label="模型 ID" name="model_id" defaultValue={source.modelId} required maxLength={256}
            pattern="\S+" autoCapitalize="none" spellCheck={false} />
        </>}
      </div>
      <div className="ag-actions"><Button type="submit" variant="primary" disabled={result.loading}>查詢模型阻擋</Button></div>
    </form>
    <p className="rudy-status" role="status">{result.loading ? '' : !result.error ? summary : ''}</p>
    {result.loading ? <progress aria-label="正在查詢模型阻擋" /> : null}
    {result.error ? <Notice message={result.failure instanceof AdminError && [403, 404].includes(result.failure.status)
      ? '目前範圍無法取得這筆診斷。請核對識別碼及存取權。' : result.error} retry={result.reload} /> : null}
    {result.data && !result.error && !result.loading ? <>
      <RudyResult diagnosis={result.data} />
      {onSaved && query ? <SaveRudyEvidence key={JSON.stringify(query)} request={request} workspace={workspace} project={project} onSaved={onSaved}
        evidence={'task_id' in query ? { kind: 'task', project_id: result.data.scope.project_id, work_id: query.task_id, attempt_id: query.attempt_id } :
          { kind: 'model', project_id: project, provider_id: query.provider_id, model_id: query.model_id }} /> : null}
    </> : null}
  </>;
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return <div><dt>{label}</dt><dd>{children}</dd></div>;
}

const on = (value: boolean) => value ? '啟用' : '停用';
const allowed = (value: boolean) => value ? '允許' : '未允許';
const grants = { missing: '尚未授權', granted: '已授權', revoked: '已撤回' };
const sync = { pending: '待同步', succeeded: '同步成功', failed: '同步失敗' } as Record<string, string>;

function RudyResult({ diagnosis }: { diagnosis: Diagnosis }) {
  const { scope, model, project, task } = diagnosis;
  return <section className="rudy-result" aria-label="模型診斷結果">
    {model ? <p className="rudy-target"><code>{model.provider_id}／{model.model_id}</code></p> : null}
    {diagnosis.blockers.length ? <ul>{diagnosis.blockers.map(code => <li key={code}>
      <strong>{blockers[code]?.[0] ?? code}</strong>
      {blockers[code]?.[1] ? <p>{blockers[code][1]}</p> : null}
    </li>)}</ul> : null}
    {diagnosis.status === 'eligible' ? <p>依目前設定判定。實際調用結果請查閱任務紀錄。</p> : null}
    {diagnosis.status === 'unverified' ? <p>可在引用資料核對任務狀態。若已知 Provider 與模型 ID，可另外查詢目前設定。</p> : null}
    {diagnosis.actions.length ? <div className="ag-actions">
      {diagnosis.actions.includes('workspace_provider_grants') ? <a className="button" href={scopedHref('providers', scope)}>開啟 Workspace 使用權設定</a> : null}
      {model && diagnosis.actions.includes('provider_settings') ? <a className="button" href={scopedHref('providers', scope, model.provider_id)}>開啟 Provider 與模型設定</a> : null}
    </div> : null}
    <details>
      <summary>引用資料</summary>
      <dl className="rudy-facts">
        <Fact label="Gateway 檢查時間"><DateTime value={diagnosis.checked_at} /></Fact>
        <Fact label="Workspace"><code>{scope.workspace_id}</code></Fact>
        {scope.project_id ? <Fact label="Project"><code>{scope.project_id}</code></Fact> : null}
      </dl>
      {model ? <>
        <h3>目前 Provider、清冊與 Workspace 使用權</h3>
        <dl className="rudy-facts">
          <Fact label="Provider 設定版本">v{model.provider_version}</Fact>
          <Fact label="Provider 狀態">{on(model.provider_enabled)} · {model.provider_available ? '可用' : '未就緒'}</Fact>
          <Fact label="模型狀態">{on(model.model_enabled)} · {model.model_present ? '清冊已回報' : '清冊未包含'}</Fact>
          <Fact label="Workspace 使用權">{grants[model.workspace_grant]}</Fact>
          <Fact label="同步狀態">{sync[model.sync_status] ?? model.sync_status}</Fact>
          {model.sync_error_code ? <Fact label="同步結果代碼"><code>{model.sync_error_code}</code></Fact> : null}
          {model.last_sync_success_at ? <Fact label="最近成功同步"><DateTime value={model.last_sync_success_at} /></Fact> : null}
          {model.manager_revision ? <Fact label="Manager 清冊版本">v{model.manager_revision}</Fact> : null}
        </dl>
      </> : null}
      {project ? <>
        <h3>目前 Project 政策與模型別名</h3>
        <dl className="rudy-facts">
          <Fact label="政策版本">v{project.policy_version}</Fact>
          <Fact label="執行範圍">{on(project.workspace_enabled)} · {allowed(project.workspace_allowed)}</Fact>
          {project.model_alias ? <Fact label="模型別名"><code>{project.model_alias}</code> v{project.alias_version} · {on(project.alias_enabled)} · {allowed(project.alias_allowed)}</Fact> : null}
        </dl>
      </> : null}
      {task ? <>
        <h3>當次任務紀錄</h3>
        <dl className="rudy-facts">
          <Fact label="任務 ID"><a href={scopedHref('tasks', scope, task.task_id)}><code>{task.task_id}</code></a></Fact>
          {task.attempt_id ? <Fact label="Attempt ID"><code>{task.attempt_id}</code></Fact> : null}
          <Fact label="紀錄狀態"><code>{task.status}</code></Fact>
          {task.reason_code ? <Fact label="紀錄原因"><code>{task.reason_code}</code></Fact> : null}
          <Fact label="任務更新時間"><DateTime value={task.updated_at} /></Fact>
          <Fact label="當時政策版本">v{task.policy_version}</Fact>
          {task.publication_revision ? <Fact label="發布版本">v{task.publication_revision}</Fact> : null}
          {task.model_version ? <Fact label="當時模型設定版本"><code>{task.model_alias}</code> v{task.model_version}</Fact> : null}
        </dl>
      </> : null}
    </details>
  </section>;
}
