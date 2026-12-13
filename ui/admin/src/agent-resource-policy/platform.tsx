import { useCallback, useId, useMemo, useRef, useState } from 'react';
import type { RefObject } from 'react';
import { Button, Notice, StatusBadge } from '@agent-gateway/ui';
import { readResourceVersions } from '../agent-resources/agent-resource-reads';
import type { AgentResource } from '../agent-resources/agent-resources-api';
import type { AdminActor, AdminRequest } from '../api';
import { field, idHint, identifier, isIdentifier, Panel, TextField, useAdminAction, useAdminRead } from '../components';
import type { ProjectOption } from '../enterprise/model';
import { useResourceOperationKey } from '../agent-resources/agent-resource-editor';
import { policyNeedsReload, policyProjectLabels, readPolicyProjects, resourcePolicyAPI } from './api';
import type { EmergencyDisable, PolicyDraft, PolicyRules, PublishedPolicy, ResourcePolicyAPI } from './api';
import { PolicyFailure, PolicyReadFeedback, RuleSummary } from './presentation';
import { PolicyDraftForm } from './rule-editor';
import { PlatformCaseDiff, PolicyHistory, PreflightImpact } from './reviews';
import { PlatformCaseDetails, platformCaseAvailability, platformCaseChanges } from './platform-cases';
import { changedPolicyScope, ProjectPolicyScope } from './scope';
import { EmergencyDisableAction, EmergencyProgress } from './emergency';
import { agentResourcesHref, useRoute } from '../routes';
import './policy.css';

export function PlatformResourcePolicy({ resource, request, actor, manage }: {
  resource: AgentResource; request: AdminRequest; actor?: AdminActor; manage: boolean;
}) {
  const id = resource.resource_id;
  const api = useMemo(() => resourcePolicyAPI(request, id), [request, id]);
  const published = useAdminRead(api.published);
  const namedManager = manage && actor?.kind === 'human' && Boolean(actor.id);
  const available = Boolean(published.data && !published.failure);
  const draft = useAdminRead(api.draft, undefined, namedManager && available);
  const projects = useAdminRead(useCallback(signal => readPolicyProjects(request, signal), [request]), undefined, available);
  const versions = useAdminRead(useCallback(signal => readResourceVersions(request, undefined, id, signal),
    [request, id]), undefined, namedManager && available && resource.status === 'active');
  const { query } = useRoute();
  const watchDisable = query.get('disable_id') ?? '';
  const [emergency, setEmergency] = useState<EmergencyDisable>();
  const [message, setMessage] = useState('');
  const [historyEpoch, setHistoryEpoch] = useState(0);
  const [edits, setEdits] = useState<PolicyRules>();
  const [advanced, setAdvanced] = useState(false);
  const [submitted, setSubmitted] = useState<{ settings: PolicyRules; reason: string }>();
  const [compare, setCompare] = useState(false);
  const draftHeading = useRef<HTMLHeadingElement>(null);
  const advancedHeading = useRef<HTMLHeadingElement>(null);
  const action = useAdminAction();
  const policy = published.data;
  const saved = draft.data;
  const original = saved?.settings ?? policy?.settings;
  const staleDraft = Boolean(saved && saved.base_revision !== policy?.revision);
  const needsReload = staleDraft || policyNeedsReload(action.failure);
  const locked = action.busy || needsReload || published.loading || draft.loading || !!draft.failure || resource.status !== 'active';
  const canEdit = namedManager && saved !== undefined && resource.status === 'active' && Boolean(versions.data && !versions.failure);
  const pending = canEdit && Boolean(edits);

  function reload() {
    action.reset();
    setEdits(undefined);
    if (advanced) setCompare(true);
    published.reload();
    draft.reload();
    versions.reload();
  }

  function save(settings: PolicyRules, reason: string) {
    if (locked || !policy || !canEdit) return;
    void action.run(async () => {
      if (advanced) setSubmitted({ settings, reason });
      const updated = await api.save(saved ?? { base_revision: policy.revision, draft_version: 0 }, settings, reason);
      draft.replace(updated);
      setEdits(undefined);
      setAdvanced(false);
      setMessage('已儲存政策草稿。請執行預檢後交由另一位管理者覆核。');
      requestAnimationFrame(() => draftHeading.current?.focus());
    });
  }

  function openAdvanced() {
    action.reset();
    setSubmitted(undefined);
    setCompare(false);
    setAdvanced(true);
    requestAnimationFrame(() => advancedHeading.current?.focus());
  }

  function watchEmergency(disableId: string) {
    window.location.hash = agentResourcesHref(undefined, { ...Object.fromEntries(query), resource_id: id, policy: '1', disable_id: disableId });
  }

  return <div className="policy-workspace">
    <PolicyReadFeedback read={published} label="目前政策" />
    {policy && original && !published.failure ? <>
      {!saved && !pending && !advanced ? <div className="ag-actions"><Button compact variant="quiet"
        disabled={published.loading || draft.loading} onClick={reload}>重新整理政策</Button></div> : null}
      <ProjectPolicyScope policy={policy} settings={pending ? edits! : original} projects={projects} readOnly={manage && !namedManager}
        edit={canEdit ? {
          original, versions: versions.data!, pending, disabled: locked || advanced || versions.loading, failure: action.failure,
          onChange: settings => {
            action.reset();
            setMessage('');
            const changes = changedPolicyScope(original, settings);
            setEdits(changes.baseline || changes.ids.length ? settings : undefined);
          },
          onSave: reason => {
            if (edits) save({ ...edits, platform_cases: platformCaseAvailability(resource.kind, edits) ? undefined : edits.platform_cases }, reason);
          },
          onCancel: () => { setEdits(undefined); if (!needsReload) action.reset(); },
          onReload: needsReload ? reload : undefined,
          onAdvanced: openAdvanced,
        } : undefined} />
      {pending && edits?.platform_cases?.length && platformCaseAvailability(resource.kind, edits) ?
        <p className="ag-hint" role="status">這次調整移除了所有強制啟用規則。儲存草稿會一併移除平台驗收案例。</p> : null}
      <PublishedPlatformCases resource={resource} policy={policy} />
      {namedManager ? <>
        <PolicyReadFeedback read={draft} label="政策草稿" />
        <PolicyReadFeedback read={versions} label="可用資源版本" />
        {message ? <p className="admin-success" role="status">{message}</p> : null}
        {!pending ? <PolicyFailure failure={action.failure} reload={needsReload ? reload : undefined} /> : null}
        {staleDraft && !action.failure ? <Notice message="草稿的基準版已更新。請重新載入目前政策與草稿。" retry={reload} /> : null}
        {advanced && canEdit && !draft.failure ? <section className="ag-panel ag-panel-body" aria-label="進階設定">
          {compare && !locked && !versions.loading ? <details open>
            <summary>核對伺服器版本（政策 v{policy.revision}{saved ? `、草稿 v${saved.draft_version}` : ''}）</summary>
            <p>下方表單保留你的編輯。請核對最新設定與變更原因後再儲存。</p>
            {saved?.reason && <p>變更原因代碼 · {saved.reason}</p>}
            <pre className="resource-text">{JSON.stringify(original, null, 2)}</pre>
          </details> : null}
          <PolicyDraftForm settings={submitted?.settings ?? original} kind={resource.kind} reason={submitted?.reason ?? saved?.reason} headingRef={advancedHeading}
            projects={projects.failure ? [] : projects.data ?? []} versions={versions.data!} disabled={locked || versions.loading}
            onSave={save} onCancel={() => { if (!needsReload) action.reset(); setAdvanced(false); }} />
        </section> : null}
        {saved && !advanced && !pending ? <DraftWorkspace api={api} draft={saved} policy={policy} actor={actor!} action={action}
          heading={draftHeading} disabled={locked} projects={projects.data ?? []} reload={reload}
          onPublished={saved => {
            published.replace(saved);
            draft.replace(null);
            setHistoryEpoch(epoch => epoch + 1);
            setMessage(`已發布政策 v${saved.revision}。新送件將使用生效政策。`);
          }} onDraftUpdated={(text) => { setMessage(text); draft.reload(); }} /> : null}
      </> : null}
      {policy.revision ? <PolicyHistory key={historyEpoch} api={api} projects={projects.data ?? []} /> : null}
      <div className="policy-emergency-actions">
        {namedManager ? <EmergencyDisableAction api={api} name={resource.name}
          enabled={!published.loading && !action.busy && !pending && !advanced} projects={projects.data ?? []}
          onDisabled={saved => {
            setEmergency(saved);
            watchEmergency(saved.disable_id);
            setMessage('已送出緊急封鎖。各任務的處置狀態由 Gateway 回報。');
            reload();
          }} /> : null}
        <details key={watchDisable} open={isIdentifier(watchDisable) || undefined}>
          <summary>查詢封鎖進度</summary>
          <div className="ag-panel ag-panel-body">
            <EmergencyProgress api={api} lookupId={isIdentifier(watchDisable) ? watchDisable : ''}
              receipt={emergency?.disable_id === watchDisable ? emergency : undefined} projects={projects.data ?? []} onLookup={watchEmergency} />
          </div>
        </details>
      </div>
    </> : null}
  </div>;
}

function PublishedPlatformCases({ resource, policy }: { resource: AgentResource; policy: PublishedPolicy }) {
  const unavailable = platformCaseAvailability(resource.kind, policy.settings);
  if (unavailable) return <p className="ag-hint">{unavailable}</p>;
  const cases = policy.settings.platform_cases ?? [];
  return <Panel title="已發布的平台驗收案例" heading="h3">
    <div className="ag-stack">
      <p className="ag-hint">生效政策 v{policy.revision}</p>
      {cases.length ? <ol className="ag-stack policy-issues">{cases.map(item => <li key={item.case_id}>
        <PlatformCaseDetails item={item} />
      </li>)}</ol> : <p className="ag-hint">這一版尚未設定平台驗收案例。</p>}
    </div>
  </Panel>;
}

function DraftWorkspace({ api, draft, policy, actor, action, heading, disabled, projects, reload, onDraftUpdated, onPublished }: {
  api: ResourcePolicyAPI; draft: PolicyDraft; policy: PublishedPolicy; action: ReturnType<typeof useAdminAction>;
  actor: AdminActor; heading: RefObject<HTMLHeadingElement | null>; disabled: boolean; projects: ProjectOption[];
  reload: () => void; onDraftUpdated: (message: string) => void; onPublished: (policy: PublishedPolicy) => void;
}) {
  const key = useResourceOperationKey();
  const preflight = draft.preflight?.draft_version === draft.draft_version && draft.preflight.base_revision === draft.base_revision
    ? draft.preflight : undefined;
  const review = draft.review;
  const reviewed = preflight && review?.draft_version === preflight.draft_version &&
    review.base_revision === preflight.base_revision && review.preflight_id === preflight.preflight_id &&
    review.preflight_digest === preflight.preflight_digest;
  const canReview = draft?.state === 'draft' && preflight && !preflight.blockers.length && !reviewed &&
    draft.author && draft.author.id !== actor.id;
  const canPublish = draft?.state === 'approved' && preflight && !preflight.blockers.length && reviewed && review?.decision === 'approved';

  return <Panel title="預檢與發布" heading="h3" headingRef={heading}
    actions={<Button variant="quiet" compact disabled={disabled} onClick={reload}>重新整理草稿</Button>}>
    <div className="ag-stack">
      <p className="policy-inline"><strong>草稿 v{draft.draft_version}</strong>
        <StatusBadge tone={draft.state === 'approved' ? 'success' : draft.state === 'rejected' ? 'danger' : 'neutral'}>
          {draft.state === 'approved' ? '已核准' : draft.state === 'rejected' ? '已駁回' : preflight ? '待覆核' : '待預檢'}
        </StatusBadge>
        {draft.author ? <span>作者 {draft.author.id}</span> : null}
        {review ? <span>覆核者 {review.actor.id}</span> : null}
      </p>
      {review?.reason ? <p className="ag-hint">覆核原因 · {review.reason}</p> : null}
      <DraftDiff before={policy.settings} after={draft.settings} projects={projects} />
      {preflight ? <PreflightImpact key={preflight.preflight_id} api={api} preflight={preflight} projects={projects} /> : null}
      {canReview && preflight ? <ReviewForm disabled={disabled} onReview={(decision, reason) => void action.run(async () => {
        await api.review(draft, decision, preflight, reason);
        onDraftUpdated(decision === 'approve' ? '已核准這份政策草稿。' : '已駁回這份政策草稿。');
      })} /> : null}
      {preflight && !preflight.blockers.length && draft.state === 'draft' && !canReview ?
        <p className="ag-hint">請由未參與此草稿編輯的具名平台管理者覆核。</p> : null}
      <div className="ag-actions">
        {canPublish && preflight ? <Button variant="primary" disabled={disabled} onClick={() => void action.run(async () => {
          onPublished(await api.publish(draft, preflight, key([draft.draft_version, preflight.preflight_digest])));
        })}>發布已核准政策</Button> : null}
        {draft.state !== 'rejected' ? <Button variant={!preflight ? 'primary' : 'secondary'} disabled={disabled} onClick={() => void action.run(async () => {
          await api.preflight(draft);
          onDraftUpdated('Gateway 已完成政策預檢。');
        })}>{preflight ? '重新預檢' : '執行預檢'}</Button> : null}
      </div>
    </div>
  </Panel>;
}

function ReviewForm({ disabled, onReview }: {
  disabled: boolean; onReview: (decision: 'approve' | 'reject', reason: string) => void;
}) {
  const id = useId();
  return <form className="ag-stack policy-review-form" method="post" aria-labelledby={id} onSubmit={event => {
    event.preventDefault();
    const submitter = (event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null;
    const reason = field(new FormData(event.currentTarget), 'reason');
    if (!disabled && isIdentifier(reason) && (submitter?.value === 'approve' || submitter?.value === 'reject')) {
      onReview(submitter.value, reason);
    }
  }}>
    <h4 id={id}>覆核這份預檢</h4>
    <TextField label="覆核原因代碼" name="reason" hint={idHint} required {...identifier} disabled={disabled} />
    <div className="ag-actions">
      <Button type="submit" value="approve" variant="primary" disabled={disabled}>核准政策草稿</Button>
      <Button type="submit" value="reject" variant="danger-outline" disabled={disabled}>駁回政策草稿</Button>
    </div>
  </form>;
}

function DraftDiff({ before, after, projects }: { before: PolicyRules; after: PolicyRules; projects: ProjectOption[] }) {
  const names = policyProjectLabels(projects);
  const { earlier, candidate, ids: changed, baseline: baseChanged } = changedPolicyScope(before, after);
  const cases = platformCaseChanges(before, after);
  const clears = after.clear_emergency_disable_ids.filter(id => !before.clear_emergency_disable_ids.includes(id));
  return <section className="ag-stack" aria-label="草稿差異">
    <h4>草稿差異</h4>
    <div className="policy-diff">
      {baseChanged ? <div className="policy-diff-row"><strong>平台基準</strong>
        <PolicyDiffValue title="目前" rule={before.baseline} /><PolicyDiffValue title="草稿" rule={after.baseline} />
      </div> : null}
      {changed.map(id => <div className="policy-diff-row" key={id}>
        <strong>{names.get(id) ?? id} <span className="admin-subline">{!earlier.has(id) ? '新增例外' : !candidate.has(id) ? '移除例外' : '調整例外'}</span></strong>
        <PolicyDiffValue title="目前" rule={earlier.get(id)?.rule ?? before.baseline} />
        <PolicyDiffValue title="草稿" rule={candidate.get(id)?.rule ?? after.baseline} />
      </div>)}
    </div>
    {cases.length ? <PlatformCaseDiff changes={cases} /> : null}
    {clears.length ? <p>將解除 {clears.length} 筆緊急封鎖。</p> : null}
    {!baseChanged && !changed.length && !clears.length && !cases.length ? <p className="ag-hint">設定與目前生效版相同。</p> : null}
  </section>;
}

function PolicyDiffValue({ title, rule }: { title: string; rule: PolicyRules['baseline'] }) {
  return <div><span className="ag-hint">{title}</span><RuleSummary rule={rule} /></div>;
}
