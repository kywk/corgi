import { useCallback, useId, useLayoutEffect, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest } from '../api';
import { DateTime, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { adminHref, agentResourcesHref, scopedHref, scopeQuery } from '../routes';
import { rudyHistoryAPI } from './rudy-history-api';
import type { RudyEvidenceFact, RudyEvidenceSummary, RudyHandoffPreview } from './rudy-history-api';

const objectives = { model: '確認模型使用資格', task: '追查任務執行結果', sandbox: '核對隔離試跑與清理結果', gateway: '核對 Gateway 模型實測' };
const labels: Record<string, string> = {
  provider_version: 'Provider 設定版本', catalog_sync: '模型清冊同步', workspace_grant: 'Workspace 使用權', policy_version: '政策版本',
  publication_revision: '發布版本', model_version: '模型版本', draft_version: '草稿版本', target_worker: '指定 Worker',
  tool_mode: '工具模式', provider_id: 'Provider', model_id: '模型', connection_version: '連線版本', status: '狀態', reason_code: '原因代碼',
  verdict: '驗證結果', gateway_cleanup: 'Gateway 清理', worker_cleanup: 'Worker 清理', external_cleanup: '外部資料清理', usage_status: '用量狀態',
};
const values: Record<string, string> = {
  eligible: '目前可使用', blocked: '目前有阻擋', granted: '已授權', missing: '未授權', revoked: '已撤回',
  queued: '等待執行', running: '執行中', completed: '已完成', succeeded: '成功', failed: '失敗', canceled: '已取消', expired: '已逾時',
  prepared: '待確認費用', not_verified: '尚未驗證', passed: '通過', stub: '工具替身',
  pending: '待處理', released: '已回收', unconfirmed: '回收待確認', not_allocated: '未配置', not_applicable: '無外部測試資料',
  measured: '已取得用量', unknown: '用量待確認', reserved: '已預留', not_sent: '未送出',
};
const pending: Record<string, string> = {
  provider_disabled: '確認平台是否應啟用 Provider。', provider_unavailable: '檢查 Provider 連線與憑證狀態。',
  model_disabled: '確認平台是否應啟用模型。', model_not_in_catalog: '核對清冊與模型識別碼。',
  workspace_grant_missing: '請有權限的管理者確認 Workspace 使用權。', workspace_grant_revoked: '確認 Workspace 使用權的撤回原因。',
  project_mapping_missing: '確認 Project 執行範圍對應。', project_workspace_disabled: '核對 Project 執行範圍與政策。',
  project_model_alias_missing: '確認 Project 模型別名設定。', project_model_alias_disabled: '確認 Project 模型別名的啟用狀態。',
  project_model_policy_denied: '核對 Project 模型政策。', model_ineligible: '核對目前模型資格。',
  trace_task_reason: '開啟原任務，核對當次派送與回報。', verify_sandbox_result: '核對指定 Worker 的試跑結果。',
  check_worker_cleanup: '確認 Worker 是否已回收臨時環境。', verify_gateway_result: '確認目前連線的模型實測結果。',
};

function workHref(workspace: string, { evidence, sandbox_source }: RudyEvidenceSummary) {
  switch (evidence.kind) {
    case 'model': return undefined;
    case 'task': return scopedHref('tasks', { workspace_id: workspace, project_id: evidence.project_id }, evidence.work_id);
    case 'sandbox': return sandbox_source && agentResourcesHref(
      { workspace_id: sandbox_source.workspace_id, project_id: sandbox_source.project_id },
      { resource_id: sandbox_source.resource_id, sandbox: '1', sandbox_run: evidence.work_id },
    );
    case 'gateway': return adminHref('rudy', { id: evidence.work_id });
  }
}

export function RudyEvidenceView({ summary, workspace, showLink = false }: {
  summary: RudyEvidenceSummary; workspace: string; showLink?: boolean;
}) {
  const { evidence, checked, results } = summary;
  const href = showLink ? workHref(workspace, summary) : undefined;
  return <div className="rudy-evidence">
    <dl className="rudy-facts">
      <div><dt>目標</dt><dd>{objectives[evidence.kind]}</dd></div>
      <div><dt>Workspace</dt><dd><code>{workspace}</code></dd></div>
      {'project_id' in evidence && evidence.project_id ? <div><dt>Project</dt><dd><code>{evidence.project_id}</code></dd></div> : null}
      <div><dt>{evidence.kind === 'model' ? 'Provider／模型' : '工作識別'}</dt><dd><code>{evidence.kind === 'model'
        ? `${evidence.provider_id}／${evidence.model_id}` : evidence.work_id}</code></dd></div>
      {evidence.kind === 'task' && evidence.attempt_id ? <div><dt>Attempt ID</dt><dd><code>{evidence.attempt_id}</code></dd></div> : null}
    </dl>
    <EvidenceFacts title="已查項目" facts={checked} />
    <EvidenceFacts title="已知結果" facts={results} />
    <div>
      <p className="rudy-evidence-label">待確認事項</p>
      {summary.pending.length ? <ul>{summary.pending.map(code => <li key={code}>{pending[code] ?? code}</li>)}</ul> : <p>目前無待確認事項。</p>}
    </div>
    {href ? <div><a className="button secondary" href={href}>開啟原始紀錄</a></div> : null}
  </div>;
}

function EvidenceFacts({ title, facts }: { title: string; facts: RudyEvidenceFact[] }) {
  return <div>
    <p className="rudy-evidence-label">{title}</p>
    <dl className="rudy-facts">{facts.map(({ name, value }) => <div key={name}>
      <dt>{labels[name] ?? name}</dt>
      <dd>{name.endsWith('_id') || name === 'target_worker' || name === 'reason_code' ? <code>{value}</code> : values[value] ?? value}</dd>
    </div>)}</dl>
  </div>;
}

export function RudyHandoffShare({ api, workspace, project, conversationID }: {
  api: ReturnType<typeof rudyHistoryAPI>; workspace: string; project?: string; conversationID: string;
}) {
  const [preview, setPreview] = useState<RudyHandoffPreview>();
  const [link, setLink] = useState('');
  const [copied, setCopied] = useState(false);
  const previewTitle = useId();
  const previewHeading = useRef<HTMLHeadingElement>(null);
  const previewSection = useRef<HTMLElement>(null);
  const linkField = useRef<HTMLInputElement>(null);
  const action = useAdminAction();
  const needsNewPreview = action.failure instanceof AdminError && action.failure.code === 'rudy_handoff_preview_required';
  useLayoutEffect(() => {
    if (!preview) return;
    previewHeading.current?.focus({ preventScroll: true });
    previewSection.current?.scrollIntoView({ block: 'nearest' });
  }, [preview]);
  useLayoutEffect(() => { if (link) linkField.current?.focus(); }, [link]);

  function loadPreview() {
    void action.run(async () => setPreview(await api.preview(conversationID)));
  }

  function confirm() {
    if (!preview) return;
    void action.run(async () => {
      const handoff = await api.share(conversationID, preview.preview_token);
      const url = new URL(window.location.href);
      url.hash = adminHref('scope', { query: {
        ...scopeQuery({ workspace_id: workspace, project_id: project }), rudy_handoff: handoff.handoff_id,
      } });
      setLink(url.href);
      setPreview(undefined);
    });
  }

  return <div className="rudy-handoff-share">
    {action.error ? <Notice message={needsNewPreview ? '摘要已更新或預覽已過期。請重新預覽。' : action.error} /> : null}
    {link ? <>
      <Field label="交接連結">{control => <input {...control} ref={linkField} readOnly value={link}
        onFocus={event => event.currentTarget.select()} />}</Field>
      <div className="ag-actions"><Button onClick={() => {
        void (async () => {
          try { await navigator.clipboard.writeText(link); setCopied(true); }
          catch { linkField.current?.focus(); linkField.current?.select(); }
        })();
      }}>複製交接連結</Button></div>
      <p role="status">{copied ? '已複製交接連結。' : '接手者登入後，依自身權限查閱原始證據。'}</p>
    </> : preview ? <section className="rudy-handoff-preview" aria-labelledby={previewTitle} ref={previewSection}>
      <h4 id={previewTitle} tabIndex={-1} ref={previewHeading}>交接摘要預覽</h4>
      <RudyEvidenceView summary={preview.summary} workspace={workspace} />
      <div className="ag-actions">
        {needsNewPreview ? <Button variant="primary" disabled={action.busy} onClick={loadPreview}>重新預覽摘要</Button> :
          <Button variant="primary" disabled={action.busy} onClick={confirm}>確認產生交接連結</Button>}
        <Button disabled={action.busy} onClick={() => { setPreview(undefined); action.reset(); }}>取消預覽</Button>
      </div>
    </section> : <div className="ag-actions"><Button disabled={action.busy} onClick={loadPreview}>預覽交接摘要</Button></div>}
  </div>;
}

export function RudyHandoffRoute({ request, query, onAccessLost }: { request: AdminRequest; query: URLSearchParams; onAccessLost: () => void }) {
  const workspace = query.get('workspace_id');
  const project = query.get('project_id') ?? undefined;
  const id = query.get('rudy_handoff');
  return workspace && id ? <RudyHandoffDialog key={JSON.stringify([workspace, project, id])}
    request={request} workspace={workspace} project={project} id={id} onAccessLost={onAccessLost} /> : null;
}

function RudyHandoffDialog({ request, workspace, project, id, onAccessLost }: {
  request: AdminRequest; workspace: string; project?: string; id: string; onAccessLost: () => void;
}) {
  const title = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const hasRead = useRef(false);
  const read = useCallback(async (signal: AbortSignal) => {
    const evidence = await rudyHistoryAPI(request, workspace, project).handoff(id, signal);
    if (!signal.aborted) hasRead.current = true;
    return evidence;
  }, [request, workspace, project, id]);
  const handoff = useAdminRead(read, 5000);
  const denied = handoff.failure instanceof AdminError && [403, 404].includes(handoff.failure.status);
  useLayoutEffect(() => { if (!dialog.current?.open) dialog.current?.showModal(); }, []);
  useLayoutEffect(() => { if (denied && hasRead.current) onAccessLost(); }, [denied, onAccessLost]);
  return <dialog className="ag-ui rudy-panel rudy-shared-handoff" aria-labelledby={title} ref={dialog}
    onClose={() => { window.location.hash = scopedHref('scope', { workspace_id: workspace, project_id: project }); }}>
    <header>
      <h1 id={title}>Rudy 診斷交接</h1>
      <Button compact onClick={() => dialog.current?.close()}>關閉交接</Button>
    </header>
    <div className="rudy-body">
      {denied ? <Notice message="目前無法讀取這筆交接證據。請確認連結及存取權。" retry={handoff.reload} /> :
        <ReadFeedback resource={handoff} label="交接證據" />}
      {handoff.data && !handoff.failure ? <>
        <p className="ag-hint">交接時間 <DateTime value={handoff.data.created_at} /></p>
        <RudyEvidenceView workspace={workspace} summary={handoff.data.summary} showLink />
        <div><Button disabled={handoff.loading} onClick={handoff.reload}>重新讀取證據</Button></div>
      </> : null}
    </div>
  </dialog>;
}
