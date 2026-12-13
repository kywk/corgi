import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Button, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminActor, AdminScope } from '../api';
import { DateTime, field, Panel, useAdminAction, useAdminRead } from '../components';
import { ResourceActor, ResourceContent, ResourceFailure, ResourceReadFeedback, ReviewRecord } from './agent-resource-content';
import type { ResourceRead } from './agent-resource-content';
import { ResourceEditor, ResourceReasonField, useResourceOperationKey } from './agent-resource-editor';
import { ResourceDraftAttachments } from './agent-resource-package-attachments';
import { resourceFieldLabel, resourceNeedsReload, resourceProblemText, resourceSettingField } from './agent-resources-api';
import type { AgentResource, AgentResourcesAPI, ResourceDraft, ResourceSettings, ResourceVersion } from './agent-resources-api';
import { RudyReleaseEvidence } from '../rudy/rudy-resource-evidence';
import { platformEvidenceHref, platformCaseProblem } from './platform-case-links';
import { isPlatformCaseProblem, platformCaseAt } from './platform-case-problems';

interface DraftEditor {
  settings: ResourceSettings;
  base: number;
  expected: number;
  field?: string;
}

const draftState = { draft: '草稿', approved: '已核准', rejected: '已駁回' } as const;

export function ResourceLifecycle({ api, resource, scope, draftRead, governance, actor, reviewExclusions, fresh, reload, updated, archived, published, announce, sandboxHref }: {
  api: AgentResourcesAPI;
  resource: AgentResource;
  scope?: Required<AdminScope>;
  draftRead: ResourceRead<ResourceDraft | null>;
  governance: boolean | undefined;
  actor?: AdminActor;
  reviewExclusions: Map<string, number>;
  fresh: boolean;
  reload: () => void;
  updated: () => void;
  archived: (resource: AgentResource) => void;
  published: (version: ResourceVersion, origin: string) => void;
  announce: (message: string) => void;
  sandboxHref?: (run?: string) => string;
}) {
  const id = resource.resource_id;
  const draft = draftRead.data ?? undefined;
  const baseRevision = draft?.base_revision ?? resource.latest_revision;
  const base = useAdminRead(useCallback(signal => api.version(id, baseRevision, signal), [api, id, baseRevision]),
    undefined, baseRevision > 0 && (Boolean(draft) || draftRead.data === null && resource.status === 'active'));
  const [editor, setEditor] = useState<DraftEditor>();
  const [archiving, setArchiving] = useState(false);
  const focusAfterEdit = useRef<HTMLHeadingElement>(null);
  const attachmentHeading = useRef<HTMLHeadingElement>(null);
  const archiveButtonId = useId();
  const editButtonId = useId();
  const { busy, failure, reset, run } = useAdminAction();
  const publishKey = useResourceOperationKey();
  const active = resource.status === 'active';
  const named = actor?.kind === 'human' && Boolean(actor.id);
  const ready = fresh && !draftRead.loading && !draftRead.failure;
  const manifest = draft?.settings.package;
  const reviewRequired = Boolean(draft?.review_required || manifest || governance);
  const evidenceRequired = draft?.rudy_evidence_required;
  const editsPackage = draft ? Boolean(manifest) : Boolean(base.data?.settings?.package);
  const canEdit = active && ready && (editsPackage || evidenceRequired ? named : governance !== undefined && (!governance || named));
  const authorNamed = draft?.author.kind === 'human' && Boolean(draft.author.id);
  const author = named && authorNamed && draft?.author.id === actor?.id;
  const preflight = draft?.preflight;
  const currentPreflight = draft && preflight && preflight.draft_version === draft.draft_version &&
    preflight.base_revision === draft.base_revision && preflight.review_required === reviewRequired &&
    (!evidenceRequired || preflight.rudy_evidence || preflight.blockers.some(problem => problem.code === 'rudy_plan_required')) ? preflight : undefined;
  const blockers = currentPreflight?.blockers ?? [];
  const platformSuites = currentPreflight?.platform_cases ?? [];
  const platformFailure = platformCaseProblem(failure);
  const otherBlockers = blockers.filter(problem => problem.code !== 'rudy_evidence_required' || !currentPreflight?.rudy_evidence);
  const review = draft?.review;
  const approved = Boolean(draft?.state === 'approved' && currentPreflight && review?.decision === 'approved' &&
    review.draft_version === draft.draft_version && review.preflight_id === currentPreflight.preflight_id);
  const canCheck = canEdit && Boolean(draft && draft.state !== 'rejected' && (!reviewRequired || authorNamed));
  const pendingReview = Boolean(reviewRequired && currentPreflight && !blockers.length && draft?.state === 'draft');
  const canReview = canCheck && pendingReview && !author && reviewExclusions.get(id) !== baseRevision;
  const publisher = author || named && actor?.id === review?.actor.id;
  const canPublish = canCheck && !blockers.length && (!(preflight || evidenceRequired) || currentPreflight) &&
    (!reviewRequired || approved && publisher);
  const mustReload = resourceNeedsReload(failure);
  const showAttachments = canCheck && Boolean(manifest) && currentPreflight?.blockers.length !== 0;

  function closeEditor() {
    setEditor(undefined);
    requestAnimationFrame(() => (document.getElementById(editButtonId) ?? focusAfterEdit.current)?.focus());
  }

  function openEditor(field?: string) {
    const settings = draft?.settings ?? base.data?.settings;
    if (!settings && baseRevision > 0) return;
    reset();
    setEditor({
      settings: settings ?? {
        slug: resource.slug, name: resource.name, description: resource.description,
        content_format: 'text/plain', text_body: '', required_tools: [],
      },
      expected: draft?.draft_version ?? 0,
      base: baseRevision,
      field,
    });
  }

  function check(candidate: ResourceDraft) {
    void run(async () => {
      const checked = await api.preflight(id, candidate.draft_version);
      const unchanged = candidate.preflight?.preflight_id === checked.preflight_id && candidate.draft_version === checked.draft_version;
      draftRead.replace({
        ...candidate,
        draft_version: checked.draft_version,
        review_required: checked.review_required,
        state: unchanged ? candidate.state : 'draft',
        preflight: checked,
        review: unchanged ? candidate.review : undefined,
      });
      announce(checked.blockers.length ? '預檢有阻擋項目。請確認草稿中的預檢結果。' : '預檢已通過。');
    });
  }

  function decide(candidate: ResourceDraft, preflightId: string, decision: 'approve' | 'reject') {
    void run(async () => {
      try {
        const record = await api.review(id, decision, candidate.draft_version, preflightId);
        draftRead.replace({ ...candidate, state: record.decision, review: record });
        focusAfterEdit.current?.focus();
        announce(record.decision === 'approved' ? '草稿已核准。' : '草稿已駁回。修改並儲存後可重新預檢。');
      } catch (error) {
        if (error instanceof AdminError && error.status === 403 && error.code === 'forbidden') {
          // The Gateway checks editors from other sessions; the draft only names its author.
          reviewExclusions.set(id, candidate.base_revision);
        }
        throw error;
      }
    });
  }

  function publish(candidate: ResourceDraft) {
    const origin = window.location.hash;
    void run(async () => {
      const preflightID = currentPreflight?.preflight_id;
      const version = await api.publish(id, candidate.draft_version, publishKey([candidate.draft_version, preflightID]), preflightID);
      api.packages.clearFiles(id);
      draftRead.replace(null);
      published(version, origin);
    });
  }

  const empty = draftRead.data === null && !draftRead.loading && !draftRead.failure && !editor && !failure;
  const editAction = !archiving && canEdit && (draft || draftRead.data === null) ?
    <Button id={editButtonId} variant={draft ? 'secondary' : 'primary'}
      disabled={busy || mustReload || !draft && baseRevision > 0 && !base.data?.settings} onClick={() => openEditor()}>
      {draft ? '編輯草稿' : '建立下一版草稿'}
    </Button> : null;
  const archiveAction = <Button id={archiveButtonId} variant="danger-outline" disabled={!fresh || busy}
    onClick={() => setArchiving(true)}>封存資源</Button>;

  return <>
    {empty && active && !archiving ? <div className="ag-actions">
      {editAction}{archiveAction}
      {editsPackage && !named ? <p className="ag-hint">請使用具名企業帳號編輯、上傳或發布套件草稿。</p> : null}
    </div> : null}
    {!empty ? <Panel heading="h3" title="草稿" headingRef={focusAfterEdit}>
      <div className="ag-stack">
        <ResourceReadFeedback read={draftRead} label="資源草稿" />
        {draft ? <>
          <dl className="resource-facts">
            <div><dt>草稿版本</dt><dd>{draft.draft_version}{' '}
              <StatusBadge tone={draft.state === 'rejected' ? 'danger' : draft.state === 'approved' ? 'success' : 'neutral'}>
                {draftState[draft.state]}
              </StatusBadge></dd></div>
            <div><dt>基準版本</dt><dd>{draft.base_revision ? 'v' + draft.base_revision : '尚未發布'}</dd></div>
            <div><dt>草稿作者</dt><dd><ResourceActor actor={draft.author} /></dd></div>
            <div><dt>更新時間</dt><dd><DateTime value={draft.updated_at} /></dd></div>
            <div><dt>變更原因</dt><dd><code>{draft.change_reason_code}</code></dd></div>
            {reviewRequired ? <div><dt>發布覆核</dt><dd>須由另一位具名管理者核准</dd></div> : null}
            {review ? <ReviewRecord review={review} /> : null}
          </dl>
          {!editor ? <>
            <h4>{base.data?.settings ? '草稿差異' : '草稿設定'}</h4>
            <ResourceReadFeedback read={base} label="基準版本" />
            <ResourceContent settings={draft.settings} base={base.data?.settings} baseLabel={'目前 v' + baseRevision} nextLabel="草稿" />
          </> : null}
        </> : null}

        {editor ? <ResourceEditor settings={editor.settings} kind={resource.kind} initialField={editor.field}
          title={editor.expected ? '編輯草稿' : '建立下一版草稿'} locked={!canEdit}
          onCancel={closeEditor} onReload={() => { closeEditor(); reload(); }}
          onSave={async edit => {
            const saved = await api.save(id, editor.base, editor.expected, edit);
            if (named) reviewExclusions.set(id, saved.base_revision);
            draftRead.replace(saved);
            if (!saved.base_revision) updated();
            closeEditor();
            announce('已儲存草稿版本 ' + saved.draft_version + '。');
          }} /> : null}

        {!editor && active ? <>
          {showAttachments && draft && manifest ? <ResourceDraftAttachments key={draft.draft_version} packages={api.packages}
            manifest={manifest} id={id} draftVersion={draft.draft_version} locked={archiving || mustReload}
            busy={busy} run={run} announce={announce} headingRef={attachmentHeading} /> : null}
          {editsPackage && !named ? <p className="ag-hint">請使用具名企業帳號編輯、上傳或發布套件草稿。</p> : null}
          {reviewRequired && named && draft && !authorNamed ? <p className="ag-hint">請先以具名身分儲存草稿，再執行預檢。</p> : null}
          {draft?.state === 'rejected' ? <p className="ag-hint">請修改並儲存草稿，再重新預檢。</p> : null}
          {preflight && !currentPreflight ? <p className="ag-hint">預檢已過期，請重新預檢目前草稿。</p> : null}
          {evidenceRequired && sandboxHref ? <p><a href={sandboxHref()}>查看必要案例與版本比較</a></p> : null}
          {currentPreflight ? <div className="resource-preflight ag-stack">
            <p><strong>{blockers.length ? '預檢有阻擋項目' : '預檢已通過'}</strong> · <DateTime value={currentPreflight.at} /></p>
            {otherBlockers.length ? <ul>
              {otherBlockers.map((problem, index) => {
                const name = resourceSettingField(problem.field);
                const needsUpload = problem.code === 'resource_attachment_missing';
                const attachmentIndex = needsUpload ? problem.field?.match(/^\/settings\/package\/attachments\/(\d+)(?:\/|$)/)?.[1] : undefined;
                const path = attachmentIndex === undefined ? undefined : manifest?.attachments[Number(attachmentIndex)]?.path;
                const match = platformCaseAt(platformSuites, problem.field);
                return <li key={index}>{path ? <><code className="resource-preserve">{path}</code>{' · '}</> : null}{resourceProblemText(problem, platformSuites)}
                  {scope && isPlatformCaseProblem(problem.code) ? <> <a href={platformEvidenceHref(scope, id, { match, field: problem.field })}>
                    {match ? `前往試跑「${match.item.title}」` : '前往平台驗收案例試跑'}
                  </a></> : null}
                  {!needsUpload && canEdit && !busy && !archiving && name ? <Button compact variant="quiet" onClick={() => openEditor(name)}>
                    編輯{resourceFieldLabel(name)}
                  </Button> : null}
                </li>;
              })}
            </ul> : null}
            {currentPreflight.rudy_evidence ? <RudyReleaseEvidence evidence={currentPreflight.rudy_evidence} href={sandboxHref} /> : null}
            {showAttachments && blockers.some(problem => problem.code === 'resource_attachment_missing') ? <div className="ag-actions">
              <Button compact variant="quiet" onClick={() => attachmentHeading.current?.focus()}>前往草稿附件</Button>
            </div> : null}
          </div> : null}
          {pendingReview && !canReview ? <p className="ag-hint">等待另一位具名管理者覆核。</p> : null}
          {reviewRequired && approved && !publisher ? <p className="ag-hint">草稿已核准，請由作者或核准這版的管理者發布。</p> : null}
          <ResourceFailure failure={failure} retry={mustReload ? () => { reset(); reload(); } : undefined} retryLabel="重新載入資源" />
          {scope && platformFailure ? <p><a href={platformEvidenceHref(scope, id, { field: platformFailure.field })}>前往平台驗收案例試跑</a></p> : null}
          {draft && (canCheck || canReview || canPublish) && !archiving ? <div className="ag-actions">
            {canPublish ? <Button variant="primary" disabled={busy || mustReload} onClick={() => publish(draft)}>
              {evidenceRequired ? '確認發布' : '發布'} v{resource.latest_revision + 1}
            </Button> : null}
            {canReview && currentPreflight ? <>
              <Button variant="primary" disabled={busy || mustReload} onClick={() => decide(draft, currentPreflight.preflight_id, 'approve')}>核准草稿</Button>
              <Button variant="danger-outline" disabled={busy || mustReload} onClick={() => decide(draft, currentPreflight.preflight_id, 'reject')}>駁回草稿</Button>
            </> : null}
            {canCheck ? <Button variant={canPublish || canReview ? 'secondary' : 'primary'} disabled={busy || mustReload}
              onClick={() => check(draft)}>{preflight ? '重新預檢' : '執行預檢'}</Button> : null}
          </div> : null}
          {busy ? <p className="ag-hint" role="status">正在送出操作…</p> : null}
          {editAction ? <div className="ag-actions">{editAction}</div> : null}
        </> : null}
      </div>
    </Panel> : null}
    {active && !editor && (archiving || !empty) ? <div className="resource-archive">
      {archiving ? <ArchiveForm api={api} resource={resource} onCancel={() => {
        setArchiving(false);
        requestAnimationFrame(() => document.getElementById(archiveButtonId)?.focus());
      }} reload={() => { setArchiving(false); reload(); }} onArchived={saved => {
        api.packages.clearFiles(id);
        setArchiving(false);
        focusAfterEdit.current?.focus();
        archived(saved);
      }} /> : archiveAction}
    </div> : null}
  </>;
}

function ArchiveForm({ api, resource, onCancel, reload, onArchived }: {
  api: AgentResourcesAPI; resource: AgentResource; onCancel: () => void; reload: () => void;
  onArchived: (resource: AgentResource) => void;
}) {
  const title = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  const { busy, failure, run } = useAdminAction();
  const operationKey = useResourceOperationKey();
  const needsReload = resourceNeedsReload(failure);
  return <form method="post" className="admin-confirm ag-stack" aria-labelledby={title} onSubmit={event => {
    event.preventDefault();
    if (needsReload) return;
    const reason = field(new FormData(event.currentTarget), 'change_reason_code');
    void run(async () => onArchived(await api.archive(resource.resource_id, reason, operationKey(reason))));
  }}>
    <h3 id={title} ref={heading} tabIndex={-1}>封存「{resource.name}」</h3>
    <p>封存後將停止編輯、發布及新增引用。既有固定版本的引用可繼續使用。</p>
    <ResourceFailure failure={failure} retry={needsReload ? reload : undefined} retryLabel="重新載入資源" />
    <fieldset className="admin-fields ag-stack" disabled={busy} aria-labelledby={title}>
      <ResourceReasonField />
      <div className="ag-actions">
        <Button variant="danger-outline" type="submit" disabled={needsReload}>{busy ? '封存中…' : '確認封存'}</Button>
        <Button onClick={onCancel}>取消</Button>
      </div>
    </fieldset>
  </form>;
}
