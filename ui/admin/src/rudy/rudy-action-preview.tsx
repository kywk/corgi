import { useEffect, useState } from 'react';
import { Button, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { DateTime, useAdminAction } from '../components';
import { authorizationKey } from '../workbench/workbench-auth';
import { entryHref, pageAllowed } from '../workbench/workbench-access';
import { projectHref } from '../routes';
import { useUnsavedChanges } from '../unsaved-changes';
import { rudyChatRequestKey } from './rudy-chat-api';
import { actionAPI, allowedActions, canConfirm } from './rudy-action-preview-api';
import type { Action, Preview } from './rudy-action-preview-api';
import { BudgetEditor, Difference, OrderEditor, ProjectEditor } from './rudy-action-preview-fields';
import './rudy-action-preview.css';

interface Props {
  request: AdminRequest;
  session: AdminSession;
  scope: AdminScope;
  question?: string;
}

const editors = {
  'project.create': { label: '建立專案', component: ProjectEditor },
  'budget.update': { label: '調整專案預算', component: BudgetEditor },
  'rudy.chat.reorder': { label: '調整客服模型順序', component: OrderEditor },
};

// Only suggest registered pages. Never interpret chat text as a URL or an action payload.
const destinations = [
  ['providers', /憑證|供應商|credential|provider/i, '供應商設定'],
  ['key-requests', /金鑰|key|核發/i, '金鑰申請與審核'],
  ['key-reviews', /複核/i, '金鑰複核'],
  ['release-inbox', /發布|覆核|審批|release/i, '發布收件匣'],
  ['workflows', /流程|審批|核准/i, '流程管理'],
  ['projects', /專案|project/i, '專案設定'],
  ['costs', /預算|成本|budget/i, '成本明細'],
  ['rudy', /客服|排序|備援/i, '客服設定（全平台）'],
] as const;

export function RudyActionPreview({ request, session, scope, question }: Props) {
  const actions = allowedActions(session, scope);
  const links = destinations.filter(([page, pattern]) => pattern.test(question ?? '') && pageAllowed(page, session, scope));
  if (!actions.length && !links.length) return null;
  const key = JSON.stringify([authorizationKey(session), scope.workspace_id, scope.project_id, actions]);
  return <section className="rudy-action-preview ag-stack" aria-label="Rudy 設定操作">
    {links.map(([page, , label]) => <a key={page} href={entryHref(page, scope)}>前往{label}</a>)}
    <Chooser key={key} actions={actions} request={request} scope={scope} />
  </section>;
}

function Chooser({ actions, request, scope }: Pick<Props, 'request' | 'scope'> & { actions: Action['action'][] }) {
  const [selected, select] = useState<Action['action']>();
  if (!selected) return actions.map(action =>
    <Button key={action} onClick={() => select(action)}>{editors[action].label}</Button>);
  return <Operation request={request} scope={scope} selected={selected} close={() => select(undefined)} />;
}

function Operation({ request, scope, selected, close }: Pick<Props, 'request' | 'scope'> & {
  selected: Action['action']; close: () => void;
}) {
  const { label, component: Editor } = editors[selected];
  const [dirty, setDirty] = useState(false);
  const [ticket, setTicket] = useState<{ preview: Preview; requestID: string }>();
  const [revision, setRevision] = useState(0);
  const [unknown, setUnknown] = useState(false);
  const [expired, setExpired] = useState(false);
  const api = actionAPI(request);
  const task = useAdminAction();
  const preview = ticket?.preview;
  const applied = preview?.status === 'applied';
  const status = task.failure instanceof AdminError ? task.failure.status : undefined;
  const denied = status === 401 || status === 403 || status === 404;
  const conflict = status === 409;
  useUnsavedChanges(!denied && !applied && (dirty || !!preview || task.busy));

  useEffect(() => {
    setExpired(false);
    if (preview?.status !== 'preview') return;
    const timer = setTimeout(() => setExpired(true), Math.max(0, Date.parse(preview.expires_at) - Date.now()));
    return () => clearTimeout(timer);
  }, [preview]);

  function submit(action: Action) {
    void task.run(async () => {
      const result = await api.preview(action);
      setTicket({ preview: result, requestID: rudyChatRequestKey() });
    });
  }

  function refresh(confirm: boolean) {
    if (!ticket) return;
    const { preview, requestID } = ticket;
    void task.run(async () => {
      setUnknown(!applied);
      const result = confirm ? await api.confirm(preview, requestID) : await api.lookup(preview.id);
      setTicket({ preview: result, requestID });
      setUnknown(false);
    });
  }

  function edit(reload: boolean) {
    task.reset();
    setTicket(undefined);
    setUnknown(false);
    if (reload) {
      setRevision(value => value + 1);
      setDirty(false);
    }
  }

  if (denied) return <><Notice message="權限已變更或找不到預覽，請重新確認操作範圍。" /><Button onClick={close}>關閉</Button></>;
  const stale = preview && !applied && (expired || preview.status === 'expired' || !(Date.parse(preview.expires_at) > Date.now()));
  return <>
    <strong>{label}</strong>
    {!applied && <fieldset hidden={!!preview} disabled={task.busy || !!preview || conflict}>
      <Editor key={revision} request={request} scope={scope} submit={submit} changed={() => { setDirty(true); task.reset(); }} />
    </fieldset>}
    {preview && <div className="ag-stack" aria-live="polite">
      <StatusBadge tone={applied ? 'success' : 'neutral'}>
        {applied ? '已套用' : unknown && !conflict ? '等待查回' : conflict ? '預覽失效' : stale ? '已到期' : '待確認'}
      </StatusBadge>
      <strong>目標 · {preview.target}</strong>
      <Difference {...preview} />
      <p>影響 · {preview.impact}</p>
      {applied ? <>
        <p>結果版本 {preview.result_version} · 稽核參照 <code>{preview.audit_ref}</code></p>
        {preview.after.action === 'project.create' && preview.project_id && <a href={projectHref({
          workspace_id: preview.after.workspace_id, project_id: preview.project_id,
        }, undefined, { setup: '1' })} onClick={event => {
          if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
          event.preventDefault();
          window.history.pushState(null, '', event.currentTarget.href);
          window.location.reload();
        }}>前往新專案繼續設定</a>}
      </> : <>
        <p>{preview.approval_required ? '需另行覆核，請至專用頁面處理。' : '免覆核'} · 到期時間 <DateTime value={preview.expires_at} /></p>
        <small>預覽 ID · {preview.id}</small>
      </>}
    </div>}
    {task.busy && <p role="status">正在處理，請稍候…</p>}
    {task.error && <Notice message={conflict ? '版本、實測證據或確認狀態已變更。請重新讀取現況再預覽。' :
      unknown ? '尚未確認結果，請查回後再操作。' : task.error} />}
    <div className="ag-actions">
      {conflict ? <Button onClick={() => edit(true)}>重新讀取現況</Button> : preview && !applied && !unknown && <>
        {!stale && canConfirm(preview) && <Button variant="primary" disabled={task.busy} onClick={() => refresh(true)}>確認套用</Button>}
        <Button disabled={task.busy} onClick={() => edit(false)}>{stale ? '編輯並重新預覽' : '返回編輯'}</Button>
      </>}
      {preview && (!conflict || (task.failure instanceof AdminError && task.failure.code === 'idempotency_conflict')) && <Button disabled={task.busy} onClick={() => refresh(false)}>查回結果</Button>}
      <Button variant="quiet" disabled={task.busy} onClick={close}>{applied || unknown ? '關閉' : '取消'}</Button>
    </div>
  </>;
}
