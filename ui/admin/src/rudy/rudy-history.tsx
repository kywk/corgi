import { useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Button, Notice } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest } from '../api';
import { DateTime, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { RudyEvidenceView, RudyHandoffShare } from './rudy-handoff';
import { rudyHistoryAPI } from './rudy-history-api';
import type { RudyEvidenceRef } from './rudy-history-api';
import './rudy-history.css';

type HistoryAPI = ReturnType<typeof rudyHistoryAPI>;

export function RudyHistory({ request, workspace, project, conversationID, onConversationChange }: {
  request: AdminRequest; workspace: string; project?: string; conversationID?: string; onConversationChange: (id?: string) => void;
}) {
  const api = useMemo(() => rudyHistoryAPI(request, workspace, project), [request, workspace, project]);
  const heading = useRef<HTMLHeadingElement>(null);
  const title = useId();
  const [message, setMessage] = useState('');
  useLayoutEffect(() => { if (!conversationID) heading.current?.focus(); }, [conversationID]);

  return <section className="rudy-session-history" aria-labelledby={title}>
    <h3 id={title} tabIndex={-1} ref={heading}>私人歷程</h3>
    <p className="rudy-announcement" role="status">{message}</p>
    {conversationID ? <ConversationDetail key={conversationID} api={api} workspace={workspace} project={project} id={conversationID}
      onBack={() => onConversationChange()} onDelete={() => { setMessage('已刪除私人對話。'); onConversationChange(); }} /> :
      <ConversationList api={api} project={project} select={id => { setMessage(''); onConversationChange(id); }} />}
  </section>;
}

function ConversationList({ api, project, select }: { api: HistoryAPI; project?: string; select: (id: string) => void }) {
  const [pages, setPages] = useState<string[]>([]);
  const read = useCallback((signal: AbortSignal) => api.list(pages.at(-1), signal), [api, pages]);
  const list = useAdminRead(read);
  const create = useAdminAction();
  return <>
    <div className="ag-actions"><Button disabled={create.busy} onClick={() => {
      void create.run(async () => select((await api.create()).conversation_id));
    }}>{create.busy ? '建立中…' : '新增私人對話'}</Button></div>
    {create.error ? <Notice message={create.error} /> : null}
    <ReadFeedback resource={list} label="私人歷程" />
    {list.data?.conversations.length ? <ul className="rudy-conversations">
      {list.data.conversations.map(item => <li key={item.conversation_id}>
        <Button className="rudy-conversation" variant="quiet" onClick={() => select(item.conversation_id)}>
          <strong>{item.has_evidence ? '附工作證據的對話' : 'Rudy 對話'}</strong>
          <span>更新於 <DateTime value={item.updated_at} /></span>
        </Button>
      </li>)}
    </ul> : list.data ? <p className="ag-hint">這個 {project ? 'Project' : 'Workspace'} 目前沒有私人對話。</p> : null}
    {pages.length || list.data?.next_before ? <div className="ag-actions">
      {pages.length ? <Button disabled={list.loading} onClick={() => setPages(value => value.slice(0, -1))}>上一頁</Button> : null}
      {list.data?.next_before ? <Button disabled={list.loading} onClick={() => {
        const cursor = list.data?.next_before;
        if (cursor) setPages(value => [...value, cursor]);
      }}>下一頁</Button> : null}
    </div> : null}
  </>;
}

function ConversationDetail({ api, workspace, project, id, onBack, onDelete }: {
  api: HistoryAPI; workspace: string; project?: string; id: string; onBack: () => void; onDelete: () => void;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const read = useCallback((signal: AbortSignal) => api.get(id, signal), [api, id]);
  const detail = useAdminRead(read);
  useLayoutEffect(() => { heading.current?.focus(); }, []);

  return <>
    <div className="ag-actions"><Button onClick={onBack}>返回私人歷程</Button></div>
    <h4 ref={heading} tabIndex={-1}>私人對話</h4>
    <ReadFeedback resource={detail} label="私人對話" />
    {detail.data && !detail.failure ? <>
      <p className="ag-hint">建立於 <DateTime value={detail.data.created_at} /></p>
      {detail.data.exchanges.length ? <ol className="rudy-exchanges">
        {detail.data.exchanges.map(exchange => <li key={exchange.work_id}>
          <dl>
            <dt>你的提問</dt><dd>{exchange.question}</dd>
            <dt>Rudy 回答</dt><dd>{exchange.answer}</dd>
          </dl>
          <small><DateTime value={exchange.created_at} /> · <code>{exchange.work_id}</code></small>
        </li>)}
      </ol> : <p className="ag-hint">這筆對話目前沒有問答。</p>}
      {detail.data.has_evidence ? <ConversationEvidence api={api} workspace={workspace} project={project} id={id} /> : null}
      <DeleteRudyConversation remove={() => api.remove(id)} onDelete={onDelete} />
    </> : null}
  </>;
}

function ConversationEvidence({ api, workspace, project, id }: { api: HistoryAPI; workspace: string; project?: string; id: string }) {
  const read = useCallback((signal: AbortSignal) => api.evidence(id, signal), [api, id]);
  const evidence = useAdminRead(read, 5000);
  const denied = evidence.failure instanceof AdminError && [403, 404].includes(evidence.failure.status);
  return <>
    {denied ? <Notice message="目前無法取得這筆工作證據。請確認存取權。" retry={evidence.reload} /> :
      <ReadFeedback resource={evidence} label="工作證據" />}
    {evidence.data && !evidence.failure ? <>
      <details className="rudy-conversation-evidence">
        <summary>工作證據</summary>
        <RudyEvidenceView summary={evidence.data} workspace={workspace} showLink />
      </details>
      <RudyHandoffShare api={api} workspace={workspace} project={project} conversationID={id} />
    </> : null}
  </>;
}

function DeleteRudyConversation({ remove, onDelete }: { remove: () => Promise<void>; onDelete: () => void }) {
  const title = useId();
  const description = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const deletion = useAdminAction();
  return <>
    <div className="ag-actions"><Button variant="danger-outline" disabled={deletion.busy} onClick={() => {
      deletion.reset();
      dialog.current?.showModal();
    }}>刪除私人對話</Button></div>
    <dialog className="ag-ui rudy-delete-dialog" aria-labelledby={title} aria-describedby={description} ref={dialog}>
      <h1 id={title}>刪除私人對話？</h1>
      <p id={description}>這筆對話的問答將永久刪除。已交接的工作證據與正式稽核仍可依權限查閱。</p>
      {deletion.error ? <Notice message={deletion.error} /> : null}
      <div className="ag-actions">
        <Button autoFocus disabled={deletion.busy} onClick={() => dialog.current?.close()}>保留對話</Button>
        <Button variant="danger-outline" disabled={deletion.busy} onClick={() => {
          void deletion.run(async () => { await remove(); dialog.current?.close(); onDelete(); });
        }}>{deletion.busy ? '刪除中…' : '確認刪除'}</Button>
      </div>
    </dialog>
  </>;
}

export function SaveRudyEvidence({ request, workspace, project, evidence, onSaved }: {
  request: AdminRequest; workspace: string; project?: string; evidence: RudyEvidenceRef; onSaved: (conversationID: string) => void;
}) {
  const saving = useAdminAction();
  return <>
    <div className="ag-actions"><Button disabled={saving.busy} onClick={() => {
      void saving.run(async () => {
        const conversation = await rudyHistoryAPI(request, workspace, project).create(evidence);
        onSaved(conversation.conversation_id);
      });
    }}>{saving.busy ? '儲存中…' : '儲存到私人歷程'}</Button></div>
    {saving.error ? <Notice message={saving.error} /> : null}
  </>;
}
