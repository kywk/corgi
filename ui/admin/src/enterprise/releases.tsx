import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, DataTable, EmptyState, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError, describeAdminError } from '../api';
import type { CompanyAgent, WorkspaceAgentAssignment } from '../api';
import { CustomizeAgentForm } from '../assignment-form';
import { CompanyAgentForm, CompanyAgentStatus, modelRoutes } from '../company-agents';
import { AdminForm, DateTime, field, idHint, identifier, IdentifierList, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { adminHref, projectHref, scopeQuery, useRoute } from '../routes';
import type { AdminRoute } from '../routes';
import { AgentLifecycle } from './agent-lifecycle';
import type { AgentLifecycleSource } from './agent-lifecycle';
import { auditRoles, hasGrant, managementRoles, platformRoles, releaseReadinessLabel } from './model';
import type {
  EnterpriseResources, Governance, ReleaseDraft, ReleaseEditor, ReleasePreflight, ReleaseTarget, ReleaseVersions, ScopedSession,
} from './model';
import { useAccessRecovery } from './scoped-client';

const draftLabels: Record<ReleaseDraft['state'], string> = {
  draft: '草稿', approved: '已核准', rejected: '已駁回', published: '已發布',
};

function releaseHref(target: ReleaseTarget, draft?: string, revision?: number) {
  const { project_id: project, workspace_id: workspace, agent_id: id } = target;
  return project ? adminHref('projects', { id: project, detail: 'agents', query: { workspace_id: workspace, agent_id: id, draft_id: draft, revision: revision?.toString() } })
    : adminHref('company-agents', { id, query: { draft_id: draft, revision: revision?.toString() } });
}

export function AuditRevision({ governance, target, revision, linked, session, onAccessLost }: {
  governance: Governance; target: ReleaseTarget; revision: number; linked: boolean; session: ScopedSession; onAccessLost: () => void;
}) {
  const { agent_id: agent, project_id: project, workspace_id: workspace } = target;
  const allowed = hasGrant(session.grants, auditRoles, target) && Boolean(agent && Number.isSafeInteger(revision) && revision > 0 &&
    (!project || workspace) && (!linked || project));
  const read = useCallback((signal: AbortSignal) => governance.version({ agent_id: agent, project_id: project, workspace_id: workspace },
    revision, linked, signal), [governance, agent, project, workspace, revision, linked]);
  const result = useAdminRead(read, undefined, allowed);
  const denied = useAccessRecovery(allowed ? result.failure : new AdminError(404), onAccessLost);
  if (denied) return null;
  const version = result.data;
  return <>
    <a href={adminHref('audit', { query: { ...scopeQuery(target), all: project ? undefined : '1', q: agent } })}>返回稽核搜尋</a>
    <PageHeader title={`發布版本 ${revision}`} description={agent} />
    <ReadFeedback resource={result} label="發布版本" />
    {version ? <Panel title="發布紀錄">
      <div className="ag-stack">
        <dl className="enterprise-values">
          <div><dt>發布時間</dt><dd><DateTime value={version.published_at} /></dd></div>
          <div><dt>發布人</dt><dd><code>{version.published_by ?? '未回報'}</code></dd></div>
          <div><dt>變更原因</dt><dd><code>{version.change_reason_code}</code></dd></div>
          {version.review ? <>
            <div><dt>審查人</dt><dd><code>{version.review.actor_id}</code></dd></div>
            <div><dt>審查時間</dt><dd><DateTime value={version.review.at} /></dd></div>
          </> : null}
        </dl>
        {version.preflight ? <Preflight result={version.preflight} historical /> : <p className="ag-hint">此版本尚無預檢資料。</p>}
      </div>
    </Panel> : null}
  </>;
}

type Issue = { message: string; refresh: boolean };

function useReleaseAction(onAccessLost?: () => void) {
  const active = useRef<AbortController | null>(null);
  const mounted = useRef(false);
  const [busy, setBusy] = useState(false);
  const [issue, setIssue] = useState<Issue>();
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      active.current?.abort();
      active.current = null;
    };
  }, []);

  async function run(action: (signal: AbortSignal) => Promise<void>, writing = true) {
    if (active.current) return;
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 15000);
    active.current = controller;
    setBusy(true);
    try {
      await action(controller.signal);
      if (mounted.current) setIssue(undefined);
    } catch (error) {
      if (!mounted.current) return;
      if (error instanceof AdminError && [401, 404].includes(error.status)) onAccessLost?.();
      if (error instanceof AdminError && error.code === 'version_conflict') {
        setIssue({ message: '版本已變更。輸入仍保留，請重新讀取目前版本，再比較要送出的變更。', refresh: true });
      } else if (error instanceof AdminError && error.code === 'invalid_state') {
        setIssue({ message: '草稿狀態已變更。請重新讀取草稿和發布狀態。', refresh: true });
      } else if (writing && (!(error instanceof AdminError) || error.status >= 500)) {
        setIssue({ message: '未收到異動結果。請先查詢草稿和發布狀態，確認 Gateway 是否已處理。', refresh: true });
      } else {
        setIssue(previous => ({ message: describeAdminError(error), refresh: previous?.refresh ?? false }));
      }
    } finally {
      clearTimeout(timeout);
      if (active.current === controller) active.current = null;
      if (mounted.current) setBusy(false);
    }
  }

  return { run, busy, issue };
}

type EditorProps = {
  draft?: ReleaseDraft;
  onSave: (editor: ReleaseEditor) => Promise<void>;
  onCancel: () => void;
};
type Editor = (props: EditorProps) => ReactNode;

export function GovernedCatalog({ catalog, governance, route, session, lifecycleFixtures, onAccessLost }: {
  catalog: NonNullable<EnterpriseResources['companyAgents']>; governance: Governance;
  route: AdminRoute; session: ScopedSession; onAccessLost: () => void;
  lifecycleFixtures?: EnterpriseResources['lifecycleFixtures'];
}) {
  const agents = useAdminRead(catalog);
  const denied = useAccessRecovery(agents.failure, onAccessLost);
  const action = useReleaseAction(onAccessLost);
  const [pendingCreate, setPendingCreate] = useState<{ target: ReleaseTarget; reason: string }>();
  const [keyword, setKeyword] = useState('');
  const named = session.actor?.kind === 'human';
  const create = named && route.query.has('create') && !route.id;
  const term = keyword.trim().toLowerCase();
  const matches = agents.data?.filter(item => [item.id, item.name].some(value => value.toLowerCase().includes(term)));
  const agent = agents.data?.find(candidate => candidate.id === route.id);
  const target = { agent_id: route.id };
  const lifecycle: AgentLifecycleSource = lifecycleFixtures
    ? { kind: 'fixture', data: lifecycleFixtures.get(route.id) } : { kind: 'live' };

  if (denied) return null;
  if (route.id) return <>
    <a className="admin-back" href="#company-agents">返回公司 Agent 目錄</a>
    <PageHeader title={agent?.name ?? 'Agent 版本'} description={route.id} />
    {agent ? <AgentEffective agent={agent} /> : <ReadFeedback resource={agents} label="公司 Agent" />}
    <ReleaseWorkbench key={route.id} target={target} governance={governance} session={session} lifecycle={agent ? lifecycle : undefined}
      route={route} writable edit={agent || route.query.has('draft_id') ? props => {
        const settings = props.draft?.settings;
        const values = settings && 'capability' in settings ? { id: route.id, ...settings } : agent;
        return values ? <CompanyAgentForm agent={values} release={{ reason: props.draft?.change_reason_code }}
          onSave={(_, settings, reason) => props.onSave({ settings, change_reason_code: reason })} onCancel={props.onCancel} /> : null;
      } : undefined} onChanged={agents.reload} onAccessLost={onAccessLost} />
  </>;
  return <>
    <PageHeader title="公司 Agent" description="管理 Agent 目錄、發布版本與 Workspace 分配。"
      actions={named ? <a className="button primary" href={adminHref('company-agents', { query: { create: '1' } })}>建立 Agent 草稿</a> : undefined} />
    {named ? null : <p className="ag-hint">請使用具名管理身分建立或發布草稿。</p>}
    {create ? <Panel title="建立公司 Agent">
      {action.issue ? <Notice message={action.issue.message} /> : null}
      {action.issue?.refresh && pendingCreate ? <Button disabled={action.busy} onClick={() => { void action.run(async signal => {
        const found = (await governance.drafts(pendingCreate.target, signal)).find(draft =>
          draft.author_id === session.actor?.id && draft.change_reason_code === pendingCreate.reason);
        if (found) window.location.hash = releaseHref(pendingCreate.target, found.draft_id);
      }, false); }}>確認草稿是否已建立</Button> : null}
      <CompanyAgentForm release={{}} onCancel={() => { window.location.hash = '#company-agents'; }}
        onSave={async (id, settings, reason) => {
          if (action.issue?.refresh) return;
          const target = { agent_id: id };
          setPendingCreate({ target, reason });
          await action.run(async signal => {
            const draft = await governance.save(target, { settings, change_reason_code: reason }, undefined, signal);
            window.location.hash = releaseHref(target, draft.draft_id);
          });
        }} />
    </Panel> : null}
    <ReadFeedback resource={agents} label="公司 Agent" />
    <Panel title="公司 Agent 目錄" flush>
      <div className="ag-panel-body admin-filter-bar">
        <TextField label="搜尋目錄 Agent" name="catalog_search" type="search" value={keyword} onChange={event => setKeyword(event.target.value)} />
      </div>
      {matches?.length ? <DataTable caption="公司 Agent 目錄">
        <thead><tr><th scope="col">Agent</th><th scope="col">狀態</th><th scope="col">生效版本</th><th scope="col">能力</th></tr></thead>
        <tbody>{matches.map(item => <tr key={item.id}>
          <th scope="row"><a href={releaseHref({ agent_id: item.id })}>{item.name}</a><code className="admin-subline">{item.id}</code></th>
          <td><CompanyAgentStatus enabled={item.enabled} /></td><td>{item.revision ?? '—'}</td><td><code>{item.capability}</code></td>
        </tr>)}</tbody>
      </DataTable> : agents.data ? <EmptyState title={agents.data.length ? "找不到符合條件的 Agent" : "尚無已發布的公司 Agent"} text={agents.data.length ? "試試其他名稱或 Agent ID。" : undefined} heading="h3" /> : null}
      <details className="catalog-lookup"><summary>以 Agent ID 開啟版本與草稿</summary><AdminForm title="查詢版本與草稿" submit="開啟" onSave={async values => {
        window.location.hash = releaseHref({ agent_id: field(values, 'agent_id') });
      }}>
        <TextField label="查詢 Agent ID" name="agent_id" required {...identifier} />
      </AdminForm></details>
    </Panel>
  </>;
}

export function GovernedAssignments({ resources, project, workspace, session, onAccessLost }: {
  resources: EnterpriseResources; project: string; workspace: string;
  session: ScopedSession; onAccessLost?: () => void;
}) {
  const route = useRoute();
  const read = useCallback((signal: AbortSignal) => resources.workspaceAgents!(project, workspace, signal), [resources, project, workspace]);
  const resource = useAdminRead(read);
  const denied = useAccessRecovery(resource.failure, onAccessLost);
  const governance = resources.governance!;
  const scope = { project_id: project, workspace_id: workspace };
  const platform = hasGrant(session.grants, platformRoles, scope);
  const canAssign = platform && session.actor?.kind === 'human';
  const selectedId = route.query.get('agent_id') ?? '';
  const selected = resource.data?.find(assignment => assignment.agent_id === selectedId);
  const [choosing, setChoosing] = useState(false);
  const target = { ...scope, agent_id: selectedId };
  const knownDraft = Boolean(route.query.get('draft_id'));
  if (denied && onAccessLost) return null;
  return <>
    <ReadFeedback resource={resource} label="Agent 分配" />
    {selectedId ? <>
      <a href={projectHref(project, 'agents', workspace)}>返回 Agent 分配</a>
      {selected ? <AgentEffective agent={selected.agent} assignment={selected} /> : null}
      {selected || platform ? <ReleaseWorkbench key={selectedId} target={target} governance={governance} session={session} route={route}
        writable={platform || Boolean(selected?.allow_project_customization)} onChanged={resource.reload} onAccessLost={onAccessLost}
        edit={platform ? ({ draft, onSave, onCancel }) => <AssignmentDraftForm agentId={selectedId} assignment={selected} draft={draft}
          onSave={onSave} onCancel={onCancel} /> : selected?.allow_project_customization ? ({ draft, onSave, onCancel }) =>
          <CustomizeAgentForm assignment={{
            ...selected, customization: draft?.settings && 'customization' in draft.settings ? draft.settings.customization : selected.customization,
          }} release={{ reason: draft?.change_reason_code }} onCancel={onCancel} onSave={(customization, reason) => onSave({
            settings: { allow_project_customization: selected.allow_project_customization, customization }, change_reason_code: reason,
          })} /> : undefined} /> :
        resource.data && !knownDraft ? <EmptyState title="找不到這筆 Agent 分配" /> : null}
    </> : <Panel title="Agent 分配" flush actions={canAssign ? <Button compact variant="primary" onClick={() => setChoosing(!choosing)}
      aria-expanded={choosing}>分配公司 Agent</Button> : undefined}>
      {choosing && canAssign ? <div className="ag-panel-body">
        <AdminForm title="選擇要分配的公司 Agent" submit="開啟分配草稿" focusOnMount onCancel={() => setChoosing(false)}
          onSave={async values => {
            setChoosing(false);
            window.location.hash = releaseHref({ ...scope, agent_id: field(values, 'agent_id') });
          }}>
          <TextField label="公司 Agent ID" name="agent_id" required hint={idHint} {...identifier} />
          {hasGrant(session.grants, platformRoles, {}) ? <a href="#company-agents">前往公司 Agent 目錄</a> : null}
        </AdminForm>
      </div> : null}
      {resource.data?.length ? <DataTable caption="Workspace 已分配的 Agent">
        <thead><tr><th scope="col">Agent</th><th scope="col">狀態</th><th scope="col">分配版本</th><th scope="col">專案自訂</th></tr></thead>
        <tbody>{resource.data.map(assignment => <tr key={assignment.agent_id}>
          <th scope="row"><a href={releaseHref({ ...scope, agent_id: assignment.agent_id })}>{assignment.agent.name}</a>
            <code className="admin-subline">{assignment.agent_id}</code></th>
          <td><CompanyAgentStatus enabled={assignment.agent.enabled} /></td>
          <td>{assignment.revision ?? '—'}</td>
          <td>{assignment.allow_project_customization ? '開放委派欄位' : '平台設定'}</td>
        </tr>)}</tbody>
      </DataTable> : resource.data ? <EmptyState title="這個 Workspace 尚未分配 Agent" heading="h3" /> : null}
    </Panel>}
  </>;
}

function AgentEffective({ agent, assignment }: { agent: CompanyAgent; assignment?: WorkspaceAgentAssignment }) {
  const skills = assignment?.customization.skills ?? agent.skills;
  return <Panel title={assignment ? '生效分配' : '生效 Agent'}
    actions={<CompanyAgentStatus enabled={agent.enabled} />}>
    <dl className="enterprise-values">
      <div><dt>Agent ID</dt><dd><code>{agent.id}</code></dd></div>
      <div><dt>Agent 版本</dt><dd>{agent.revision ?? '未回報'}</dd></div>
      {assignment ? <div><dt>分配版本</dt><dd>{assignment.revision ?? '未回報'}</dd></div> : null}
      <div><dt>能力</dt><dd><code>{agent.capability}</code></dd></div>
      <div><dt>模型路由</dt><dd>{modelRoutes[agent.model_route]} {agent.model_id ? <code>{agent.model_id}</code> : null}</dd></div>
      <div><dt>Agent 工具白名單</dt><dd><IdentifierList values={agent.tools} /></dd></div>
      <div><dt>生效 Skill</dt><dd><IdentifierList values={skills} /></dd></div>
      <div><dt>每筆成功任務</dt><dd>{agent.pricing.kind === 'free' ? '免費' : `${agent.pricing.currency} ${agent.pricing.amount_minor}（最小貨幣單位）`}</dd></div>
    </dl>
    {assignment ? <p className="ag-hint">{assignment.allow_project_customization ? 'Project 可自訂領域指示與核准 Skill。' : '平台管理者可調整此分配。'} 執行工具時仍須通過 Project 政策判定。</p> : null}
  </Panel>;
}

function AssignmentDraftForm({ agentId, assignment, draft, onSave, onCancel }: EditorProps & {
  agentId: string; assignment?: WorkspaceAgentAssignment;
}) {
  const settings = draft?.settings && 'customization' in draft.settings ? draft.settings : assignment;
  return <AdminForm title={`分配 ${agentId}`} submit="儲存草稿" focusOnMount onCancel={onCancel} onSave={values => onSave({
    change_reason_code: field(values, 'change_reason_code'),
    settings: {
      allow_project_customization: values.has('allow_project_customization'),
      customization: values.has('allow_project_customization') ? settings?.customization ?? { domain_instructions: '', skills: null }
        : { domain_instructions: '', skills: null },
    },
  })}>
    <TextField label="變更原因代碼" name="change_reason_code" required defaultValue={draft?.change_reason_code} {...identifier} />
    <label className="admin-check"><input type="checkbox" name="allow_project_customization" defaultChecked={settings?.allow_project_customization} />
      允許 Project 自訂</label>
  </AdminForm>;
}

function ReleaseWorkbench({ target, governance, session, route, writable, edit, lifecycle, onChanged, onAccessLost }: {
  target: ReleaseTarget; governance: Governance; session: ScopedSession; route: AdminRoute;
  writable: boolean; edit?: Editor; lifecycle?: AgentLifecycleSource; onChanged: () => void; onAccessLost?: () => void;
}) {
  const { agent_id: agent, project_id: project, workspace_id: workspace } = target;
  const [creating, setCreating] = useState<'edit' | 'remove'>();
  const [showingRevision, setShowingRevision] = useState<number>();
  const selectedDraft = route.query.get('draft_id') || undefined;
  const selectedRevision = Number(route.query.get('revision')) || showingRevision;
  const loadVersions = useCallback((signal: AbortSignal) => governance.versions({ agent_id: agent, project_id: project, workspace_id: workspace }, signal),
    [governance, agent, project, workspace]);
  const loadDrafts = useCallback((signal: AbortSignal) => governance.drafts({ agent_id: agent, project_id: project, workspace_id: workspace }, signal),
    [governance, agent, project, workspace]);
  const loadDraft = useCallback((signal: AbortSignal) => governance.draft({ agent_id: agent, project_id: project, workspace_id: workspace }, selectedDraft!, signal),
    [governance, agent, project, workspace, selectedDraft]);
  const versions = useAdminRead(loadVersions);
  const drafts = useAdminRead(loadDrafts, undefined, writable);
  const draft = useAdminRead(loadDraft, undefined, writable && Boolean(selectedDraft));
  const denied = useAccessRecovery(versions.failure ?? drafts.failure, onAccessLost);
  const draftDenied = useAccessRecovery(draft.failure, onAccessLost);
  const restore = useReleaseAction(onAccessLost);
  const older = useReleaseAction(onAccessLost);
  const [olderVersions, setOlderVersions] = useState<ReleaseVersions>();
  const history = versions.data ? [...versions.data.revisions, ...(olderVersions?.revisions ?? [])] : undefined;
  const nextBefore = olderVersions ? olderVersions.next_before_revision : versions.data?.next_before_revision;
  const active = versions.data?.current_revision ?? 0;
  const canWrite = writable && session.actor?.kind === 'human';
  const canEdit = Boolean(canWrite && edit);
  const platform = hasGrant(session.grants, platformRoles, target);
  const canRemove = Boolean(active && !history?.find(version => version.revision === active)?.deleted && platform);
  const impactRead = selectedDraft && (draft.error || versions.error) ? 'failed'
    : selectedDraft && (draft.loading || versions.loading) ? 'loading' : undefined;

  function changed() {
    onChanged();
    setOlderVersions(undefined);
    versions.reload();
    drafts.reload();
  }

  if ((denied || draftDenied) && onAccessLost) return null;
  return <>
    {lifecycle ? <AgentLifecycle source={lifecycle} draft={draft.data} currentRevision={versions.data?.current_revision} impactRead={impactRead} /> : null}
    <Panel title="發布草稿" actions={canEdit && history && !versions.error && !creating && !selectedDraft ?
      <div className="ag-actions">
        <Button compact variant="primary" onClick={() => setCreating('edit')}>建立變更草稿</Button>
        {canRemove ? <Button compact variant="danger-outline" onClick={() => setCreating('remove')}>建立移除草稿</Button> : null}
      </div> : undefined}>
      <div className="ag-stack">
        {writable ? <ReadFeedback resource={drafts} label="發布草稿" /> : <p>此分配的發布由有權管理的角色處理。</p>}
        {writable && !canWrite ? <p className="ag-hint">請使用具名管理身分調整或發布草稿。</p> : null}
        {drafts.data?.length ? <ul className="enterprise-entry-links">
          {drafts.data.map(draft => <li key={draft.draft_id}>
            <a href={releaseHref(target, draft.draft_id)} onClick={() => setCreating(undefined)}>{draft.draft_id}</a>
            <span>{draftLabels[draft.state]} · 草稿第 {draft.draft_version} 版</span>
          </li>)}
        </ul> : drafts.data && !creating && !selectedDraft ? <p className="ag-hint">尚無草稿。</p> : null}
        {writable && (selectedDraft || creating) ? <DraftFlow key={selectedDraft ?? creating} id={selectedDraft} resource={draft}
          target={target} governance={governance} session={session} edit={edit} remove={creating === 'remove'} canRemove={canRemove} canWrite={canWrite}
          baseRevision={versions.data ? active : undefined} onChanged={changed} onAccessLost={onAccessLost}
          onClose={() => { setCreating(undefined); if (selectedDraft) window.location.hash = releaseHref(target); }} /> : null}
      </div>
    </Panel>
    <Panel title="發布歷程">
      <div className="ag-stack">
        <ReadFeedback resource={versions} label="發布歷程" />
        {restore.issue ? <Notice message={restore.issue.message} retry={restore.issue.refresh ? () => { void restore.run(async signal => {
          const recovered = (await governance.drafts(target, signal)).find(draft =>
            draft.restored_from_revision === selectedRevision && draft.author_id === session.actor?.id && draft.state !== 'published');
          if (recovered) window.location.hash = releaseHref(target, recovered.draft_id);
          changed();
        }, false); } : undefined} retryLabel="確認回復草稿" /> : null}
        {history?.length ? <ol className="enterprise-revisions">
          {history.map(revision => <li key={revision.revision}>
            <div className="enterprise-event-title">
              <strong>版本 {revision.revision}</strong>
              {active === revision.revision ? <StatusBadge tone={revision.deleted ? 'neutral' : 'success'}>
                {revision.deleted ? '目前已移除' : '目前生效'}
              </StatusBadge> : revision.deleted ? <StatusBadge>移除版本</StatusBadge> : null}
              {revision.restored_from_revision != null ? <span>回復自版本 {revision.restored_from_revision}</span> : null}
              {revision.published_at ? <DateTime value={revision.published_at} /> : null}
            </div>
            {revision.published_by || revision.change_reason_code ? <p>
              <code>{revision.published_by}</code> <code>{revision.change_reason_code}</code>
            </p> : null}
            {canWrite && !revision.deleted && active !== revision.revision && (platform ||
              revision.settings && 'customization' in revision.settings && revision.settings.allow_project_customization)
              ? <Button compact disabled={restore.busy || Boolean(restore.issue?.refresh)}
              onClick={() => {
                setShowingRevision(revision.revision);
                void restore.run(async signal => {
                  const draft = await governance.restore(target, revision.revision, active, signal);
                  changed();
                  window.location.hash = releaseHref(target, draft.draft_id);
                });
              }}>從版本 {revision.revision} 建立回復草稿</Button> : null}
          </li>)}
        </ol> : history ? <p className="ag-hint">目前沒有生效版本。</p> : null}
        {selectedRevision && history?.some(item => item.revision === selectedRevision) ?
          <p className="ag-hint">目前選取版本 {selectedRevision}</p> : null}
        {older.issue ? <Notice message={older.issue.message} /> : null}
        {nextBefore ? <div><Button compact disabled={older.busy} onClick={() => { void older.run(async signal => {
          const page = await governance.versions(target, signal, { before: nextBefore });
          setOlderVersions(previous => ({ ...page, revisions: [...(previous?.revisions ?? []), ...page.revisions] }));
        }, false); }}>載入較舊版本</Button></div> : null}
      </div>
    </Panel>
  </>;
}

function DraftFlow({ id, resource, target, governance, session, edit, remove, canRemove, canWrite, baseRevision, onChanged, onClose, onAccessLost }: {
  id?: string; target: ReleaseTarget; governance: Governance; session: ScopedSession; edit?: Editor;
  resource: ReturnType<typeof useAdminRead<ReleaseDraft>>;
  remove: boolean; canRemove: boolean; canWrite: boolean; baseRevision?: number;
  onChanged: () => void; onClose: () => void; onAccessLost?: () => void;
}) {
  const { project_id: project } = target;
  const operation = useReleaseAction(onAccessLost);
  const [editing, setEditing] = useState(!id);
  const [editedByActor, setEditedByActor] = useState(false);
  const [notice, setNotice] = useState('');
  const draft = resource.data;
  const proof = draft && draft.preflight?.draft_version === draft.draft_version ? draft.preflight : undefined;
  const author = Boolean(session.actor && session.actor.id === draft?.author_id);
  const reviewable = Boolean(session.actor?.kind === 'human' && !author && !editedByActor &&
    hasGrant(session.grants, project ? managementRoles : platformRoles, target));
  const locked = operation.busy || Boolean(operation.issue?.refresh);
  const released = draft?.state === 'published';
  const currentBase = draft && draft.base_revision === baseRevision;
  const canPublish = Boolean(proof && !proof.blocked && draft && currentBase && draft.state !== 'rejected' && !released &&
    (!proof.approval_required || draft.state === 'approved'));

  async function save(editor: ReleaseEditor) {
    if (locked) return;
    await operation.run(async signal => {
      const result = await governance.save(target, { ...editor, base_revision: baseRevision }, draft, signal);
      onChanged();
      if (!id) window.location.hash = releaseHref(target, result.draft_id);
      else {
        resource.replace(result);
        setEditedByActor(true);
        setEditing(false);
        setNotice('已儲存草稿。');
      }
    });
  }

  async function reconcile(signal: AbortSignal) {
    const [latest] = await Promise.all([
      id ? governance.draft(target, id, signal) : governance.drafts(target, signal),
      governance.versions(target, signal),
    ]);
    onChanged();
    if (!Array.isArray(latest)) {
      resource.replace(latest);
      if (latest.state === 'published') setEditing(false);
    } else if (latest.some(draft => draft.author_id === session.actor?.id && draft.state !== 'published')) {
      const candidate = latest.find(draft => draft.author_id === session.actor?.id && draft.state !== 'published')!;
      window.location.hash = releaseHref(target, candidate.draft_id);
    }
    setNotice('已讀取 Gateway 的最新發布狀態。');
  }

  const removal = remove || draft?.settings === null;
  const authoring = canWrite && (removal ? canRemove : Boolean(edit));
  const reviewer = draft?.review?.actor_id ?? draft?.reviewer_id;
  return <section className="enterprise-draft ag-stack">
    <ReadFeedback resource={resource} label="草稿" />
    {operation.issue ? <Notice message={operation.issue.message}
      retry={operation.issue.refresh ? () => { void operation.run(reconcile, false); } : undefined} retryLabel="重新讀取發布狀態" /> : null}
    {notice ? <p role="status" className="admin-success">{notice}</p> : null}
    {draft ? <>
      <h3>草稿 {draft.draft_id}</h3>
      <p><StatusBadge>{draftLabels[draft.state]}</StatusBadge> 草稿第 {draft.draft_version} 版 · 基準版本 {draft.base_revision}</p>
      <p className="ag-hint">作者 <code>{draft.author_id ?? '未回報'}</code> · 原因 <code>{draft.change_reason_code}</code>
        {reviewer ? <> · 審查人 <code>{reviewer}</code></> : null}</p>
      {draft.settings === null ? <p>此草稿會移除目前的生效設定。</p> : null}
      {draft.restored_from_revision != null ? <p>回復自版本 {draft.restored_from_revision}，發布後會取得新的版本。</p> : null}
    </> : null}
    {editing && authoring && (!id || draft) && !released ? draftEditor() : null}
    {draft && authoring && !released && baseRevision != null && !currentBase ? <div className="ag-stack">
      <p>目前生效版本為 {baseRevision}。更新草稿基準後可重新預檢。</p>
      <Button compact disabled={locked} onClick={() => { void operation.run(async signal => {
        resource.replace(await governance.rebase(target, draft, baseRevision, signal));
        setEditedByActor(true);
        setNotice('已更新草稿基準，請重新預檢。');
        onChanged();
      }); }}>更新草稿基準</Button>
    </div> : null}
    {!canWrite && proof ? <Preflight result={proof} historical /> : null}
    {canWrite && draft && !editing && !released ? <>
      <div className="ag-actions">
        {authoring ? <Button compact disabled={locked} onClick={() => { setEditing(true); setNotice(''); }}>編輯草稿</Button> : null}
        <Button compact disabled={locked || draft.state === 'rejected' || !currentBase} onClick={() => { void operation.run(async signal => {
          const result = await governance.preflight(target, draft, signal);
          const updated = result.draft_version === draft.draft_version ? { ...draft, preflight: result }
            : await governance.draft(target, draft.draft_id, signal);
          resource.replace(updated);
          setNotice(result.draft_version === draft.draft_version ? '預檢完成。' : `預檢已更新為草稿第 ${result.draft_version} 版。`);
        }, false); }}>預檢差異</Button>
      </div>
      {proof ? <Preflight result={proof} /> : null}
      {proof && currentBase && draft.state === 'draft' && (proof.approval_required || proof.blocked) ? <div className="ag-actions">
        {reviewable ? (['approve', 'reject'] as const).filter(decision => !proof.blocked || decision === 'reject').map(decision =>
          <Button key={decision} compact disabled={locked}
          onClick={() => { void operation.run(async signal => {
            resource.replace(await governance.review(target, draft, decision, signal));
            setNotice(decision === 'approve' ? '已核准這個草稿版本。' : '已駁回這個草稿版本。');
            onChanged();
          }); }}>{decision === 'approve' ? '核准草稿' : '駁回草稿'}</Button>)
          : <p className="ag-hint">此草稿須由未參與編輯的另一位具名管理者審查。</p>}
      </div> : null}
      {canPublish ? <div className="ag-actions"><Button variant="primary" disabled={locked}
        onClick={() => { void operation.run(async signal => {
          const revision = await governance.publish(target, draft, signal);
          resource.replace({ ...draft, state: 'published', published_revision: revision.revision });
          setNotice(`版本 ${revision.revision} 已發布。`);
          onChanged();
        }); }}>發布草稿</Button></div> : null}
    </> : null}
    {released ? <p>已發布{draft.published_revision != null ? ` · 版本 ${draft.published_revision}` : ''} · <a
      href={adminHref('audit', { query: { ...scopeQuery(target), all: target.project_id ? undefined : '1', q: target.agent_id } })}>查看發布稽核</a></p> : null}
  </section>;

  function draftEditor() {
    const onCancel = () => { if (id) setEditing(false); else onClose(); };
    if (!removal) return edit?.({ draft, onSave: save, onCancel });
    return <AdminForm title="移除生效設定" submit="儲存移除草稿" danger focusOnMount onCancel={onCancel}
      onSave={data => save({ settings: null, change_reason_code: field(data, 'change_reason_code') })}>
      <p>發布後，新任務將無法使用此項設定。</p>
      <TextField label="變更原因代碼" name="change_reason_code" required defaultValue={draft?.change_reason_code} {...identifier} />
    </AdminForm>;
  }
}

const diffLabels: Record<string, string> = {
  name: '名稱', enabled: '啟用', capability: '能力', model_id: '模型 ID', model_route: '模型路由', model_requests: '模型請求上限',
  tools: '工具白名單', skills: '核准 Skill', pricing: '計價設定', 'pricing.kind': '計價方式',
  'pricing.amount_minor': '費率金額', 'pricing.currency': '幣別', allow_project_customization: '允許 Project 自訂',
  'customization.skills': 'Workspace Skill', deleted: '移除設定',
};
const privateDiffs: Record<string, string> = { harness: '平台 Harness', 'customization.domain_instructions': '領域指示' };

function diffValue(value: unknown, field: string): ReactNode {
  if (value == null) return '—';
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (Array.isArray(value) && value.every(item => typeof item === 'string')) return value.length ? value.join('、') : '無';
  if (typeof value === 'number' || typeof value === 'string') return <code>{String(value)}</code>;
  if (field === 'pricing' && typeof value === 'object' && 'kind' in value) {
    if (value.kind === 'free') return '免費';
    if (value.kind === 'fixed' && 'amount_minor' in value && 'currency' in value &&
        (typeof value.amount_minor === 'number' || typeof value.amount_minor === 'string') && typeof value.currency === 'string') {
      return <code>{value.currency} {value.amount_minor}</code>;
    }
  }
  return '設定已變更';
}

function Preflight({ result, historical }: { result: ReleasePreflight; historical?: boolean }) {
  const affected = result.affected_workspaces;
  const changes = (result.changes ?? []).filter(change => Object.hasOwn(diffLabels, change.field) || Object.hasOwn(privateDiffs, change.field));
  return <div className="enterprise-preflight ag-stack">
    <h3>預檢差異</h3>
    <p>比較基準版本 {result.base_revision} 與草稿第 {result.draft_version} 版。</p>
    {Array.isArray(affected) ? <p>影響 {new Set(affected.map(scope => scope.project_id)).size} 個 Project、{affected.length} 個 Workspace
      {affected.length ? <> · {affected.map(scope => <code
        key={`${scope.project_id}/${scope.workspace_id}`}>{scope.project_id}/{scope.workspace_id} </code>)}</> : null}</p>
      : <p>預檢未回報受影響的 Workspace。</p>}
    {result.blocked ? <Notice message="預檢發現會阻擋發布的設定。請處理下列 Workspace 檢查結果後重新預檢。" />
      : <p>{result.approval_required ? '發布前需要另一位具名管理者核准。' : '預檢允許直接發布。'}</p>}
    {historical ? null : <p>新送件採用發布版本，進行中的任務保留送件時的快照。撤權於後續授權檢查生效。</p>}
    {result.workspace_checks?.length ? <details className="admin-details" open={result.blocked || undefined}>
      <summary>Workspace 檢查結果</summary>
      <ul className="enterprise-events">{result.workspace_checks.map(check => <li key={`${check.project_id}/${check.workspace_id}`}>
        <strong><code>{check.project_id}/{check.workspace_id}</code></strong>
        <dl className="enterprise-values">
          {([['目前版本', check.before], ['草稿版本', check.after]] as const).map(([label, value]) => <div key={label}>
            <dt>{label}</dt><dd>{releaseReadinessLabel(value.reason_code)}</dd>
            {value.model_id ? <dd>模型 <code>{value.model_id}</code>{value.model_route ? <> · <code>{value.model_route}</code></> : null}
              {value.model_version != null ? <> · 版本 {value.model_version}</> : null}</dd> : null}
            {value.tools?.length ? <dd>工具 <code>{value.tools.join('、')}</code></dd> : null}
            {value.pricing ? <dd>費率 {diffValue(value.pricing, 'pricing')}</dd> : null}
          </div>)}
        </dl>
      </li>)}</ul>
    </details> : null}
    {changes.length ? <DataTable caption="草稿結構化差異" className="enterprise-diff-table">
      <thead><tr><th scope="col">欄位</th><th scope="col">目前值</th><th scope="col">草稿值</th></tr></thead>
      <tbody>{changes.map((change, index) => <tr key={`${change.field}-${index}`}>
        <th scope="row">{diffLabels[change.field] ?? privateDiffs[change.field]}</th>
        <td>{privateDiffs[change.field] ? '—' : diffValue(change.before, change.field)}</td>
        <td>{privateDiffs[change.field] ? '內容已變更' : diffValue(change.after, change.field)}</td>
      </tr>)}</tbody>
    </DataTable> : <p className="ag-hint">{result.changes?.length ? '設定已變更。' : '沒有欄位異動。'}</p>}
  </div>;
}
