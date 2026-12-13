import { useCallback, useId, useRef, useState } from 'react';
import { Button, DataTable, Field, StatusBadge } from '@agent-gateway/ui';
import { useResourceOperationKey } from '../agent-resources/agent-resource-editor';
import { DateTime, field, idHint, identifier, isIdentifier, TextField, useAdminAction, useAdminRead } from '../components';
import type { ProjectOption } from '../enterprise/model';
import { policyProject, policyProjectKey, policyProjectLabels } from './api';
import type { DisableScope, PolicyProject, EmergencyDisable, ResourcePolicyAPI } from './api';
import { PolicyFailure, PolicyReadFeedback } from './presentation';
import { PolicyPagination } from './reviews';

export function EmergencyDisableAction({ api, name, projects, enabled, onDisabled }: {
  api: ResourcePolicyAPI; name: string; projects: ProjectOption[]; enabled: boolean; onDisabled: (receipt: EmergencyDisable) => void;
}) {
  const title = useId();
  const impact = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const form = useRef<HTMLFormElement>(null);
  const cancelId = useId();
  const action = useAdminAction();
  const key = useResourceOperationKey();
  const [scope, setScope] = useState<'' | DisableScope['kind']>('');
  const [chosen, setChosen] = useState<PolicyProject[]>([]);
  const names = policyProjectLabels(projects);
  const candidates = projects.map(policyProject).filter(item => !chosen.some(selected => policyProjectKey(selected) === policyProjectKey(item)));
  const [project, setProject] = useState('');
  const [selectionError, setSelectionError] = useState(false);

  function open() {
    form.current?.reset();
    action.reset();
    setScope('');
    setChosen([]);
    setProject('');
    setSelectionError(false);
    dialog.current?.showModal();
    document.getElementById(cancelId)?.focus();
  }

  return <>
    <Button compact variant="danger-outline" disabled={!enabled} onClick={open}>緊急停用</Button>
    <dialog className="resource-revoke-dialog policy-dialog" ref={dialog} aria-labelledby={title} aria-describedby={impact}
      onCancel={event => { if (action.busy) event.preventDefault(); }}>
      <form className="ag-stack" ref={form} method="post" aria-labelledby={title} onSubmit={event => {
        event.preventDefault();
        const reason = field(new FormData(event.currentTarget), 'reason');
        if (!enabled || !scope || !isIdentifier(reason)) return;
        if (scope === 'projects' && !chosen.length) {
          setSelectionError(true);
          event.currentTarget.querySelector<HTMLSelectElement>('select[name="project"]')?.focus();
          return;
        }
        const target: DisableScope = scope === 'all' ? { kind: 'all' } : { kind: 'projects', projects: chosen };
        void action.run(async () => {
          const receipt = await api.emergency(target, reason, key([target, reason]));
          dialog.current?.close();
          onDisabled(receipt);
        });
      }}>
        <h1 id={title}>緊急停用「{name}」</h1>
        <p id={impact}>封鎖生效後停止新使用、排隊領件及受影響結果的交付，並要求執行中的宿主取消。若資源提供強制內容或硬性限制，受影響任務會持續阻擋，直到發布替代政策。</p>
        <PolicyFailure failure={action.failure} />
        <fieldset className="policy-form-body" disabled={action.busy} aria-label="封鎖範圍與原因">
          <Field label="封鎖範圍" required>{control => <select {...control} name="scope" value={scope} onChange={event => {
            setScope(event.currentTarget.value as typeof scope);
            setSelectionError(false);
          }}>
            <option value="">選擇要封鎖的範圍</option><option value="all">所有 Project</option><option value="projects">指定 Project</option>
          </select>}</Field>
          {scope === 'projects' ? <>
            <div className="policy-add-project">
              <Field label="加入 Project" error={selectionError ? '請加入至少一個要封鎖的 Project。' : undefined}>
                {control => <select {...control} name="project" value={project} onChange={event => setProject(event.currentTarget.value)}>
                  <option value="">選擇 Project</option>
                  {candidates.map(item => {
                    const id = policyProjectKey(item);
                    return <option key={id} value={id}>{names.get(id)}</option>;
                  })}
                </select>}
              </Field>
              <Button disabled={!project || chosen.length >= 256} onClick={() => {
                const target = candidates.find(item => policyProjectKey(item) === project);
                if (!target) return;
                setChosen(items => [...items, target]);
                setProject('');
                setSelectionError(false);
              }}>加入</Button>
            </div>
            {chosen.length ? <ul className="policy-overrides">{chosen.map(item => {
              const id = policyProjectKey(item);
              const label = names.get(id) ?? id;
              return <li key={id}><span>{label}</span><Button compact variant="quiet" aria-label={`移除 ${label}`}
                onClick={() => setChosen(items => items.filter(item => policyProjectKey(item) !== id))}>移除</Button></li>;
            })}</ul> : null}
          </> : null}
          <TextField label="停用原因代碼" name="reason" hint={idHint} required {...identifier} />
        </fieldset>
        <div className="ag-actions">
          <Button id={cancelId} disabled={action.busy} onClick={() => dialog.current?.close()}>取消</Button>
          <Button type="submit" variant="danger-outline" disabled={action.busy || !enabled}>{action.busy ? '正在停用…' : '確認緊急停用'}</Button>
        </div>
      </form>
    </dialog>
  </>;
}

const targetStates: Record<string, string> = {
  claim_blocked: '已阻擋領件', cancel_requested: '已要求宿主取消', cancel_confirmed: '宿主已確認取消', result_revoked: '已撤銷結果交付',
};

export function EmergencyProgress({ api, lookupId, receipt, projects, onLookup }: {
  api: ResourcePolicyAPI; lookupId: string; receipt?: EmergencyDisable; projects: ProjectOption[]; onLookup: (id: string) => void;
}) {
  const [cursor, setCursor] = useState('');
  const read = useAdminRead(useCallback(signal => api.disableProgress(lookupId, cursor, signal), [api, lookupId, cursor]), undefined, Boolean(lookupId));
  const current = read.failure ? undefined : read.data?.disable ?? receipt;
  const names = policyProjectLabels(projects);
  return <div className="ag-stack">
    <form className="policy-filters" method="get" aria-label="查詢緊急封鎖進度" onSubmit={event => {
      event.preventDefault();
      const id = field(new FormData(event.currentTarget), 'disable_id');
      if (!isIdentifier(id)) return;
      if (id === lookupId) read.reload();
      else onLookup(id);
    }}>
      <TextField label="封鎖紀錄 ID" name="disable_id" required {...identifier} defaultValue={lookupId} />
      <Button type="submit" disabled={read.loading}>{lookupId ? '重新讀取或查詢' : '查詢進度'}</Button>
    </form>
    <PolicyReadFeedback read={read} label="緊急封鎖進度" />
    {current ? <dl className="policy-facts">
      <div><dt>封鎖範圍</dt><dd>{current.scope.kind === 'all' ? '所有 Project' : current.scope.projects.map(item => names.get(policyProjectKey(item)) ?? policyProjectKey(item)).join('、')}</dd></div>
      <div><dt>狀態</dt><dd>{current.state === 'active' ? '封鎖生效中' : `已由政策 v${current.cleared_by_policy_revision} 解除`}</dd></div>
      <div><dt>操作人員</dt><dd>{current.submitted_by.id}</dd></div>
      <div><dt>原因</dt><dd>{current.reason}</dd></div>
      <div><dt>記錄時間</dt><dd><DateTime value={current.initiated_at} /></dd></div>
    </dl> : null}
    {read.data?.targets.length && !read.failure ? <DataTable className="policy-table" caption="緊急封鎖進度">
      <thead><tr><th scope="col">Project</th><th scope="col">任務／Attempt</th><th scope="col">處置狀態</th></tr></thead>
      <tbody>{read.data.targets.map(target => <tr key={`${policyProjectKey(target)}-${target.task_id}-${target.attempt_id ?? ''}`}>
        <th scope="row">{names.get(policyProjectKey(target)) ?? policyProjectKey(target)}</th>
        <td><code>{target.task_id}</code>{target.attempt_id ? <code className="admin-subline">{target.attempt_id}</code> : null}</td>
        <td><StatusBadge tone={target.state === 'cancel_confirmed' ? 'success' : 'neutral'}>{targetStates[target.state] ?? target.state}</StatusBadge></td>
      </tr>)}</tbody>
    </DataTable> : read.data && !read.failure ? <p className="ag-hint">此頁無受影響任務。</p> : null}
    <PolicyPagination cursor={cursor} next={read.data?.next_cursor} onPage={setCursor} />
  </div>;
}
