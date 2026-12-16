import { useCallback, useEffect, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError } from '../api';
import { ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { approved, failedItems, mergeResults, type Item, type Plan } from './subproject-batch';
import { SubprojectDialog } from './subproject-dialog';
import { current, publicationLabel } from './subproject-editor';
import { samePin, type Proposal } from './subproject-bindings';
import type { Subproject } from './subproject-policy';

export type BatchActions = {
  send: (items: Item[], batchId?: string, signal?: AbortSignal) => Promise<Plan>;
  latest: () => Promise<Subproject[]>;
};
type Draft = Map<string, Map<string, Proposal>>;
const inaccessible = (code?: string) => code === 'project_inaccessible' || code === 'forbidden';

export function BatchDialog({ api, workspace, rows, actor, close, onAccessLost, hide }: {
  api: BatchActions; workspace: string; rows: Subproject[]; actor: string; close: () => void; onAccessLost: () => void;
  hide: (ids: string[]) => void;
}) {
  const [selection] = useState(() => rows.map(child => ({
    projectId: child.id, revision: child.revision, bindings: [], activate: false,
  })));
  const initial = useAdminRead(useCallback(signal => api.send(selection, undefined, signal), [api, selection]));
  const [draft, setDraft] = useState<Draft>(new Map());
  const [activate, setActivate] = useState(false);
  const [preview, setPreview] = useState<Plan>();
  const [receipt, setReceipt] = useState<Plan>();
  const [refreshed, setRefreshed] = useState<Subproject[]>();
  const latestRows = refreshed ?? rows;
  const [completed, setCompleted] = useState(0);
  const action = useAdminAction();
  const denied = useAccessRecovery(initial.failure ?? action.failure, onAccessLost);
  const plan = receipt ?? preview ?? initial.data;
  useEffect(() => {
    const ids = plan?.results.filter(row => inaccessible(row.error?.code)).map(row => row.projectId);
    if (!ids?.length) return;
    hide(ids);
    // Drop stale publications, drafts and display data as soon as a row loses access.
    setDraft(previous => new Map([...previous].filter(([id]) => !ids.includes(id))));
    setRefreshed(previous => previous?.filter(row => !ids.includes(row.id)));
    if (initial.data?.results.some(row => row.result && ids.includes(row.projectId))) {
      initial.replace({ ...initial.data, results: initial.data.results.filter(row => !ids.includes(row.projectId)) });
    }
  }, [plan, hide]);
  if (denied) return null;
  const editing = !receipt && !preview;
  const busy = action.busy;
  const ready = preview ? approved(preview, initial.data) : [];
  const successful = receipt?.results.filter(row => row.result).length ?? 0;
  const failed = receipt ? receipt.results.length - successful : 0;
  const items = initial.data?.items.flatMap(item => {
    const bindings = [...(draft.get(item.projectId)?.values() ?? [])].map(change =>
      ({ ...change, enabled: activate && change.enabled }));
    return bindings.length ? [{ ...item, bindings, activate }] : [];
  }) ?? [];
  const changed = items.length > 0;
  const title = editing ? '批次配置' : receipt ? '批次結果' : '核對批次配置';

  function submit() {
    void action.run(async () => {
      if (receipt || (preview && !ready.length)) {
        const latest = await api.latest();
        const retry = failedItems(receipt ?? preview!, latest);
        if (!retry.length) throw new AdminError(409);
        const next = await api.send(retry);
        setRefreshed(latest.filter(row => retry.some(item => item.projectId === row.id)));
        setCompleted(completed + successful);
        setPreview(next);
        setReceipt(undefined);
      } else if (preview) {
        const applied = await api.send(ready, preview.batchId);
        setReceipt(mergeResults(preview, applied));
        setPreview(undefined);
      } else {
        setPreview(await api.send(items));
      }
    });
  }

  return <SubprojectDialog title={title} busy={busy} dirty={!receipt && changed} close={close}>
    <p>{actor} · {workspace} · 跨頁已選 {selection.length} 案</p>
    <ReadFeedback resource={initial} label="各案需求" />
    {editing && <p>使用各案建立者的需求。逐案選擇一或多項需求的當地發布。未選取的需求維持原配置，手動暫停不會解除。</p>}
    {!editing && <p>批次 ID <code>{plan?.batchId}</code></p>}
    {completed > 0 && <p>先前成功 {completed} 案，不會重送。</p>}
    {receipt && <p role="status">本批完成 {receipt.results.length} 案 · 成功 {successful} 案 · 失敗 {failed} 案</p>}
    {plan?.results.map(({ projectId, result, error, index }) => {
      const child = latestRows.find(row => row.id === projectId)!;
      if (!child || inaccessible(error?.code)) return <Notice key={index} message={'第 ' + (index + 1) + ' 案無權存取或不存在。'} />;
      const proposals = draft.get(projectId) ?? new Map<string, Proposal>();
      const item = plan.items[index];
      return <section key={projectId} className="subproject-requirement">
        <h3>{child.externalProjectId} · {child.name} · {child.accessClient} · v{item.revision}</h3>
        {error && <Notice message={'失敗 · ' + error.code + ' · ' + error.message} />}
        {result && (receipt ? <>
          <p>成功 · v{result.revision} · {result.activated ? '已啟用' : '未啟用'}</p>
          {result.auditId && <p>稽核 ID <code>{result.auditId}</code></p>}
        </> : <>
          {!result.bindings.length && <Notice message="沒有可配置的核准需求。" />}
          {!result.publications.length && <Notice message="沒有可用的當地發布，請確認使用權。" />}
          {result.bindings.map(row => {
            if (preview && !row.proposed) return null;
            const change = row.proposed ?? proposals.get(row.requirementId);
            const publication = change && result.publications.find(pub => samePin(pub, change));
            const label = child.externalProjectId + ' ' + row.name;
            return <fieldset key={row.requirementId} className="subproject-requirement" disabled={busy}>
              <legend>{row.name} · 需求 v{row.requirementRevision}</legend>
              <p>必要 Skill　{row.skills.join('、') || '無'} · 目前 {current(row)}</p>
              {preview && change ? <p>變更為　{publication ? publicationLabel(publication) : change.publicationId}
                {' · '}{item.activate && change.enabled ? '啟用' : '停用'}</p> : <>
                <Field label={label + ' 發布版本'}>{control =>
                  <select {...control} value={change?.publicationId ?? ''} onChange={event => {
                    const pub = result.publications.find(entry => entry.publicationId === event.currentTarget.value);
                    const next = new Map(proposals);
                    if (pub) next.set(row.requirementId, { name: row.name, publicationId: pub.publicationId,
                      publicationRevision: pub.publicationRevision, enabled: true });
                    else next.delete(row.requirementId);
                    setDraft(new Map(draft).set(projectId, next));
                  }}>
                    <option value="">維持原配置</option>
                    {result.publications.map(pub => <option key={pub.publicationId} value={pub.publicationId}>{publicationLabel(pub)}</option>)}
                  </select>}</Field>
                {change && activate && <label className="admin-check">
                  <input type="checkbox" checked={change.enabled} onChange={event => {
                    const next = new Map(proposals).set(row.requirementId, { ...change, enabled: event.currentTarget.checked });
                    setDraft(new Map(draft).set(projectId, next));
                  }} />啟用 {label}</label>}
              </>}
              {!!row.missing.length && <Notice message={'缺件或使用限制 · ' + row.missing.join('、')} />}
            </fieldset>;
          })}
          {preview && !ready.some(entry => entry.projectId === projectId) && <Notice message="無法套用，請重新核對需求與發布。" />}
        </>)}
      </section>;
    })}
    {editing && <label className="admin-check"><input type="checkbox" checked={activate} disabled={busy}
      onChange={event => setActivate(event.currentTarget.checked)} />一併啟用</label>}
    {!receipt && <p>{activate ? '依勾選的需求啟用。' : '所選配給將儲存為停用。'}</p>}
    {busy && <p role="status">{preview && ready.length ? '逐案重驗並套用中…' : '正在重新驗證配置…'}</p>}
    {action.error && <Notice message={action.error} />}
    <div className="ag-actions">
      {editing && <>
        <p>已配置 {items.length} / {selection.length} 案，每案請選 1 至 100 項需求。</p>
        <Button variant="primary" disabled={busy || items.length !== selection.length || items.some(item => item.bindings.length > 100)}
          onClick={submit}>預覽批次</Button>
      </>}
      {preview && <>
        <p>將套用 {ready.length} / {preview.items.length} 案，逐案獨立提交。</p>
        <Button variant="primary" disabled={busy || !ready.length} onClick={submit}>確認套用</Button>
        {!ready.length && preview.results.some(row => row.error && !inaccessible(row.error.code)) &&
          <Button disabled={busy} onClick={submit}>僅重試失敗列</Button>}
        {!refreshed && !preview.results.some(row => inaccessible(row.error?.code)) && <Button disabled={busy} onClick={() => { setPreview(undefined); action.reset(); }}>返回修改</Button>}
      </>}
      {!!failed && receipt?.results.some(row => row.error && !inaccessible(row.error.code)) && <Button disabled={busy} onClick={submit}>僅重試失敗列</Button>}
    </div>
  </SubprojectDialog>;
}
