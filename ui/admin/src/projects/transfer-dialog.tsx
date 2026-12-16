import { useCallback, useMemo, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError, type AdminRequest } from '../api';
import { ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { SubprojectDialog } from './subproject-dialog';
import { proposal, readOptions, type Options, type Transfer } from './transfers';

export const statusLabels = { pending: '待處理', accepted: '已接受', rejected: '已拒絕', cancelled: '已取消' };

export function TransferImpact({ data }: { data: Options | Transfer }) {
  return <>
    <p>歸屬期 {data.epoch} · 子專案 v{data.revision} · 受影響需求 {data.requirements} 項 · 執行中任務 {data.runningTasks} 件</p>
    <p>接受前由來源管理。拒絕或取消會保留原配置。已接受的任務按原快照完成，費用留在來源，新任務由目標負擔。</p>
    <p>接受後清除配給，關閉更名與封存權。原服務沿用母案 Key 查詢，目標須重新配置並啟用才能接收新件。</p>
  </>;
}

export function TransferDialog({ request, workspace, project, close, onAccessLost }: {
  request: AdminRequest; workspace: string; project: string; close: (message?: string) => void; onAccessLost: () => void;
}) {
  const options = useAdminRead(useCallback(signal => readOptions(request, workspace, project, signal), [request, workspace, project]));
  const submit = useMemo(() => proposal(request, workspace, project), [request, workspace, project]);
  const [target, setTarget] = useState('');
  const [reason, setReason] = useState('');
  const [immediate, setImmediate] = useState(false);
  const action = useAdminAction();
  if (useAccessRecovery(options.failure ?? action.failure, onAccessLost)) return null;
  const data = options.data;
  const valid = data?.targets.includes(target);
  const both = valid && data?.canAcceptImmediately.includes(target);
  const locked = options.loading || action.busy;
  const conflict = action.failure instanceof AdminError && action.failure.status === 409;

  return <SubprojectDialog title="移轉子專案" busy={action.busy} dirty={!!target || !!reason} close={close}>
    <p>來源 <strong>{workspace}</strong> · <code>{project}</code></p>
    <ReadFeedback resource={options} label="移轉影響" />
    {data && !options.error && <>
      <TransferImpact data={data} />
      {data.targets.length ? <>
        <Field label="目標 Workspace">{control =>
          <select {...control} disabled={locked} value={valid ? target : ''} onChange={event => {
            setTarget(event.currentTarget.value);
            setImmediate(false);
          }}>
            <option value="">選擇目標</option>
            {data.targets.map(id => <option key={id} value={id}>{id}</option>)}
          </select>}</Field>
        <Field label="移轉理由">{control => <textarea {...control} rows={3} required value={reason}
          disabled={locked} onChange={event => setReason(event.currentTarget.value)} />}</Field>
        {both && <label className="admin-check"><input type="checkbox" checked={immediate} disabled={locked}
          onChange={event => setImmediate(event.currentTarget.checked)} />一次完成（同時代表目標接受）</label>}
        {action.error && <Notice message={conflict ? '移轉狀態或版本已變更。請核對最新影響與收件匣後再提出。' : action.error} />}
        <div className="ag-actions"><Button variant="primary" disabled={locked || !valid || !reason.trim()}
          onClick={() => void action.run(async () => {
            try {
              const result = await submit(data, target, reason, !!both && immediate);
              close(`移轉${statusLabels[result.status]} · ${result.transferId} · ${workspace} → ${target}`);
            } catch (error) {
              if (error instanceof AdminError && error.status === 409) {
                setImmediate(false);
                options.reload();
              }
              throw error;
            }
          })}>提出移轉</Button></div>
      </> : <p role="status">目前沒有可移轉的目標。請到收件匣查看待處理申請。</p>}
    </>}
  </SubprojectDialog>;
}
