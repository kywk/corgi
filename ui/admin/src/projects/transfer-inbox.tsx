import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError, type AdminRequest, type AdminSession } from '../api';
import { Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { scopedHref } from '../routes';
import { useUnsavedChanges } from '../unsaved-changes';
import { hasWorkspaceAdminAction } from '../workbench/workbench-access';
import { SubprojectEditor } from './subproject-editor';
import { statusLabels, TransferDialog, TransferImpact } from './transfer-dialog';
import { arrivals, decide, readArrival, readTransfers, type Decision, type Transfer } from './transfers';
import './subprojects.css';

type Context = { workspace: string; request: AdminRequest; onAccessLost: () => void };
type Refresh = { locked: boolean; refresh: (message?: string) => void };

export function TransferInbox({ workspace, request, session, onAccessLost, focus }: Context & {
  session: AdminSession; focus: string | null;
}) {
  const list = useAdminRead(useCallback(signal => readTransfers(request, workspace, signal), [request, workspace]));
  const [message, setMessage] = useState('');
  const receipt = useRef<HTMLParagraphElement>(null);
  useEffect(() => { if (message) receipt.current?.focus(); }, [message]);
  if (useAccessRecovery(list.failure, onAccessLost)) return null;
  const rows = list.data;
  const current = rows && arrivals(rows, workspace);
  const shared = { workspace, request, onAccessLost, locked: list.loading, refresh(result = '') {
    setMessage(result);
    list.reload();
  } };
  function section(pending: boolean) {
    const group = rows?.filter(row => (row.status === 'pending') === pending);
    return <Panel title={pending ? '待處理' : '移轉歷史'}>
      <div className="ag-stack">
        {!group?.length && <p>{pending ? '沒有待處理的申請。' : '尚無移轉紀錄。'}</p>}
        {group?.map(row => <TransferRow key={row.transferId} {...shared} row={row} focused={row.transferId === focus} />)}
      </div>
    </Panel>;
  }
  return <div className="ag-stack subprojects">
    <PageHeader title="子專案移轉" description={`Workspace · ${workspace}`}
      actions={<Button disabled={list.loading} onClick={() => shared.refresh()}>重新整理</Button>} />
    <ReadFeedback resource={list} label="移轉收件匣" />
    {message && <p ref={receipt} tabIndex={-1} role="status">{message}</p>}
    {rows && !list.error && <>
      {focus && !rows.some(row => row.transferId === focus) && <Notice message="找不到或無權存取這筆申請。" />}
      {section(true)}
      <Panel title="目前移入的子專案">
        <div className="ag-stack">
          {!current?.length ? <p>接受移轉後，可在這裡重新配置需求。</p> : <>
            <p>原服務沿用母案 Key。移入後須重新配置並逐項啟用，未啟用的需求不接收新件。</p>
            {current.map(row => <Arrival key={row.transferId} {...shared} row={row}
              canConfigure={hasWorkspaceAdminAction(session, workspace, 'binding.manage')} />)}
          </>}
        </div>
      </Panel>
      {section(false)}
    </>}
  </div>;
}

const labels = { cancel: '取消移轉', accept: '接受移轉', reject: '拒絕移轉' };

export function TransferRow({ workspace, request, onAccessLost, locked, refresh, row, focused }: Context & Refresh & {
  row: Transfer; focused: boolean;
}) {
  const summary = useRef<HTMLElement>(null);
  const [reason, setReason] = useState('');
  const action = useAdminAction();
  const pending = row.status === 'pending';
  const incoming = row.targetWorkspaceId === workspace;
  useEffect(() => {
    if (focused && summary.current) {
      summary.current.parentElement?.setAttribute('open', '');
      summary.current.focus();
    }
  }, [focused]);
  const denied = useAccessRecovery(action.failure, onAccessLost);
  useUnsavedChanges(!denied && pending && !!reason);
  if (denied) return null;
  const busy = locked || action.busy;
  const conflict = action.failure instanceof AdminError && action.failure.status === 409;
  function button(decision: Decision) {
    return <Button variant={decision === 'accept' ? 'primary' : 'secondary'} disabled={busy || !reason.trim()}
      onClick={() => void action.run(async () => {
        try {
          const result = await decide(request, workspace, row, decision, reason);
          setReason('');
          refresh(`${result.projectId} · 移轉${statusLabels[result.status]}`);
        } catch (error) {
          if (error instanceof AdminError && error.status === 409) refresh('版本或申請狀態已變更，請核對最新紀錄。');
          throw error;
        }
      })}>{labels[decision]}</Button>;
  }
  return <details className="subproject-row transfer-row" data-transfer-id={row.transferId}>
    <summary ref={summary}><StatusBadge>{statusLabels[row.status]}</StatusBadge>
      <code>{row.projectId}</code><span>{row.sourceWorkspaceId} → {row.targetWorkspaceId}</span></summary>
    <div className="ag-stack">
      <a href={scopedHref('transfers', { workspace_id: workspace }, undefined, undefined, { focus: row.transferId })}>
        申請 {row.transferId}</a>
      <p>移轉理由　{row.reason}</p>
      {pending ? <>
        <TransferImpact data={row} />
        <Field label="決定理由">{control => <textarea {...control} rows={2} required disabled={busy}
          value={reason} onChange={event => setReason(event.currentTarget.value)} />}</Field>
        {action.error && <Notice message={conflict ? '版本或申請狀態已變更。請核對最新紀錄。' : action.error} />}
        <div className="ag-actions">{incoming ? <>{button('accept')}{button('reject')}</> : button('cancel')}</div>
      </> : <>
        <p>申請時歸屬期 {row.epoch} · 子專案 v{row.revision} · 需求 {row.requirements} 項 · 執行中任務 {row.runningTasks} 件</p>
        {row.decisionReason && <p>決定理由　{row.decisionReason}</p>}
      </>}
    </div>
  </details>;
}

function Arrival({ row, workspace, request, onAccessLost, canConfigure, locked, refresh }: Context & Refresh & {
  row: Transfer; canConfigure: boolean;
}) {
  const [dialog, setDialog] = useState<'configure' | 'transfer'>();
  const project = row.projectId;
  const epoch = row.epoch + 1;
  const resource = useAdminRead(useCallback(signal => readArrival(request, workspace, row, canConfigure, signal),
    [request, workspace, row, canConfigure]));
  const origin = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    if (!dialog && !locked && !resource.loading && origin.current) {
      origin.current.focus();
      origin.current = null;
    }
  }, [dialog, locked, resource.loading]);
  if (useAccessRecovery(resource.failure, onAccessLost)) return null;
  const data = resource.data;
  const bindings = data?.preview?.bindings;
  const enabled = bindings?.filter(item => item.enabled).length ?? 0;
  const status = !bindings?.some(item => item.bindingId) ? '待配置'
    : enabled > 0 && enabled < bindings.length ? '部分啟用' : '已配置';
  function close(message?: string) {
    setDialog(undefined);
    if (message) refresh(message);
  }
  return <section className="ag-stack transfer-current" data-project-id={project}>
    <h3><code>{project}</code> · 歸屬期 {epoch}</h3>
    <ReadFeedback resource={resource} label="目前配置" />
    {data && !resource.error && <>
      {bindings && <p>子專案 v{data.child.revision} · {status} · 啟用 {enabled} / {bindings.length}</p>}
      <div className="ag-actions">
        {canConfigure && <Button disabled={locked || resource.loading} aria-haspopup="dialog"
          onClick={event => { origin.current = event.currentTarget; setDialog('configure'); }}>配置與啟停</Button>}
        <Button disabled={locked || resource.loading} aria-haspopup="dialog" onClick={event => { origin.current = event.currentTarget; setDialog('transfer'); }}>移轉子專案</Button>
      </div>
      {dialog === 'configure' && canConfigure && <SubprojectEditor request={request} child={data.child}
        canToggle close={close} reload={resource.reload} onAccessLost={onAccessLost} />}
      {dialog === 'transfer' && <TransferDialog request={request} workspace={workspace} project={project}
        close={close} onAccessLost={onAccessLost} />}
    </>}
  </section>;
}
