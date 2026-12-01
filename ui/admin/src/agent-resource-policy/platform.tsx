import { useCallback, useId, useMemo, useRef, useState } from 'react';
import type { RefObject } from 'react';
import { Button, Notice, StatusBadge } from '@agent-gateway/ui';
import { readResourceVersions } from '../agent-resource-reads';
import type { AgentResource } from '../agent-resources-api';
import type { AdminActor, AdminRequest } from '../api';
import { field, idHint, identifier, isIdentifier, Panel, TextField, useAdminAction, useAdminRead } from '../components';
import type { ProjectOption } from '../enterprise/model';
import { useResourceOperationKey } from '../agent-resource-editor';
import { policyNeedsReload, policyUnavailable, readPolicyProjects, resourcePolicyAPI } from './api';
import type { EmergencyDisable, PolicyDraft, PolicyRules, PublishedPolicy, ResourcePolicyAPI } from './api';
import { PolicyFailure, PolicyReadFeedback, RuleSummary } from './presentation';
import { PolicyDraftForm } from './rule-editor';
import { PolicyHistory, PreflightImpact, ProjectPolicyScope } from './reviews';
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
  const { query } = useRoute();
  const watchDisable = query.get('disable_id') ?? '';
  const [emergency, setEmergency] = useState<EmergencyDisable>();
  const [message, setMessage] = useState('');
  const [historyEpoch, setHistoryEpoch] = useState(0);
  const draftHeading = useRef<HTMLHeadingElement>(null);
  const policy = published.data;
  const fresh = !published.loading && !published.failure && !draft.loading && !draft.failure;

  function reload() {
    published.reload();
    draft.reload();
  }

  function watchEmergency(disableId: string) {
    window.location.hash = agentResourcesHref(undefined, { ...Object.fromEntries(query), resource_id: id, policy: '1', disable_id: disableId });
  }

  if (policyUnavailable(published.failure)) return <p className="ag-hint">目前的 Gateway 尚未提供資源適用政策。</p>;
  return <div className="policy-workspace">
    <PolicyReadFeedback read={published} label="目前政策" />
    {policy && !published.failure ? <>
      <Panel title="適用 Project" heading="h3" actions={<div className="ag-actions">
        {namedManager && draft.data !== undefined && !draft.failure ?
          <Button compact variant="primary" onClick={() => draftHeading.current?.focus()}>前往草稿與發布</Button> : null}
        <Button compact disabled={published.loading || draft.loading} onClick={reload}>重新整理政策</Button>
      </div>}>
        <div className="ag-stack">
          <ProjectPolicyScope settings={policy.settings} projects={projects} revision={policy.revision} />
          {!policy.revision ? <p className="ag-hint">新資源的基準為不開放。尚未遷移的 Project 沿用既有委派設定。</p> : null}
        </div>
      </Panel>
      {manage && !namedManager ? <p className="ag-hint">使用具名平台管理者帳號登入後即可管理政策草稿與緊急封鎖。</p> : null}
      {namedManager ? <>
        <PolicyReadFeedback read={draft} label="政策草稿" />
        {draft.data !== undefined && !draft.failure ? <DraftWorkspace key={draft.data?.draft_version ?? `new-${policy.revision}`}
          request={request} api={api} resource={resource} draft={draft.data} policy={policy} actor={actor!}
          heading={draftHeading} disabled={!fresh || resource.status !== 'active'} projects={projects} reload={reload}
          onPublished={saved => {
            published.replace(saved);
            draft.replace(null);
            setHistoryEpoch(epoch => epoch + 1);
            setMessage(`已發布政策 v${saved.revision}。新送件將使用生效政策。`);
            reload();
          }} onDraftUpdated={(text) => { setMessage(text); draft.reload(); }} /> : null}
      </> : null}
      <PolicyHistory key={historyEpoch} api={api} projects={projects.data ?? []} />
      <Panel title="緊急封鎖" heading="h3"
        actions={namedManager ? <EmergencyDisableAction api={api} name={resource.name} enabled={!published.loading} projects={projects.data ?? []}
          onDisabled={saved => {
            setEmergency(saved);
            watchEmergency(saved.disable_id);
            setMessage('已送出緊急封鎖。各任務的處置狀態由 Gateway 回報。');
            reload();
          }} /> : undefined}>
        <EmergencyProgress key={watchDisable} api={api} lookupId={isIdentifier(watchDisable) ? watchDisable : ''}
          receipt={emergency?.disable_id === watchDisable ? emergency : undefined} projects={projects.data ?? []} onLookup={watchEmergency} />
      </Panel>
    </> : null}
    {message && available ? <p className="admin-success" role="status">{message}</p> : null}
  </div>;
}

function DraftWorkspace({ request, api, resource, draft, policy, actor, heading, disabled, projects, reload, onDraftUpdated, onPublished }: {
  request: AdminRequest; api: ResourcePolicyAPI; resource: AgentResource; draft: PolicyDraft | null; policy: PublishedPolicy;
  actor: AdminActor; heading: RefObject<HTMLHeadingElement | null>; disabled: boolean; projects: ReturnType<typeof useAdminRead<ProjectOption[]>>;
  reload: () => void; onDraftUpdated: (message: string) => void; onPublished: (policy: PublishedPolicy) => void;
}) {
  const [editing, setEditing] = useState(false);
  const action = useAdminAction();
  const key = useResourceOperationKey();
  const versions = useAdminRead(useCallback(signal => readResourceVersions(request, undefined, resource.resource_id, signal),
    [request, resource.resource_id]), undefined, editing);
  const stale = (draft && draft.base_revision !== policy.revision) || policyNeedsReload(action.failure);
  const locked = Boolean(disabled || stale || action.busy);
  const preflight = draft?.preflight?.draft_version === draft?.draft_version && draft?.preflight?.base_revision === draft?.base_revision
    ? draft?.preflight : undefined;
  const review = draft?.review;
  const reviewed = preflight && review?.draft_version === preflight.draft_version &&
    review.base_revision === preflight.base_revision && review.preflight_id === preflight.preflight_id &&
    review.preflight_digest === preflight.preflight_digest;
  const canReview = draft?.state === 'draft' && preflight && !preflight.blockers.length && !reviewed &&
    draft.author && draft.author.id !== actor.id;
  const canPublish = draft?.state === 'approved' && preflight && !preflight.blockers.length && reviewed && review?.decision === 'approved';

  const openEdit = () => {
    action.reset();
    setEditing(true);
    requestAnimationFrame(() => heading.current?.focus());
  };
  const reset = () => {
    action.reset();
    setEditing(false);
    reload();
  };
  return <Panel title="政策草稿與發布" heading="h3" headingRef={heading} actions={!editing ?
    <Button variant={draft ? 'secondary' : 'primary'} compact disabled={locked} onClick={openEdit}>
      {draft ? '編輯草稿' : '建立政策草稿'}
    </Button> : undefined}>
    <div className="ag-stack">
      <PolicyFailure failure={action.failure} reload={stale ? reset : undefined} />
      {draft && draft.base_revision !== policy.revision ? <Notice message="草稿的基準版已更新。請重新載入目前政策與草稿。" retry={reset} /> : null}
      {editing ? <>
        <PolicyReadFeedback read={versions} label="可用資源版本" />
        <PolicyReadFeedback read={projects} label="Project 清單" />
        {versions.data ? <PolicyDraftForm settings={draft?.settings ?? policy.settings} reason={draft?.reason}
          projects={projects.failure ? [] : projects.data ?? []} versions={versions.data} disabled={locked || !!versions.failure}
          onSave={(settings, reason) => void action.run(async () => {
            await api.save(draft ?? { base_revision: policy.revision, draft_version: 0 }, settings, reason);
            setEditing(false);
            onDraftUpdated('已儲存政策草稿。請預檢變更後交由另一位具名管理者覆核。');
          })} onCancel={() => { action.reset(); setEditing(false); }} /> : <Button onClick={() => setEditing(false)}>取消編輯</Button>}
      </> : draft ? <>
        <p className="policy-inline"><strong>草稿 v{draft.draft_version}</strong><span>基準政策 v{draft.base_revision}</span>
          <StatusBadge tone={draft.state === 'approved' ? 'success' : draft.state === 'rejected' ? 'danger' : 'neutral'}>
            {draft.state === 'approved' ? '已核准' : draft.state === 'rejected' ? '已駁回' : '待覆核'}
          </StatusBadge>
          {draft.author ? <span>作者 {draft.author.id}</span> : null}
        </p>
        {review ? <p className="ag-hint">{review.decision === 'approved' ? '核准' : '駁回'} · {review.actor.id}{review.reason ? ` · ${review.reason}` : ''}</p> : null}
        <DraftDiff before={policy.settings} after={draft.settings} projects={projects.data ?? []} />
        {preflight ? <PreflightImpact key={preflight.preflight_id} api={api} preflight={preflight} projects={projects.data ?? []} /> : null}
        {canReview && preflight ? <ReviewForm disabled={locked} onReview={(decision, reason) => void action.run(async () => {
          await api.review(draft, decision, preflight, reason);
          onDraftUpdated(decision === 'approve' ? '已核准這份政策草稿。' : '已駁回這份政策草稿。');
        })} /> : null}
        {preflight && !preflight.blockers.length && draft.state === 'draft' && !canReview ?
          <p className="ag-hint">請由未參與此草稿編輯的具名平台管理者覆核。</p> : null}
        <div className="ag-actions">
          {canPublish && preflight ? <Button variant="primary" disabled={locked} onClick={() => void action.run(async () => {
            onPublished(await api.publish(draft, preflight, key([draft.draft_version, preflight.preflight_digest])));
          })}>發布已核准政策</Button> : null}
          {draft.state !== 'rejected' ? <Button variant={!preflight ? 'primary' : 'secondary'} disabled={locked} onClick={() => void action.run(async () => {
            await api.preflight(draft);
            onDraftUpdated('Gateway 已完成政策預檢。');
          })}>{preflight ? '重新預檢' : '執行預檢'}</Button> : null}
        </div>
      </> : <p className="ag-hint">開啟草稿可設定平台基準、Project 例外與執行要求。</p>}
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
  const names = new Map(projects.map(project => [project.id, project.name]));
  const earlier = new Map(before.project_overrides.map(({ project_id, rule }) => [project_id, rule]));
  const candidate = new Map(after.project_overrides.map(({ project_id, rule }) => [project_id, rule]));
  const changed = [...new Set([...earlier.keys(), ...candidate.keys()])].filter(id => !sameRule(earlier.get(id), candidate.get(id)));
  const clears = after.clear_emergency_disable_ids.filter(id => !before.clear_emergency_disable_ids.includes(id));
  const baseChanged = !sameRule(before.baseline, after.baseline);
  return <section className="ag-stack" aria-label="草稿差異">
    <h4>草稿差異</h4>
    <div className="policy-diff">
      {baseChanged ? <div className="policy-diff-row"><strong>平台基準</strong>
        <PolicyDiffValue title="目前" rule={before.baseline} /><PolicyDiffValue title="草稿" rule={after.baseline} />
      </div> : null}
      {changed.map(id => <div className="policy-diff-row" key={id}>
        <strong>{names.get(id) ?? id} <span className="admin-subline">{!earlier.has(id) ? '新增例外' : !candidate.has(id) ? '移除例外' : '調整例外'}</span></strong>
        <PolicyDiffValue title="目前" rule={earlier.get(id) ?? before.baseline} />
        <PolicyDiffValue title="草稿" rule={candidate.get(id) ?? after.baseline} />
      </div>)}
    </div>
    {clears.length ? <p>將解除 {clears.length} 筆緊急封鎖。</p> : null}
    {!baseChanged && !changed.length && !clears.length ? <p className="ag-hint">規則與目前生效版相同。</p> : null}
  </section>;
}

function PolicyDiffValue({ title, rule }: { title: string; rule: PolicyRules['baseline'] }) {
  return <div><span className="ag-hint">{title}</span><RuleSummary rule={rule} /></div>;
}

function sameRule(before?: PolicyRules['baseline'], after?: PolicyRules['baseline']) {
  const comparable = (rule?: PolicyRules['baseline']) => rule && [rule.state, rule.resource_revision, rule.order ?? 0,
    [...(rule.agent_ids ?? [])].sort(), [...(rule.capabilities ?? [])].sort(), rule.tool_allowlist?.slice().sort(),
    [...(rule.required_host_capabilities ?? [])].sort(), rule.required_steps?.map(step =>
      [step.step_id, step.step_type, step.contract_revision, step.profile_id, step.profile_revision]) ?? []];
  return JSON.stringify(comparable(before)) === JSON.stringify(comparable(after));
}
