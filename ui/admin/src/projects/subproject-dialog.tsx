import { useEffect, useRef, type ReactNode } from 'react';
import { Button } from '@agent-gateway/ui';
import { useUnsavedChanges } from '../unsaved-changes';

export function SubprojectDialog({ title, busy, dirty, close, children }: {
  title: string; busy: boolean; dirty?: boolean; close: () => void; children: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  useUnsavedChanges(!!dirty);
  useEffect(() => { dialog.current?.showModal(); }, []);
  useEffect(() => { heading.current?.focus(); }, [title]);
  function dismiss() {
    if (busy || (dirty && !window.confirm('捨棄尚未儲存的變更？'))) return;
    dialog.current?.close();
    close();
  }
  return <dialog className="project-status-dialog subproject-editor" ref={dialog} aria-labelledby="subproject-dialog-title"
    onCancel={event => { event.preventDefault(); dismiss(); }}>
    <div className="ag-stack">
      <h2 id="subproject-dialog-title" ref={heading} tabIndex={-1}>{title}</h2>
      {children}
      <div className="ag-actions"><Button disabled={busy} onClick={dismiss}>關閉</Button></div>
    </div>
  </dialog>;
}
