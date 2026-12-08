import { useCallback, useMemo, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge, TaskStatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminSession } from './api';
import { adminResources } from './api';
import { PolicyResolutionView } from './agent-resource-policy/runtime';
import { AdminForm, DateTime, field, isIdentifier, Panel, ReadFeedback, useAdminAction, useAdminRead } from './components';
import { ScopedEvaluation } from './enterprise/agent-evaluation';
import type { ReleaseDraft, ReleasePreflight, ReleaseRevision, ReleaseTarget } from './enterprise/model';
import { releaseReadinessLabel } from './enterprise/model';
import { gatewayEnterprise } from './enterprise/scoped-client';
import { ResourceEntry } from './enterprise/task-agent-configuration';
import { utcBoundary } from './enterprise/overview-links';
import type { AdminRoute } from './routes';
import { adminHref, agentResourcesHref, projectHref } from './routes';
import { RudyEntry, useRudyPageContext } from './rudy-context';
import type { WorkbenchScope } from './workbench-auth';
import { legacyScopeForProject, workbenchAction, workbenchGlobalAdmin, workbenchHref, workbenchScopeQuery } from './workbench-auth';
import type { EffectiveResources, PublicationMount, PublicationMounts, PublicationSettings, PublicationTarget } from './workbench-api';
import { providerAPI, publicationAPI } from './workbench-api';
import { emptyPublication, PublicationEditor } from './workbench-publication-editor';
import { canReadRehearsals, rehearsalHref, WorkbenchRehearsalPage } from './workbench-rehearsal';
import { DetailHeader } from './workbench-shell';

type PublicationAPI = ReturnType<typeof publicationAPI>;
type Draft = ReleaseDraft<PublicationSettings>;
type Revision = ReleaseRevision<PublicationSettings>;
const draftStates: Record<Draft['state'], string> = { draft: '草稿', approved: '已核准', rejected: '已駁回', published: '已發布' };

export function WorkbenchProjectPage({ request, route, scope, session, canReadTasks, canReadStatistics }: {
  request: AdminRequest; route: AdminRoute; scope: WorkbenchScope; session: AdminSession;
  canReadTasks: boolean; canReadStatistics: boolean;
}) {
  const api = useMemo(() => publicationAPI(request), [request]);
  const target = useMemo(() => ({ ...scope, agent_id: '' }), [scope.project_id, scope.workspace_id]);
  const workspace = session.workbench?.workspaces.find(item => item.id === scope.workspace_id);
  const canRelease = workbenchAction(session, 'release.publish', scope) || workbenchGlobalAdmin(session);
  const canEvaluate = session.actor?.kind === 'human' && (workbenchAction(session, 'evaluation.run', scope) ||
    Boolean(session.grants?.some(grant => grant.role === 'platform_admin' && !grant.scope.project_id &&
      grant.permissions?.includes('agent.evaluation.read') && grant.permissions?.includes('agent.evaluation.run'))));
  const canRehearse = canReadRehearsals(session, scope);

  if (route.id === 'rehearsal' && !route.detail) {
    if (!canRehearse || !scope.workspace_id || !scope.project_id) return <Notice message="目前無法存取這個調度演練。" />;
    return <WorkbenchRehearsalPage key={`${scope.workspace_id}/${scope.project_id}`} request={request}
      scope={{ workspace_id: scope.workspace_id, project_id: scope.project_id }} query={route.query} />;
  }

  if (!scope.project_id) {
    const workspaces = (workspace ? [workspace] : session.workbench?.workspaces ?? []).filter(item => {
      const scope = { workspace_id: item.id };
      return workbenchGlobalAdmin(session) || workbenchAction(session, 'release.publish', scope) ||
        workbenchAction(session, 'settings.read', scope);
    });
    return <>
      <PageHeader title="專案工作台" />
      <Panel title="可用 Project" flush>
        {workspaces.some(item => item.project_ids.length) ? <DataTable caption="已授權 Project">
          <thead><tr><th scope="col">Project</th><th scope="col">Workspace</th></tr></thead>
          <tbody>{workspaces.flatMap(item => item.project_ids.map(project => <tr key={`${item.id}/${project}`}>
            <th scope="row"><a href={workbenchHref('workbench', { workspace_id: item.id, project_id: project })}>{project}</a></th>
            <td><code>{item.id}</code></td>
          </tr>))}</tbody>
        </DataTable> : <EmptyState heading="h3" title="此範圍尚無已授權的 Project" />}
      </Panel>
    </>;
  }

  if (route.detail === 'evaluation') {
    const type = route.query.get('target_type');
    const id = route.query.get('target_id') ?? '';
    if (!canEvaluate || !isIdentifier(route.id) || !isIdentifier(id) || (type !== 'agent' && type !== 'group')) {
      return <Notice message="目前無法存取這個版本試跑。" />;
    }
    return <PublicationEvaluation key={`${route.id}/${type}/${id}`} api={api} scope={target} agent={route.id}
      target={{ type, id }} route={route} />;
  }

  const legacy = legacyScopeForProject(session, scope);
  const can = (action: string) => workbenchGlobalAdmin(session) || workbenchAction(session, action, scope);
  const links: { label: string; href: string }[] = [];
  if (legacy) {
    if (can('agent.write') || can('settings.read')) links.push({ label: 'Agent 分配', href: projectHref(legacy.project_id, 'agents', legacy.workspace_id) });
    if (can('key.issue')) links.push({ label: '消費端 API Keys', href: projectHref(legacy.project_id, 'keys', legacy.workspace_id) });
    if (can('settings.read')) links.push({ label: 'Project 政策', href: projectHref(legacy.project_id, 'policy') });
    if (can('budget.write')) links.push({ label: 'Project 預算', href: adminHref('costs', { query: { project_id: legacy.project_id, view: 'budgets' } }) });
    if (can('harness.write') || can('skill.write')) links.push({ label: 'Harness 與 Skill', href: agentResourcesHref(legacy.project_id) });
  }
  return <PublicationWorkspace key={`${scope.workspace_id}/${scope.project_id}/${canRelease}`} request={request} api={api} target={target}
    route={route} scope={scope} canRelease={canRelease} canReadTasks={canReadTasks} canReadStatistics={canReadStatistics}
    canEvaluate={canEvaluate} canRehearse={canRehearse} links={links}
    canCheckModels={workbenchAction(session, 'agent.write', scope) || workbenchGlobalAdmin(session)}
    canEdit={canRelease && session.actor?.kind === 'human'} actor={session.actor?.id} />;
}

function PublicationWorkspace({ request, api, target, route, scope, canRelease, canEdit, canCheckModels, canReadTasks, canReadStatistics,
  canEvaluate, canRehearse, links, actor }: {
  request: AdminRequest; api: PublicationAPI; target: ReleaseTarget; route: AdminRoute; scope: WorkbenchScope;
  canRelease: boolean; canEdit: boolean; canCheckModels: boolean; actor?: string;
  canReadTasks: boolean; canReadStatistics: boolean;
  canEvaluate: boolean; canRehearse: boolean; links: { label: string; href: string }[];
}) {
  const home = workbenchHref('workbench', scope);
  const draftHref = (id: string) => workbenchHref('workbench', scope, id, 'draft');
  const revisionHref = (number: number) => workbenchHref('workbench', scope, String(number), 'revision');
  const openedDraft = route.detail === 'draft' && route.id && canRelease;
  const openedRevision = route.detail === 'revision' && /^[1-9]\d*$/.test(route.id);
  const validPage = !route.id || Boolean(openedDraft || openedRevision);
  const latest = useAdminRead(useCallback(signal => api.versions(target, signal, { limit: 1 }), [api, target]), undefined, validPage);
  const current = latest.data?.revisions[0];
  const versionLoading = !latest.data || latest.loading || Boolean(latest.error);
  if (!validPage) return <Notice message="找不到這個發布頁面。" />;

  return <>
    {route.id ? <DetailHeader title={openedDraft ? '專案發布草稿' : `發布版本 v${route.id}`}
      id={openedDraft ? route.id : undefined} backHref={home} backLabel="返回專案發布" focusHeading />
      : <PageHeader title={scope.project_id!} actions={<div className="ag-actions">
        {canEdit && !versionLoading ? <a className="button primary"
          href={adminHref('workbench', { query: { ...workbenchScopeQuery(scope), create: '1' } })}>新增發布草稿</a> : null}
        <a className="button" href={workbenchHref('workbench', { workspace_id: scope.workspace_id })}>返回 Project 清單</a>
      </div>} />}
    <ReadFeedback resource={latest} label="目前發布版本" />
    {openedDraft && latest.data ? <PublicationDraft key={route.id} id={route.id} api={api} target={target} current={current}
      actor={actor} canEdit={canEdit} versionLoading={versionLoading} onUpdate={latest.reload} onPublished={revision => {
        latest.reload();
        window.location.hash = revisionHref(revision);
      }} /> : null}
    {openedRevision && latest.data && !latest.error ? <PublicationRevision key={route.id} api={api} target={target} revision={Number(route.id)}
      currentRevision={current?.revision ?? 0} canEdit={canEdit} onRestore={draft => { window.location.hash = draftHref(draft.draft_id); }} /> : null}
    {!route.id ? <>
      {route.query.has('create') && canEdit && latest.data ? <NewPublicationDraft api={api} target={target} current={current}
        loading={versionLoading} onRefresh={latest.reload} onCancel={() => { window.location.hash = home; }} onCreated={draft => {
          window.location.hash = draftHref(draft.draft_id);
        }} /> : null}
      {links.length ? <div className="ag-actions">{links.map(link => <a key={link.href} href={link.href}>{link.label}</a>)}</div> : null}
      {canReadStatistics || canReadTasks ? <ProjectActivity request={request} scope={scope} statistics={canReadStatistics} tasks={canReadTasks} /> : null}
      {latest.data && !latest.error ? <Panel title="已發布的 Group 與 Agent" actions={<Button compact disabled={latest.loading}
        onClick={latest.reload}>重新整理</Button>}>
        {current?.settings ? <>
          <p>發布版本 <a href={revisionHref(current.revision)}>v{current.revision}</a>
            {current.published_at ? <> · <DateTime value={current.published_at} /></> : null}</p>
          <PublicationTargets settings={current.settings} />
          {canRelease ? <EffectiveResourceLookup key={current.revision} api={api} target={target} revision={current} canEvaluate={canEvaluate} /> : null}
        </> : <EmptyState title={current ? '目前版本未提供發布設定' : '尚無已發布版本'} heading="h3" />}
        <div className="ag-actions">
          {canRehearse ? <a href={rehearsalHref(scope)}>調度演練</a> : null}
          {canReadTasks ? <a href={workbenchHref('nodes', scope)}>節點席位</a> : null}
        </div>
      </Panel> : null}
      {canCheckModels ? <EligibleModels request={request} workspace={scope.workspace_id!} /> : null}
      {!latest.error ? <PublicationHistory api={api} target={target} route={route} scope={scope} canRelease={canRelease} /> : null}
    </> : null}
  </>;
}

function ProjectActivity({ request, scope, statistics, tasks }: {
  request: AdminRequest; scope: WorkbenchScope; statistics: boolean; tasks: boolean;
}) {
  const { workspace_id, project_id } = scope;
  const reader = useMemo(() => gatewayEnterprise(adminResources(request), request), [request]);
  const readStatistics = useCallback((signal: AbortSignal) => reader.overview!(
    workbenchScopeQuery({ workspace_id, project_id }), signal), [reader, workspace_id, project_id]);
  const readFailed = useCallback((signal: AbortSignal) => reader.tasks({
    project: '', workbenchWorkspace: workspace_id, workbenchProject: project_id, status: 'failed', query: '', limit: 5,
  }, signal), [reader, workspace_id, project_id]);
  const overview = useAdminRead(readStatistics, undefined, statistics);
  const failed = useAdminRead(readFailed, undefined, tasks);
  const current = overview.data?.current;
  const counts = current?.availability.tasks === 'unavailable' ? undefined : current?.tasks;
  const taskList = adminHref('tasks', { query: { ...workbenchScopeQuery(scope), status: 'failed' } });

  return <Panel title="專案營運" actions={<div className="ag-actions">
    {statistics ? <a href={workbenchHref('overview', scope)}>完整統計</a> : null}
    {tasks ? <a href={workbenchHref('tasks', scope)}>任務清單</a> : null}
  </div>}>
    <ReadFeedback resource={overview} label="專案統計" />
    {current ? <>
      <p className="ag-hint">{utcBoundary(current.from)} 至 {utcBoundary(current.before)}（UTC，終點不含）</p>
      <dl className="workbench-facts">
        <div><dt>任務數（件）</dt><dd>{counts?.task_count ?? '未知'}</dd></div>
        <div><dt>成功（件）</dt><dd>{counts?.succeeded ?? '未知'}</dd></div>
        <div><dt>失敗（件）</dt><dd>{counts?.failed ?? '未知'}</dd></div>
      </dl>
    </> : null}
    <ReadFeedback resource={failed} label="失敗任務" />
    {failed.data?.tasks.length ? <>
      <h3>最近失敗任務</h3>
      <DataTable caption="此 Project 最近五筆失敗任務">
        <thead><tr><th scope="col">任務</th><th scope="col">狀態</th><th scope="col">更新時間</th></tr></thead>
        <tbody>{failed.data.tasks.map(task => <tr key={task.task_id}>
          <th scope="row"><a href={adminHref('tasks', { id: task.task_id, query: { ...workbenchScopeQuery(scope), status: 'failed' } })}>{task.task_id}</a></th>
          <td><TaskStatusBadge status={task.status} />{task.reason_code ? <code className="admin-subline">{task.reason_code}</code> : null}</td>
          <td><DateTime value={task.updated_at} /></td>
        </tr>)}</tbody>
      </DataTable>
      <p><a href={taskList}>查看所有失敗任務</a></p>
    </> : failed.data ? <p>此 Project 尚無失敗任務。</p> : null}
  </Panel>;
}

function NewPublicationDraft({ api, target, current, loading, onRefresh, onCancel, onCreated }: {
  api: PublicationAPI; target: ReleaseTarget; current?: Revision; loading: boolean; onRefresh: () => void;
  onCancel: () => void; onCreated: (draft: Draft) => void;
}) {
  const [base, setBase] = useState(current?.revision ?? 0);
  const latest = current?.revision ?? 0;
  return <Panel title="新增發布草稿">
    {base !== latest ? <Notice message={`目前已發布 v${latest}，表單仍保留您的草稿內容。`}
      retry={() => setBase(latest)} retryLabel="使用目前版本為基準" /> : null}
    <PublicationEditor initial={current?.settings ?? emptyPublication} disabled={loading || base !== latest}
      onCancel={onCancel} onConflict={onRefresh} onSave={async (settings, reason) => {
        onCreated(await api.save(target, { base_revision: base, settings, change_reason_code: reason }, undefined, new AbortController().signal));
      }} />
  </Panel>;
}

function PublicationHistory({ api, target, route, scope, canRelease }: {
  api: PublicationAPI; target: ReleaseTarget; route: AdminRoute; scope: WorkbenchScope; canRelease: boolean;
}) {
  const before = canRelease ? route.query.get('before_draft_id') || undefined : undefined;
  const rawRevision = route.query.get('before_revision');
  const beforeRevision = rawRevision && /^[1-9]\d*$/.test(rawRevision) ? Number(rawRevision) : undefined;
  const drafts = useAdminRead(useCallback(signal => api.drafts(target, signal, { before }), [api, target, before]), undefined, canRelease);
  const versions = useAdminRead(useCallback(signal => api.versions(target, signal, { before: beforeRevision }), [api, target, beforeRevision]));
  const page = (draft?: string, revision?: number) => adminHref('workbench', {
    query: { ...workbenchScopeQuery(scope), before_draft_id: draft, before_revision: revision?.toString() },
  });
  return <>
    {canRelease ? <Panel title="發布草稿" flush actions={<Button compact disabled={drafts.loading} onClick={drafts.reload}>重新整理</Button>}>
      <ReadFeedback resource={drafts} label="發布草稿" />
      {drafts.data?.drafts.length ? <DataTable caption="發布草稿">
        <thead><tr><th scope="col">草稿</th><th scope="col">提案人</th><th scope="col">狀態</th><th scope="col">更新時間</th></tr></thead>
        <tbody>{drafts.data.drafts.map(draft => <tr key={draft.draft_id}>
          <th scope="row"><a href={workbenchHref('workbench', scope, draft.draft_id, 'draft')}>{draft.change_reason_code}</a>
            <span className="admin-subline">草稿 v{draft.draft_version} · 基準 v{draft.base_revision}</span></th>
          <td><code>{draft.author_id}</code></td>
          <td>{draftStates[draft.state]}</td><td>{draft.updated_at ? <DateTime value={draft.updated_at} /> : '—'}</td>
        </tr>)}</tbody>
      </DataTable> : drafts.data ? <EmptyState heading="h3" title="此範圍尚無發布草稿" /> : null}
      {before || drafts.data?.next_before_draft_id ? <div className="ag-actions ag-panel-body">
        {before ? <a href={page(undefined, beforeRevision)}>最新草稿</a> : null}
        {drafts.data?.next_before_draft_id ? <a href={page(drafts.data.next_before_draft_id, beforeRevision)}>較早的草稿</a> : null}
      </div> : null}
    </Panel> : null}
    <Panel title="發布紀錄" flush>
      <ReadFeedback resource={versions} label="發布紀錄" />
      {versions.data?.revisions.length ? <DataTable caption="發布紀錄">
        <thead><tr><th scope="col">版本</th><th scope="col">發布者</th><th scope="col">發布時間</th><th scope="col">異動原因</th></tr></thead>
        <tbody>{versions.data.revisions.map(revision => <tr key={revision.revision}>
          <th scope="row"><a href={workbenchHref('workbench', scope, String(revision.revision), 'revision')}>v{revision.revision}</a></th>
          <td><code>{revision.published_by}</code></td><td>{revision.published_at ? <DateTime value={revision.published_at} /> : '—'}</td>
          <td>{revision.change_reason_code}</td>
        </tr>)}</tbody>
      </DataTable> : versions.data ? <EmptyState title="此範圍尚無發布紀錄" heading="h3" /> : null}
      {beforeRevision || versions.data?.next_before_revision ? <div className="ag-actions ag-panel-body">
        {beforeRevision ? <a href={page(before)}>最新版本</a> : null}
        {versions.data?.next_before_revision ? <a href={page(before, versions.data.next_before_revision)}>較早的版本</a> : null}
      </div> : null}
    </Panel>
  </>;
}

function PublicationDraft({ id, api, target, current, canEdit, versionLoading, actor, onUpdate, onPublished }: {
  id: string; api: PublicationAPI; target: ReleaseTarget; current?: Revision; canEdit: boolean;
  actor?: string; versionLoading: boolean; onUpdate: () => void; onPublished: (revision: number) => void;
}) {
  const read = useAdminRead(useCallback(signal => api.draft(target, id, signal), [api, target, id]));
  const [editing, setEditing] = useState<Draft>();
  const [expected, setExpected] = useState<Draft>();
  const action = useAdminAction();
  const draft = read.data;
  const base = current?.revision ?? 0;
  const canChange = Boolean(canEdit && draft?.state !== 'published' && !read.loading && !read.error && !versionLoading);
  const staleBase = Boolean(draft && draft.base_revision !== base);
  const changed = Boolean(editing && draft && (expected ?? editing).draft_version !== draft.draft_version);
  const refresh = () => { read.reload(); onUpdate(); };
  const invoke = (operation: (signal: AbortSignal) => Promise<unknown>) => {
    void action.run(async () => {
      await operation(new AbortController().signal);
      refresh();
    });
  };
  return <Panel title="草稿與覆核" actions={<Button compact disabled={read.loading || action.busy} onClick={refresh}>重新整理</Button>}>
    <ReadFeedback resource={read} label="發布草稿" />
    {draft ? <>
      <dl className="workbench-facts">
        <div><dt>狀態</dt><dd><StatusBadge>{draftStates[draft.state]}</StatusBadge></dd></div>
        <div><dt>草稿版本</dt><dd>v{draft.draft_version}</dd></div>
        <div><dt>目前／基準版本</dt><dd>v{base}／v{draft.base_revision}</dd></div>
        <div><dt>提案人</dt><dd><code>{draft.author_id}</code></dd></div>
        <div><dt>異動原因</dt><dd><code>{draft.change_reason_code}</code></dd></div>
        {draft.published_revision ? <div><dt>已發布版本</dt><dd>
          <a href={workbenchHref('workbench', target, String(draft.published_revision), 'revision')}>v{draft.published_revision}</a>
        </dd></div> : null}
      </dl>
      {staleBase && draft.state !== 'published' ? <Notice message="發布基準已變更。確認目前與草稿的差異後，再更新基準和執行預檢。" /> : null}
      {draft.settings ? <details className="admin-details">
        <summary>比較目前與草稿目標</summary>
        <div className="workbench-compare">
          <section><h3>目前 v{base}</h3>{current?.settings ? <PublicationTargets settings={current.settings} /> : <p>尚無設定</p>}</section>
          <section><h3>草稿 v{draft.draft_version}</h3><PublicationTargets settings={draft.settings} /></section>
        </div>
      </details> : null}
      {draft.preflight ? <Preflight preview={draft.preflight} /> : null}
      {draft.review ? <p>覆核 {draft.review.reason_code === 'approved' ? '已核准' : '已駁回'} · <code>{draft.review.actor_id}</code>
        {' · '}<DateTime value={draft.review.at} /></p> : null}
      {action.error ? <Notice message={action.error} retry={refresh} retryLabel="重新讀取草稿與目前版本" /> : null}
      {canChange && !editing ? <div className="ag-actions">
        {draft.settings ? <Button disabled={action.busy} onClick={() => { setEditing(draft); setExpected(undefined); }}>編輯草稿</Button> : null}
        {staleBase ? <Button disabled={action.busy} onClick={() => invoke(signal => api.rebase(target, draft, base, signal))}>更新草稿基準</Button>
          : draft.state !== 'rejected' ? <Button disabled={action.busy}
            onClick={() => invoke(signal => api.preflight(target, draft, signal))}>執行預檢</Button> : null}
        {!staleBase && draft.preflight && draft.state === 'draft' && actor !== draft.author_id ? <>
          <Button disabled={action.busy || draft.preflight.blocked} onClick={() => invoke(signal => api.review(target, draft, 'approve', signal))}>核准草稿</Button>
          <Button disabled={action.busy} onClick={() => invoke(signal => api.review(target, draft, 'reject', signal))}>駁回草稿</Button>
        </> : null}
        {!staleBase && draft.preflight && !draft.preflight.blocked && draft.state !== 'rejected' &&
          (!draft.preflight.approval_required || draft.review?.reason_code === 'approved') ?
          <Button variant="primary" disabled={action.busy} onClick={() => invoke(async signal => {
            onPublished((await api.publish(target, draft, signal)).revision);
          })}>發布此版本</Button> : null}
      </div> : null}
      {canEdit && editing?.settings ? <>
        {changed ? <Notice message={`伺服器草稿已更新至 v${draft.draft_version}。上方顯示最新草稿，表單保留這次輸入。`}
          retry={canChange ? () => setExpected(draft) : undefined} retryLabel="用表單內容更新這個版本" /> : null}
        <PublicationEditor key={editing.draft_version} initial={editing.settings} reason={editing.change_reason_code}
          disabled={!canChange || changed} onConflict={refresh} onCancel={() => setEditing(undefined)} onSave={async (settings, reason) => {
            const saved = await api.save(target, { settings, change_reason_code: reason }, expected ?? editing, new AbortController().signal);
            read.replace(saved);
            setEditing(undefined);
          }} />
      </> : null}
    </> : null}
  </Panel>;
}

function PublicationRevision({ api, target, revision, currentRevision, canEdit, onRestore }: {
  api: PublicationAPI; target: ReleaseTarget; revision: number; currentRevision: number;
  canEdit: boolean; onRestore: (draft: Draft) => void;
}) {
  const result = useAdminRead(useCallback(signal => api.version(target, revision, false, signal), [api, target, revision]));
  const action = useAdminAction();
  const value = result.data;
  return <Panel title="版本內容">
    <ReadFeedback resource={result} label="發布版本" />
    {value && !result.error ? <>
      <p>發布者 <code>{value.published_by}</code>{value.published_at ? <> · <DateTime value={value.published_at} /></> : null}</p>
      {value.settings ? <PublicationTargets settings={value.settings} /> : null}
      {value.preflight ? <Preflight preview={value.preflight} /> : null}
      {value.review ? <p>覆核者 <code>{value.review.actor_id}</code> · <DateTime value={value.review.at} /></p> : null}
      {canEdit && value.settings && value.revision !== currentRevision ? <div className="ag-actions">
        <Button disabled={action.busy} onClick={() => {
          void action.run(async () => onRestore(await api.restore(target, revision, currentRevision, new AbortController().signal)));
        }}>用此版建立還原草稿</Button>
      </div> : null}
    </> : null}
    {action.error ? <Notice message={action.error} /> : null}
  </Panel>;
}

function Preflight({ preview }: { preview: ReleasePreflight }) {
  return <div className="ag-stack">
    <h3>預檢結果</h3>
    <p><StatusBadge tone={preview.blocked ? 'danger' : 'success'}>{preview.blocked ? '有阻擋項目' : '檢查通過'}</StatusBadge>
      {' · '}草稿 v{preview.draft_version}{preview.approval_required ? ' · 需要第二位具名管理者覆核' : ''}</p>
    {preview.target_checks?.length ? <DataTable caption="發布目標預檢">
      <thead><tr><th scope="col">目標</th><th scope="col">Agent</th><th scope="col">結果</th></tr></thead>
      <tbody>{preview.target_checks.map(check => <tr key={JSON.stringify([check.target.type, check.target.id, check.agent_id, check.field, check.reason_code])}>
        <th scope="row">{check.target.type === 'group' ? 'Group' : 'Agent'} <code>{check.target.id}</code></th>
        <td><code>{check.agent_id}</code></td>
        <td>{releaseReadinessLabel(check.reason_code)}{check.field ? <code className="admin-subline">{check.field}</code> : null}</td>
      </tr>)}</tbody>
    </DataTable> : null}
    {preview.changes?.length ? <details className="admin-details"><summary>查看 {preview.changes.length} 項設定差異</summary>
      <dl className="ag-stack">{preview.changes.map(change => <div key={change.field}>
        <dt><code>{change.field}</code></dt>
        <dd className="workbench-compare">
          <div><strong>目前</strong><pre className="resource-text">{JSON.stringify(change.before, null, 2) ?? '—'}</pre></div>
          <div><strong>草稿</strong><pre className="resource-text">{JSON.stringify(change.after, null, 2) ?? '—'}</pre></div>
        </dd>
      </div>)}</dl>
    </details> : null}
  </div>;
}

function PublicationTargets({ settings }: { settings: PublicationSettings }) {
  const groups = Object.entries(settings.groups);
  const agents = Object.entries(settings.agents);
  return groups.length || agents.length ? <div className="ag-stack">
    {groups.length ? <DataTable caption="發布 Group">
      <thead><tr><th scope="col">Group</th><th scope="col">調用狀態</th><th scope="col">策略</th><th scope="col">成員順序</th></tr></thead>
      <tbody>{groups.map(([id, group]) => <tr key={id}>
        <th scope="row"><code>{id}</code><MountSummary mounts={group.resources} /></th>
        <td><StatusBadge tone={group.disabled ? 'neutral' : 'active'}>{group.disabled ? '已停用' : '啟用中'}</StatusBadge></td>
        <td>{group.strategy === 'ordered' ? '依序備援' : '輪流分流'}</td>
        <td><ol className="workbench-members">{group.agent_ids.map(agent => <li key={agent}><code>{agent}</code></li>)}</ol></td>
      </tr>)}</tbody>
    </DataTable> : null}
    {agents.length ? <DataTable caption="發布 Agent">
      <thead><tr><th scope="col">Agent</th><th scope="col">發布入口</th><th scope="col">公司／分配版本</th></tr></thead>
      <tbody>{agents.map(([id, pin]) => <tr key={id}>
        <th scope="row"><code>{id}</code><MountSummary mounts={pin.resources} /></th>
        <td>{settings.direct_agent_ids.includes(id) ? '允許直呼' : '經 Group'}</td>
        <td>v{pin.company_revision}／v{pin.assignment_revision}</td>
      </tr>)}</tbody>
    </DataTable> : null}
  </div> : <p>目前沒有對外發布目標。</p>;
}

function mountLabel(mount: PublicationMount) {
  return mount.ref ? `${mount.ref.resource_id} v${mount.ref.revision}` : mount.private.name;
}

function MountSummary({ mounts }: { mounts?: PublicationMounts }) {
  return mounts ? <small className="admin-subline">
    {[mounts.harness ? `Harness ${mountLabel(mounts.harness)}` : '', ...(mounts.skills ?? []).map(mountLabel)].filter(Boolean).join('、')}
  </small> : null;
}

function EffectiveResourceLookup({ api, target, revision, canEvaluate }: {
  api: PublicationAPI; target: ReleaseTarget; revision: Revision; canEvaluate: boolean;
}) {
  const settings = revision.settings!;
  const choices: { target: PublicationTarget; members: string[] }[] = [
    ...settings.direct_agent_ids.map(id => ({ target: { type: 'agent' as const, id }, members: [id] })),
    ...Object.entries(settings.groups).filter(([, group]) => !group.disabled)
      .map(([id, group]) => ({ target: { type: 'group' as const, id }, members: group.agent_ids })),
  ];
  const [selection, setSelection] = useState(0);
  const [agent, setAgent] = useState('');
  const [result, setResult] = useState<EffectiveResources>();
  const choice = choices[selection] ?? choices[0];
  if (!choice) return null;
  const member = choice.members.includes(agent) ? agent : choice.members[0];
  return <div className="ag-stack">
    <AdminForm title="查閱目標的有效資源" submit="解析有效資源" onSave={async data => {
      setResult(undefined);
      const resolved = await api.resources(target, choice.target, field(data, 'agent'));
      setResult(resolved);
    }}>
      <div className="admin-filter-bar">
        <Field label="發布目標" required>{control => <select {...control} value={selection} onChange={event => {
          setSelection(Number(event.currentTarget.value));
          setResult(undefined);
        }}>
          {choices.map(({ target: item }, index) => <option key={`${item.type}/${item.id}`} value={index}>
            {item.type === 'group' ? 'Group' : 'Agent'} · {item.id}</option>)}
        </select>}</Field>
        <Field label="路徑上的 Agent" required>{control => <select {...control} name="agent" value={member} onChange={event => {
          setAgent(event.currentTarget.value);
          setResult(undefined);
        }}>
          {choice.members.map(id => <option key={id} value={id}>{id}</option>)}
        </select>}</Field>
      </div>
    </AdminForm>
    {result ? <div className="ag-stack">
      <p>發布 v{result.publication_revision} · <code>{result.agent_id}</code> · 公司 v{result.company_revision}／分配 v{result.assignment_revision}</p>
      <EffectiveManifest manifest={result.agent_resources} />
      {result.agent_resource_policy ? <PolicyResolutionView snapshot={result.agent_resource_policy} /> : null}
    </div> : null}
    {canEvaluate && member ? <div><a className="button secondary" href={evaluationHref(target, member, choice.target)}>試跑此目標的版本</a></div> : null}
  </div>;
}

function evaluationHref(scope: WorkbenchScope, agent: string, target: PublicationTarget, run?: string) {
  return adminHref('workbench', { id: agent, detail: 'evaluation', query: {
    ...workbenchScopeQuery(scope), target_type: target.type, target_id: target.id, run_id: run,
  } });
}

function PublicationEvaluation({ api, scope, agent, target, route }: {
  api: PublicationAPI; scope: ReleaseTarget; agent: string; target: PublicationTarget; route: AdminRoute;
}) {
  const [client] = useState(() => api.evaluation(scope, agent, target));
  return <div className="evaluation-page ag-stack">
    <DetailHeader title="專案發布版本試跑" id={agent} backHref={workbenchHref('workbench', scope)} backLabel="返回專案發布" />
    <Panel title="案例與版本比較">
      <p>{target.type === 'group' ? 'Group' : 'Agent'} <code>{target.id}</code> · 路徑上的 Agent <code>{agent}</code></p>
      <ScopedEvaluation api={client} governance={api} target={scope} scope={{
        project_id: scope.project_id!, workspace_id: scope.workspace_id!,
        project_name: scope.project_id!, workspace_name: scope.workspace_id!, can_run: true,
      }} runId={route.query.get('run_id') ?? ''} onRunSelect={run => {
        window.location.hash = evaluationHref(scope, agent, target, run || undefined);
      }} />
    </Panel>
  </div>;
}

function EffectiveManifest({ manifest }: { manifest: EffectiveResources['agent_resources'] }) {
  return manifest?.entries?.length ? <ul className="ag-stack workbench-resource-list">
    {manifest.entries.map((entry, index) => <li key={JSON.stringify([entry.kind, entry.source, entry.ref ?? entry.manual_id, index])}>
      <ResourceEntry entry={entry} />
    </li>)}
  </ul> : <p className="ag-hint">此紀錄沒有可顯示的資源清冊。</p>;
}

function EligibleModels({ request, workspace }: { request: AdminRequest; workspace: string }) {
  const api = useMemo(() => providerAPI(request), [request]);
  const models = useAdminRead(useCallback(signal => api.eligibleModels(workspace, signal), [api, workspace]));
  const empty = !models.error && models.data?.length === 0;
  const rudySource = useMemo(() => empty ? { reasonCode: 'no_eligible_models' } : undefined, [empty]);
  useRudyPageContext(rudySource);
  return <Panel title="Workspace 可用模型" flush actions={<Button compact onClick={models.reload} disabled={models.loading}>重新整理</Button>}>
    <ReadFeedback resource={models} label="Workspace 可用模型" />
    {models.data?.length ? <DataTable caption="可供 Agent 綁定的模型">
      <thead><tr><th scope="col">Provider ID</th><th scope="col">模型 ID</th></tr></thead>
      <tbody>{models.data.map(model => <tr key={JSON.stringify([model.provider_id, model.model_id])}>
        <td><code>{model.provider_id}</code></td><td><code>{model.model_id}</code></td>
      </tr>)}</tbody>
    </DataTable> : empty ? <EmptyState title="此 Workspace 沒有可用模型" heading="h3" action={<RudyEntry source={rudySource} />} /> : null}
  </Panel>;
}
