import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { Button, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError, type AdminClient, type AvailabilityState, type Project, type ProjectStatus } from '../api';
import { DateTime, Panel, ReadFeedback, TextAreaField, useAdminAction, useAdminRead } from '../components';

const statusLabels = { active: '啟用中', suspended: '已暫停', archived: '已封存' };
const reasons: Record<string, string> = {
  project_suspended: '專案已停用', action_denied: '未獲授權', target_disabled: '目標已停用',
  unpublished: '尚未發布', no_eligible_member: '沒有合格成員',
};

export function ProjectStatusLabel({ status }: { status: ProjectStatus }) {
  return <StatusBadge tone={status === 'active' ? 'success' : 'neutral'}>{statusLabels[status]}</StatusBadge>;
}

export function stateLabel(state: AvailabilityState) {
  const reason = state.reason && (reasons[state.reason] ?? state.reason);
  return `設定${state.enabled ? '啟用' : '停用'}／目前${state.available === undefined ? '可用性待確認' : state.available ? '可用' : '不可用'}${reason ? '，' + reason : ''}`;
}

type Change = { alias?: string; label: string; enabled: boolean; revision: number; impact: string[] };

export function ProjectStatusPanel({ project, status, client, editable, publish, reloading, onSaved, onReload }: {
  project: Pick<Project, 'id' | 'name' | 'workspace_id' | 'revision' | 'slug' | 'status_changed_at' | 'status_reason'>; status?: ProjectStatus; client: AdminClient; editable: boolean; publish: boolean; reloading: boolean;
  onSaved: (project: Project) => void; onReload: () => void;
}) {
  const { workspace_id, id } = project;
  const heading = useRef<HTMLHeadingElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  // A project revision refresh can remount all target buttons.
  const trigger = useRef<string | null>(null);
  const controls = useRef<HTMLDivElement>(null);
  const [archive, setArchive] = useState(false);
  const [change, setChange] = useState<Change>();
  const [message, setMessage] = useState('');
  const { busy, error, reset, run } = useAdminAction();
  const resource = useAdminRead(useCallback(signal => client.availability(workspace_id, id, signal),
    [client, workspace_id, id, project.revision]), undefined, status !== 'archived');
  const snapshot = resource.data;
  const locked = reloading || snapshot?.status === 'archived' || busy || resource.loading || !!resource.error;
  useEffect(() => {
    if (change) dialog.current?.showModal();
    else if (!locked && trigger.current !== null) {
      const target = controls.current?.querySelector<HTMLButtonElement>(`[data-toggle="${CSS.escape(trigger.current)}"]`);
      (target ?? heading.current)?.focus();
      trigger.current = null;
    }
  }, [change, locked]);
  function toggle(label: string, enabled: boolean, impact: string[], alias?: string) {
    if (!snapshot) return null;
    const key = alias ?? '';
    return <Button disabled={locked} aria-haspopup="dialog" data-toggle={key} onClick={() => {
      trigger.current = key;
      reset();
      setMessage('');
      setChange({ alias, label, enabled: !enabled, revision: snapshot.revision, impact });
    }}>{enabled ? '停用' : '啟用'} {label}</Button>;
  }
  function dismiss() {
    dialog.current?.close();
    setChange(undefined);
  }

  return <Panel title="Project 狀態" headingRef={heading}>
    <div className="ag-stack availability-list" ref={controls}>
      <p>Project ID · <code>{id}</code>　Slug · {project.slug || '未設定'}</p>
      {project.status_changed_at && <p>變更時間 · <DateTime value={project.status_changed_at} utc /></p>}
      {project.status_reason && <p>變更原因 · {project.status_reason}</p>}
      {status === 'archived' && <p>此 Project 已封存，僅供查閱。</p>}
      <ReadFeedback resource={resource} label="可用狀態" />
      {snapshot && <>
        <div className="ag-actions">
          <strong>{stateLabel(snapshot.project)}</strong> · v{snapshot.revision}
          {editable && toggle('Project', snapshot.project.enabled, snapshot.targets.map(t => t.alias))}
          {editable && <Button disabled={locked} variant="danger-outline" onClick={() => setArchive(true)}>封存 Project</Button>}
        </div>
        <details open>
          <summary>發布目標（{snapshot.targets.length}）</summary>
          <ul>{snapshot.targets.map(t => {
            const label = (t.kind === 'agent' ? 'Agent ' : 'Group ') + t.alias;
            const groups = t.affectedGroups;
            return <li className="ag-actions" key={t.alias}>
              <strong>{label}</strong><span>{stateLabel(t)}</span>
              {publish && snapshot.status !== 'archived' && toggle(label, t.enabled, t.kind === 'agent' ? groups : [], t.alias)}
            </li>;
          })}</ul>
          {!snapshot.targets.length && <p>尚未發布任何可管理的目標。</p>}
        </details>
        {archive && <ProjectStatusDialog project={project}
          onSave={reason => client.setProjectStatus(workspace_id, id, 'archived', reason)}
          onDismiss={() => setArchive(false)} onReload={() => { resource.reload(); onReload(); }}
          onSaved={saved => { onSaved(saved); heading.current?.focus(); }} />}
      </>}
      <div role="status">{message}</div>
    </div>
    {change && <dialog ref={dialog} aria-label="確認變更" className="project-status-dialog"
      onCancel={e => { e.preventDefault(); if (!busy) dismiss(); }}>
      <form className="ag-stack" onSubmit={e => {
        e.preventDefault();
        void run(async () => {
          try {
            await client.setAvailability(workspace_id, id, change.enabled, change.revision, change.alias);
            setMessage(`已${change.enabled ? '啟用' : '停用'} ${change.label}。`);
          } catch (cause) {
            if (!(cause instanceof AdminError && cause.status === 409)) throw cause;
            setMessage(`版本衝突 · 原版本 v${change.revision}，請比對最新狀態後重新確認 ${change.label}。`);
          }
          dismiss();
          resource.reload();
          onReload();
        });
      }}>
        <h1>{change.enabled ? '啟用' : '停用'} {change.label}</h1>
        <p>{project.name} · <code>{id}</code> · v{change.revision}</p>
        <p>{change.label.startsWith('Group ') ? '不會變更成員的個別開關。' :
          (change.alias ? '受影響的 Group' : '受影響的發布目標') + ' · ' + (change.impact.join('、') || '無')}</p>
        {error && <Notice message={error} />}
        <div className="ag-actions"><Button disabled={busy} onClick={dismiss}>取消</Button>
          <Button type="submit" variant="primary" disabled={busy}>確認變更</Button></div>
      </form>
    </dialog>}
  </Panel>;
}

function ProjectStatusDialog({ project, onSave, onSaved, onDismiss, onReload }: {
  project: Pick<Project, 'id' | 'name'>; onSave: (reason: string) => Promise<Project>;
  onSaved: (project: Project) => void; onDismiss: () => void; onReload: () => void;
}) {
  const title = useId();
  const consequence = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const [reason, setReason] = useState('');
  const [confirmingArchive, setConfirmingArchive] = useState(false);
  const { busy, error, failure, run } = useAdminAction();

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);
  useLayoutEffect(() => {
    if (confirmingArchive) cancel.current?.focus();
  }, [confirmingArchive]);

  function dismiss() {
    dialog.current?.close();
    onDismiss();
  }

  return <dialog className="project-status-dialog" ref={dialog} aria-labelledby={title} aria-describedby={consequence}
    onCancel={event => {
      event.preventDefault();
      if (!busy) dismiss();
    }}>
    <form method="post" className="ag-stack" onSubmit={event => {
      event.preventDefault();
      if (!confirmingArchive) {
        setConfirmingArchive(true);
        return;
      }
      void run(async () => {
        const saved = await onSave(reason.trim());
        dismiss();
        onSaved(saved);
      });
    }}>
      <h1 id={title}>{confirmingArchive ? '確認封存 Project' : '封存 Project'}</h1>
      <p><strong>{project.name}</strong> <code>{project.id}</code></p>
      <p id={consequence}>封存不可復原，只會移除此專案的授權，共用 Key 在其他專案的授權不受影響。</p>
      {confirmingArchive ? <dl className="workbench-facts">
        <div><dt>封存原因</dt><dd className="resource-preserve">{reason.trim()}</dd></div>
      </dl> : <TextAreaField label="變更原因" name="reason" required rows={3} value={reason} readOnly={busy}
        onChange={event => {
          const input = event.currentTarget;
          input.setCustomValidity(input.value && !input.value.trim() ? '請輸入變更原因。' : '');
          setReason(input.value);
        }} />}
      {error ? <Notice message={error} retry={failure instanceof AdminError && failure.status === 409 ? () => {
        dismiss();
        onReload();
      } : undefined} retryLabel="重新載入狀態" /> : null}
      <div className="ag-actions">
        <button type="button" className="button secondary" ref={cancel} disabled={busy} onClick={dismiss}>取消</button>
        <Button type="submit" variant={confirmingArchive ? 'danger-outline' : 'primary'} disabled={busy}>
          {busy ? '送出中…' : confirmingArchive ? '確認封存' : '繼續封存'}
        </Button>
      </div>
    </form>
  </dialog>;
}
