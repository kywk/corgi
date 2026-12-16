import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError, type AdminRequest } from '../api';
import { ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { useUnsavedChanges } from '../unsaved-changes';
import type { Grant, Management } from './subproject-management';
import type { Subproject } from './subproject-policy';
import {
  applyBindings, canApprove, previewBindings, readChildSwitch, samePin, toggleChild,
  type Preview, type Proposal, type Publication, type Requirement,
} from './subproject-bindings';

export function publicationLabel(item: Publication) {
  const model = item.providerId && item.modelId ? ` · ${item.providerId} / ${item.modelId}` : '';
  return `${item.alias} · ${item.agentId}${model} · ${item.publicationId} v${item.publicationRevision}`;
}

export function current(row: Requirement) {
  return row.publicationId
    ? `${row.publicationId} v${row.publicationRevision} · ${row.enabled ? '已啟用' : '已停用'}（配給 v${row.bindingRevision}）`
    : '未配置';
}

export function independentSources(grants: Grant[], child: Subproject) {
  return grants.filter(row => row.projectId === child.id && row.sourceWorkspaceId === child.workspaceId &&
    row.independent && !row.denied && row.accessClient !== child.accessClient).map(row => row.accessClient);
}

type EditorProps = {
  request: AdminRequest; canToggle: boolean; close: (message?: string) => void;
  reload: () => void; onAccessLost: () => void;
} & ({ api: Management; child: Subproject } | {
  api?: undefined; child: Pick<Subproject, 'id' | 'revision' | 'workspaceId'>;
});

export function SubprojectEditor({ request, api, child, canToggle, close, reload, onAccessLost }: EditorProps) {
  const label = api ? child.externalProjectId : child.id;
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const action = useAdminAction();
  const [draft, setDraft] = useState(() => new Map<string, Proposal>());
  const [preview, setPreview] = useState<Preview>();
  const [source, setSource] = useState<string>();
  const resource = useAdminRead(useCallback(async (signal: AbortSignal) => {
    const sources = api ? independentSources(await api.grants(child, signal), child) : [];
    if (source && !sources.includes(source)) throw new AdminError(404);
    const data = await previewBindings(request, child, [], signal, source);
    const state = canToggle ? await readChildSwitch(request, child, signal) : undefined;
    return { data, state, sources };
  }, [request, api, child, canToggle, source]));
  const failure = resource.failure ?? action.failure;
  const denied = useAccessRecovery(failure, onAccessLost);
  const conflict = failure instanceof AdminError && failure.status === 409;
  const busy = action.busy || resource.loading;
  const changes = [...draft.values()];
  const snapshot = resource.data?.data;
  const state = resource.data?.state;
  const dirty = changes.length > 0;
  useUnsavedChanges(dirty && !denied);
  useEffect(() => { dialog.current?.showModal(); }, []);
  useEffect(() => { if (preview) heading.current?.focus(); }, [preview]);
  if (denied) return null;

  function dismiss(message?: string) {
    if (!message && dirty && !window.confirm('捨棄尚未核准的配置？')) return;
    dialog.current?.close();
    close(message);
  }

  function edit(row: Requirement, publication?: Publication, enabled = false) {
    action.reset();
    const next = new Map(draft);
    if (!publication || (!row.missing.length && samePin(row, publication) && enabled === row.enabled)) next.delete(row.requirementId);
    else next.set(row.requirementId, {
      name: row.name, publicationId: publication.publicationId, publicationRevision: publication.publicationRevision, enabled,
    });
    setDraft(next);
  }

  const stale = snapshot && [...draft].some(([id, change]) =>
    !snapshot.bindings.some(row => row.requirementId === id && row.name === change.name) ||
    !snapshot.publications.some(item => samePin(item, change)));

  function submit() {
    void action.run(async () => {
      try {
        if (preview) {
          const result = await applyBindings(request, child, changes, preview, source);
          dismiss(`${label} 配置已核准，稽核 ID ${result.auditId}`);
        } else {
          const plan = await previewBindings(request, child, changes, undefined, source);
          // A removed and re-added requirement can have the same name.
          if ([...draft].some(([id, change]) => !plan.bindings.some(row =>
            row.requirementId === id && row.name === change.name))) throw new AdminError(409);
          setPreview(plan);
        }
      } catch (error) {
        setPreview(undefined);
        if (error instanceof AdminError && error.status === 409) reload();
        throw error;
      }
    });
  }

  function back() {
    setPreview(undefined);
    requestAnimationFrame(() => dialog.current?.querySelector<HTMLButtonElement>('[data-preview]')?.focus());
  }

  const toggleLabel = state?.enabled ? '暫停子專案' : '恢復子專案';
  const data = preview ?? snapshot;
  return <dialog ref={dialog} className="project-status-dialog subproject-editor" aria-labelledby="binding-title"
    onCancel={event => { event.preventDefault(); if (!action.busy) dismiss(); }}>
    <div className="ag-stack">
      <h2 id="binding-title" ref={heading} tabIndex={-1}>{preview ? '核對配置異動' : '配置需求'} · {api ? child.name : '移入子專案'}</h2>
      <p><code>{label}</code> · {child.workspaceId} · 子專案 v{child.revision}</p>
      {api && <Field label="配給來源" hint="獨立來源只列雙方共同核准的需求，配給分開儲存。">{control =>
        <select {...control} disabled={busy || !!preview || !!resource.failure} value={source ?? ''} onChange={event => {
          if (dirty && !window.confirm('切換來源會捨棄尚未核准的配置，確定切換？')) return;
          setDraft(new Map());
          action.reset();
          setSource(event.currentTarget.value || undefined);
        }}>
          <option value="">{child.accessClient}（建立者）</option>
          {resource.data?.sources.map(id => <option key={id} value={id}>{id}（獨立授權）</option>)}
        </select>}</Field>}
      {resource.failure && conflict ? <Notice message="子專案版本已變更。" retry={reload} retryLabel="重讀清單" /> :
        <ReadFeedback resource={resource} label="子專案需求" />}
      {data && !resource.loading && !resource.failure && <>
        {!preview && state && (state.enabled || (api ? child.status === 'SUSPENDED' : data.bindings.some(row => row.enabled))) && <div className="ag-actions">
          <Button disabled={busy || dirty} onClick={() => {
            const impact = state.enabled ? '所有需求將停止接收新件，保留既有配置。' : '已啟用的需求會重新檢查母案狀態與資源。';
            if (!window.confirm(`${toggleLabel}「${label}」？${impact}`)) return;
            void action.run(async () => {
              try {
                await toggleChild(request, child, state);
                dismiss(`${label} 已${state.enabled ? '暫停' : '恢復'}。`);
              } catch (error) {
                reload();
                throw error;
              }
            });
          }}>{toggleLabel}</Button>
        </div>}
        {!data.bindings.length ? <p>母案目前沒有可繼承的核准需求。</p> : <>
          <p>{preview ? '請核對以下異動。未列出的需求維持原配置。' :
            '需求與必要 Skill 由母案決定。更換發布版本後，請重新勾選要啟用的需求。'}</p>
          {!data.publications.length && <Notice message="沒有可選的當地發布，請先確認資源使用權與發布狀態。" />}
          {data.bindings.map(row => {
            if (preview && !row.proposed) return null;
            const value = row.proposed ?? draft.get(row.requirementId) ?? row;
            const selected = data.publications.find(item => samePin(item, value));
            return <section key={row.requirementId} className="subproject-requirement">
              <h3>{row.name} · 需求 v{row.requirementRevision}</h3>
              <p>必要 Skill　{row.skills.join('、') || '無'}</p>
              <p>目前　{current(row)}</p>
              {row.proposed ? <p>變更為　{selected ? publicationLabel(selected) : row.proposed.publicationId} ·
                {row.proposed.enabled ? '啟用' : '停用'}</p> : <>
                <Field label={row.name + ' 當地發布'}>{control =>
                  <select {...control} disabled={busy} value={selected?.publicationId ?? ''}
                    onChange={event => edit(row, data.publications.find(item => item.publicationId === event.currentTarget.value))}>
                    <option value="" disabled>{row.publicationId ? '請重新選擇版本' : '選擇 Agent'}</option>
                    {data.publications.map(item => <option key={item.publicationId} value={item.publicationId}>
                      {publicationLabel(item)}</option>)}
                  </select>}</Field>
                <div className="ag-actions">
                  <label className="admin-check"><input type="checkbox" checked={!!selected && value.enabled}
                    disabled={busy || !selected} onChange={event => edit(row, selected, event.currentTarget.checked)} />
                    啟用 {row.name}</label>
                  {!draft.has(row.requirementId) && !!row.missing.length && selected &&
                    <Button compact disabled={busy} onClick={() => edit(row, selected, row.enabled)}>重新送審</Button>}
                  {draft.has(row.requirementId) && <Button compact disabled={busy} onClick={() => edit(row)}>還原 {row.name}</Button>}
                </div>
              </>}
              {!!row.missing.length && <Notice message={'缺件或使用限制　' + row.missing.join('、')} />}
            </section>;
          })}
          {preview && <p role="status">{changes.some(change => change.enabled)
            ? '首次核准啟用會開啟子專案。母案或子專案已手動暫停時，仍須另行恢復。'
            : '本次異動的需求將保持停用或停止接收新件。'}</p>}
        </>}
        {stale && <Notice message="原需求或發布版本已失效，請清除草稿後重新選擇。" retryLabel="清除草稿"
          retry={() => setDraft(new Map())} />}
        {changes.length > 100 && <Notice message="一次最多調整 100 項需求。" />}
      </>}
      {action.error && <Notice message={conflict ? '版本或資源已變更。請核對最新狀態並重新預覽。' : action.error} />}
      <div className="ag-actions">
        {preview ? <>
          <Button variant="primary" disabled={busy || !!resource.failure || stale || !canApprove(preview, changes)} onClick={submit}>確認核准</Button>
          <Button disabled={busy} onClick={back}>返回修改</Button>
        </> : <Button data-preview variant="primary" disabled={busy || !!resource.failure || !dirty || stale || changes.length > 100}
          onClick={submit}>預覽異動</Button>}
        <Button disabled={action.busy} onClick={() => dismiss()}>關閉</Button>
      </div>
    </div>
  </dialog>;
}
