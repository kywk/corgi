import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminScope, AdminSession, KeyEntry } from '../api';
import { DateTime, Panel, ReadFeedback, useAdminAction, useAdminRead } from '../components';
import { useAccessRecovery } from '../enterprise/scoped-client';
import { attestKeyReview, canAttestKeyReview, keyReviewScopes, readKeyReviews, reviewStatuses } from './key-review-api';
import type { KeyReview, ReviewOutcome, ReviewStatus } from './key-review-api';
import './key-reviews.css';

const outcomes = { keep: '保留', revoke: '撤銷' } as const;
type AttestableReview = KeyReview & { workspace_id: string };

export function KeyReviewsPage({ request, session, scope = {}, onAccessLost, embedded = false }: {
  request: AdminRequest; session: AdminSession; scope?: AdminScope; onAccessLost: () => void; embedded?: boolean;
}) {
  const [status, setStatus] = useState<ReviewStatus>('due');
  const [target, setTarget] = useState<AttestableReview>();
  const [message, setMessage] = useState('');
  const statusControl = useRef<HTMLFieldSetElement>(null);
  const statusName = useId();
  const { workspace_id: workspace, project_id: project } = scope;
  const read = useCallback(async (signal: AbortSignal) => {
    const scopes = keyReviewScopes(session, { workspace_id: workspace, project_id: project });
    const lists = await Promise.all(scopes.map(item => readKeyReviews(request, item, status, signal)));
    const rows = new Map<string, { review: KeyReview; workspaceId?: string; canAttest: boolean }>();
    lists.forEach((reviews, index) => {
      const ws = reviews[0]?.workspace_id ?? scopes[index].workspace_id;
      for (const review of reviews) {
        const reviewWorkspace = review.workspace_id ?? ws;
        const reviewScope = { workspace_id: reviewWorkspace };
        const canAttest = Boolean(reviewWorkspace && (rows.get(JSON.stringify([reviewWorkspace, review.id]))?.canAttest || canAttestKeyReview(session, reviewScope)));
        rows.set(JSON.stringify([reviewWorkspace, review.id]), { review, workspaceId: reviewWorkspace, canAttest });
      }
    });
    return [...rows.values()].sort((a, b) => Date.parse(a.review.due_at) - Date.parse(b.review.due_at) ||
      a.review.id.localeCompare(b.review.id));
  }, [request, session, workspace, project, status]);
  const resource = useAdminRead(read);
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  if (denied) return null;

  return <div className="key-reviews">
    {!embedded ? <PageHeader title="Key 定期複核" /> : null}
    <Panel title="複核清單" flush>
      <div className="ag-panel-body">
        <fieldset className="admin-options" ref={statusControl}>
          <legend>複核狀態</legend>
          <div className="key-review-options">
            {Object.entries(reviewStatuses).map(([value, label]) => <label className="admin-check" key={value}>
              <input type="radio" name={statusName} value={value} checked={status === value} onChange={event => {
                setStatus(event.currentTarget.value as ReviewStatus);
                setMessage('');
              }} />
              <span>{label}</span>
            </label>)}
          </div>
        </fieldset>
      </div>
      <div role="status" className={message ? 'key-review-feedback admin-success' : undefined}>{message}</div>
      <ReadFeedback resource={resource} label="複核清單" />
      {resource.data?.length ? <DataTable caption="Key 定期複核清單" className="admin-keys-table">
        <thead><tr><th scope="col">Workspace／譜系</th><th scope="col">到期與狀態</th>
          <th scope="col">{status === 'done' ? '確認紀錄' : '操作'}</th></tr></thead>
        <tbody>{resource.data.map(({ review, workspaceId, canAttest }) => <tr key={JSON.stringify([workspaceId, review.id])} role="row">
          <th scope="row" role="rowheader">
            {workspaceId ? <code className="admin-subline">{workspaceId}</code> : null}
            <span className="admin-subline">譜系 <code>{review.lineage_id}</code></span>
          </th>
          <td role="cell">
            <StatusBadge tone={review.status === 'overdue' ? 'danger' : review.status === 'done' ? 'success' : 'neutral'}>
              {reviewStatuses[review.status]}
            </StatusBadge>
            <dl className="admin-key-dates admin-key-metadata">
              <div><dt>到期時間</dt><dd><DateTime value={review.due_at} utc /></dd></div>
            </dl>
          </td>
          <td role="cell">
            {review.status === 'done' ? <dl className="admin-key-dates admin-key-metadata">
              <div><dt>結果</dt><dd>{review.outcome && outcomes[review.outcome]}</dd></div>
              <div><dt>確認者</dt><dd>{review.attested_by}</dd></div>
              <div><dt>確認時間</dt><dd><DateTime value={review.attested_at} utc /></dd></div>
              <div><dt>備註</dt><dd className="key-review-note">{review.note}</dd></div>
            </dl> : canAttest && workspaceId ? <Button compact aria-label={`確認複核 ${review.lineage_id}`}
              onClick={() => setTarget({ ...review, workspace_id: workspaceId })}>
              確認複核
            </Button> : <span className="ag-hint">—</span>}
          </td>
        </tr>)}</tbody>
      </DataTable> : !resource.loading && !resource.error ? <EmptyState title={`目前沒有「${reviewStatuses[status]}」的複核項目`} heading="h3" /> : null}
    </Panel>
    {target ? <KeyReviewDialog review={target} request={request} onDismiss={() => setTarget(undefined)} onSaved={result => {
      setTarget(undefined);
      statusControl.current?.querySelector<HTMLInputElement>('input:checked')?.focus();
      setMessage(result.outcome === 'keep' ? '已保留譜系並排定下次複核。' : '已撤銷此譜系的有效 Key。');
      resource.reload();
    }} /> : null}
  </div>;
}

function KeyReviewDialog({ review, request, onDismiss, onSaved }: {
  review: AttestableReview; request: AdminRequest; onDismiss: () => void; onSaved: (review: KeyReview) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const note = useRef<HTMLTextAreaElement>(null);
  const detail = useAdminRead(useCallback((signal: AbortSignal) => request<KeyEntry>(
    `/workspaces/${encodeURIComponent(review.workspace_id)}/api-keys/${encodeURIComponent(review.lineage_id)}`, { signal }),
    [request, review.workspace_id, review.lineage_id]));
  const key = detail.data;
  const ready = key && key.lineageId === review.lineage_id && key.workspaceId === review.workspace_id && !detail.loading && !detail.error;
  const title = useId();
  const effect = useId();
  const outcomeName = useId();
  const [outcome, setOutcome] = useState<ReviewOutcome>('keep');
  const [invalidNote, setInvalidNote] = useState(false);
  const { busy, error, run } = useAdminAction();
  useEffect(() => { if (!dialog.current?.open) dialog.current?.showModal(); }, []);

  function dismiss() {
    dialog.current?.close();
    onDismiss();
  }

  return <dialog className="admin-key-dialog" ref={dialog} aria-labelledby={title} aria-describedby={effect}
    onCancel={event => {
      event.preventDefault();
      if (!busy) dismiss();
    }}>
    <form method="post" className="ag-stack" onSubmit={event => {
      event.preventDefault();
      const input = note.current;
      if (!input || !ready) return;
      const value = input.value.trim();
      if (!value) {
        input.setCustomValidity('請填寫複核備註。');
        input.reportValidity();
        return;
      }
      void run(async () => {
        const result = await attestKeyReview(request, { ...review, revision: key.revision }, outcome, value);
        dialog.current?.close();
        onSaved(result);
      });
    }}>
      <h1 id={title}>確認 Key 複核</h1>
      <p><strong>{review.workspace_id}</strong> · 譜系 <code>{review.lineage_id}</code></p>
      <ReadFeedback resource={detail} label="譜系授權" />
      {ready && <p>{key.name} · {key.grants.map(g => g.projectId).join('、')}</p>}
      <fieldset className="admin-options" disabled={busy || !ready}>
        <legend>複核結果</legend>
        <div className="key-review-options">
          {Object.entries(outcomes).map(([value, label]) => <label className="admin-check" key={value}>
            <input type="radio" name={outcomeName} value={value} checked={outcome === value} autoFocus={value === 'keep'}
              onChange={event => setOutcome(event.currentTarget.value as ReviewOutcome)} />
            <span>{label}譜系</span>
          </label>)}
        </div>
      </fieldset>
      <p id={effect}>{outcome === 'revoke' ? '將撤銷整個譜系的有效 Key，且無法恢復。' : '將從確認時間起排定下一次複核。'}</p>
      <Field label="複核備註" required error={invalidNote ? '請填寫複核備註。' : undefined}>{control =>
        <textarea {...control} ref={note} rows={3} readOnly={busy} onInvalid={() => setInvalidNote(true)} onInput={event => {
          event.currentTarget.setCustomValidity('');
          setInvalidNote(false);
        }} />}
      </Field>
      {error ? <Notice message={error} /> : null}
      <div className="ag-actions">
        <Button disabled={busy} onClick={dismiss}>取消</Button>
        <Button type="submit" disabled={busy || !ready} variant={outcome === 'revoke' ? 'danger-outline' : 'primary'}>
          {busy ? '處理中…' : `確認${outcomes[outcome]}`}
        </Button>
      </div>
    </form>
  </dialog>;
}
