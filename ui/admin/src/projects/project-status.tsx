import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { Button, Notice, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminClient, Project, ProjectStatus } from '../api';
import { DateTime, Panel, TextAreaField, useAdminAction } from '../components';

const statusLabels = { active: '啟用中', suspended: '已暫停', archived: '已封存' };
const actionLabels = { active: '恢復 Project', suspended: '暫停 Project', archived: '封存 Project' };

export function ProjectStatusLabel({ status }: { status: ProjectStatus }) {
  return <StatusBadge tone={status === 'active' ? 'success' : 'neutral'}>{statusLabels[status]}</StatusBadge>;
}

export function ProjectStatusPanel({ project, status, client, editable, onSaved, onReload }: {
  project: Project; status: ProjectStatus; client: AdminClient; editable: boolean;
  onSaved: (project: Project) => void; onReload: () => void;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const focusHeading = useRef(false);
  const [target, setTarget] = useState<ProjectStatus>();
  const [message, setMessage] = useState('');
  const next = status === 'suspended' ? 'active' : 'suspended';

  useLayoutEffect(() => {
    if (focusHeading.current && status === 'archived') {
      heading.current?.focus();
      focusHeading.current = false;
    }
  }, [status]);

  return <Panel title="Project 狀態" headingRef={heading} actions={editable && status !== 'archived' ?
    <div className="ag-actions project-status-actions">
      <Button onClick={() => setTarget(next)}>{actionLabels[next]}</Button>
      <Button variant="danger-outline" onClick={() => setTarget('archived')}>{actionLabels.archived}</Button>
    </div> : undefined}>
    <dl className="workbench-facts">
      <div><dt>目前狀態</dt><dd><ProjectStatusLabel status={status} /></dd></div>
      {project.status_changed_at ? <div><dt>變更時間</dt><dd><DateTime value={project.status_changed_at} utc /></dd></div> : null}
      {project.status_reason ? <div><dt>變更原因</dt><dd className="resource-preserve">{project.status_reason}</dd></div> : null}
    </dl>
    {status === 'archived' ? <p className="ag-hint">此 Project 已封存，僅供查閱。</p> : null}
    <div role="status">{message}</div>
    {target ? <ProjectStatusDialog project={project} target={target}
      onSave={reason => client.setProjectStatus(project.workspace_id, project.id, target, reason)} onDismiss={() => setTarget(undefined)}
      onReload={onReload} onSaved={saved => {
        focusHeading.current = saved.status === 'archived';
        setMessage(`Project ${statusLabels[target]}。`);
        onSaved(saved);
      }} /> : null}
  </Panel>;
}

function ProjectStatusDialog({ project, target, onSave, onSaved, onDismiss, onReload }: {
  project: Project; target: ProjectStatus; onSave: (reason: string) => Promise<Project>;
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
      if (target === 'archived' && !confirmingArchive) {
        setConfirmingArchive(true);
        return;
      }
      void run(async () => {
        const saved = await onSave(reason.trim());
        dismiss();
        onSaved(saved);
      });
    }}>
      <h1 id={title}>{confirmingArchive ? '確認封存 Project' : actionLabels[target]}</h1>
      <p><strong>{project.name}</strong> <code>{project.id}</code></p>
      <p id={consequence}>{target === 'archived' ? '封存會撤銷所有 Key 並取消未完成的任務，且無法復原。' :
        target === 'suspended' ? '暫停期間會拒絕新任務與租約，仍可查閱既有任務。' : '恢復後可建立新任務與租約。'}</p>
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
          {busy ? '送出中…' : confirmingArchive ? '確認封存' : target === 'archived' ? '繼續封存' : actionLabels[target]}
        </Button>
      </div>
    </form>
  </dialog>;
}
