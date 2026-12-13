import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { formatAgentPrice } from '../agent-pricing';
import { configValueJSON, delegationKeys, delegationLabels, emptyAssignmentResources, emptyCatalogResources,
  noResourceDelegation } from '../agent-resources/agent-resource-config';
import type { AgentResourceRef, ManualAgentSkill } from '../agent-resources/agent-resource-config';
import { ManualSkillValues, ReferenceValues } from '../agent-resources/agent-resource-controls';
import { WorkspaceResourcePreview } from '../agent-resources/agent-resource-preview';
import { resourceProblemText } from '../agent-resources/agent-resources-api';
import { AdminError, describeAdminError } from '../api';
import { RemoteCatalogPanel, RemoteDetail } from '../remote-agent/remote-agent';
import type { AdminClient, AdminSession } from '../api';
import { WorkspaceAssignmentForm } from '../assignment-form';
import { CompanyAgentForm, modelRoutes } from '../company-agents';
import { AdminForm, DateTime, field, idHint, identifier, IdentifierList, Panel, ReadFeedback, TextField, useAdminRead } from '../components';
import { assignmentPlatformCaseRefs, PlatformCaseMountLinks, platformCaseProblem } from '../agent-resources/platform-case-links';
import { adminHref, agentSelectionHref, agentTaskHistoryHref, projectHref, scopeQuery, useRoute } from '../routes';
import type { AdminRoute } from '../routes';
import { hasScopedAction } from '../workbench/workbench-access';
import { sessionKey, workbenchAction, workbenchRoles } from '../workbench/workbench-auth';
import { DetailHeader } from '../workbench/workbench-shell';
import { AgentInspector } from './agent-inspector';
import { AgentWorkbench, clearAgentWorkbench } from './agent-workbench';
import { releaseAffectedWorkspaces, releaseReadinessLabel } from './model';
import type {
  EnterpriseResources, Governance, ReleaseConfig, ReleaseDiff, ReleaseDraft, ReleaseDrafts, ReleaseEditor,
  ReleasePreflight, ReleaseRevision, ReleaseTarget, ReleaseVersions,
} from './model';
import { useAccessRecovery } from './scoped-client';
import { AgentLifecycle, LifecycleValues, lifecycleFieldLabels, type AgentLifecycleSource } from './agent-lifecycle';
import { CompanyEvaluationEntry } from './agent-evaluation';
import './releases.css';

const draftLabels: Record<ReleaseDraft['state'], string> = {
  draft: '草稿', approved: '已核准', rejected: '已駁回', published: '已發布',
};

export function releaseHref(target: ReleaseTarget, draft?: string, revision?: number, returnTo?: string) {
  const { project_id: project, workspace_id: workspace, agent_id: id } = target;
  const query = { draft_id: draft, revision: revision?.toString(), return_to: returnTo };
  return project && workspace ? projectHref({ workspace_id: workspace, project_id: project }, 'agents', {
    agent_id: id, ...query, view: draft || query.revision ? undefined : 'release',
  }) : adminHref('company-agents', { id, query });
}

export function AuditRevision({ governance, target, revision, linked, session, onAccessLost }: {
  governance: Governance; target: ReleaseTarget; revision: number; linked: boolean; session: AdminSession; onAccessLost: () => void;
}) {
  const { agent_id: agent, project_id: project, workspace_id: workspace } = target;
  const canAudit = project && workspace
    ? hasScopedAction(session, { workspace_id: workspace, project_id: project }, 'audit.read', 'agent.write', 'release.publish', 'settings.read')
    : workbenchAction(session, 'audit.read') || workbenchAction(session, 'agent.write');
  const allowed = canAudit && Boolean(agent && Number.isSafeInteger(revision) && revision > 0 &&
    (!project || workspace) && (!linked || project));
  const read = useCallback((signal: AbortSignal) => governance.version({ agent_id: agent, project_id: project, workspace_id: workspace },
    revision, linked, signal), [governance, agent, project, workspace, revision, linked]);
  const result = useAdminRead(read, undefined, allowed);
  const denied = useAccessRecovery(allowed ? result.failure : new AdminError(404), onAccessLost);
  const comparisonId = useId();
  if (denied) return null;
  const version = result.data;
  const versionLifecycle = version?.lifecycle ?? companyReleaseSettings(version?.settings)?.lifecycle;
  return <>
    <DetailHeader title={`發布版本 ${revision}`} id={agent} idLabel="Agent ID" backLabel="返回稽核搜尋"
      backHref={adminHref('audit', { query: { ...scopeQuery(target), all: project ? undefined : '1', q: agent } })} />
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
        {versionLifecycle ? <LifecycleValues data={versionLifecycle} /> : null}
        {version.preflight ? <Preflight result={version.preflight} target={target} session={session} comparisonId={comparisonId}
          beforeExists={version.preflight.base_revision > 0} afterExists={!version.deleted} historical /> : <p className="ag-hint">此版本尚無預檢資料。</p>}
      </div>
    </Panel> : null}
  </>;
}

type Issue = { message: string; recovery?: 'conflict' | 'unknown' | 'forbidden'; platformCase?: ReturnType<typeof platformCaseProblem> };

const releaseAccessMessage = '目前無法存取這個頁面。請從已授權的 Project 或 Workspace 重新選擇。';

function revisionAuditHref(target: ReleaseTarget, revision: number) {
  return adminHref('audit', { id: target.agent_id, detail: 'revision', query: {
    ...scopeQuery(target), all: target.project_id ? undefined : '1', revision: String(revision),
  } });
}

function useReleaseAction(onAccessLost?: () => void) {
  const active = useRef<AbortController | null>(null);
  const [busy, setBusy] = useState(false);
  const [issue, setIssue] = useState<Issue>();
  useEffect(() => () => {
    active.current?.abort();
    active.current = null;
  }, []);

  async function run<T>(request: (signal: AbortSignal) => Promise<T>, apply: (result: T) => void, writing = true) {
    if (active.current) return;
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 15000);
    active.current = controller;
    setBusy(true);
    try {
      const result = await request(controller.signal);
      controller.signal.throwIfAborted();
      if (active.current !== controller) return;
      apply(result);
      setIssue(undefined);
    } catch (error) {
      if (active.current !== controller) return;
      const platformCase = platformCaseProblem(error);
      if (platformCase) {
        setIssue({ message: resourceProblemText(platformCase), platformCase });
      } else if (error instanceof AdminError && [401, 404].includes(error.status)) {
        setIssue({ message: releaseAccessMessage, recovery: 'forbidden' });
        if (onAccessLost) onAccessLost();
        else window.location.replace(adminHref('scope'));
      } else if (error instanceof AdminError && error.status === 403) {
        setIssue(previous => ({ message: '目前身分無法執行這項操作。可查看有權存取的版本，或請具名且有權限的管理者接手。',
          recovery: previous?.recovery ?? (writing ? 'forbidden' : undefined) }));
      } else if (writing && error instanceof AdminError && error.status === 409) {
        const message = error.code === 'version_conflict'
          ? '版本已變更。輸入仍保留，請重新讀取草稿與生效版本，再比對變更並重新預檢。'
          : '草稿狀態已變更。請重新讀取草稿與生效版本，再確認下一步。';
        setIssue({ message, recovery: 'conflict' });
      } else if (writing && (!(error instanceof AdminError) || error.status === 408 || error.status >= 500)) {
        setIssue({ message: '未收到異動結果。請先重新讀取草稿與生效版本，確認 Gateway 是否已處理。', recovery: 'unknown' });
      } else {
        setIssue(previous => ({ message: describeAdminError(error), recovery: previous?.recovery }));
      }
    } finally {
      clearTimeout(timeout);
      if (active.current === controller) {
        active.current = null;
        setBusy(false);
      }
    }
  }

  return { run, busy, issue };
}

function ReleaseIssue({ action, onRecover, label = '重新讀取發布狀態' }: {
  action: ReturnType<typeof useReleaseAction>; onRecover?: () => void; label?: string;
}) {
  if (!action.issue) return null;
  return <div className="notice release-issue">
    <p role="alert">{action.issue.message}</p>
    {action.issue.recovery && onRecover ? <Button compact disabled={action.busy} onClick={onRecover}>{label}</Button> : null}
  </div>;
}

type NewDraft = {
  target: ReleaseTarget; base: number;
} & ({ editor: ReleaseEditor; restored?: never } | { restored: ReleaseRevision; editor?: never });

function useDraftCreation(governance: Governance, actor: string | undefined, onCreated: (target: ReleaseTarget, draft: ReleaseDraft) => void,
  onAccessLost?: () => void) {
  const action = useReleaseAction(onAccessLost);
  const attempt = useRef<{ input: NewDraft; knownIds?: Set<string> }>(undefined);
  const [matches, setMatches] = useState<ReleaseDraft[]>([]);
  const [message, setMessage] = useState('');

  async function create(input: NewDraft) {
    if (action.issue?.recovery || matches.length) return;
    await action.run(async signal => {
      setMessage('');
      const pending: NonNullable<typeof attempt.current> = { input };
      attempt.current = pending;
      const before = await governance.drafts(input.target, signal);
      signal.throwIfAborted();
      pending.knownIds = new Set(before.drafts.map(draft => draft.draft_id));
      return input.restored
        ? governance.restore(input.target, input.restored.revision, input.base, signal)
        : governance.save(input.target, { ...input.editor, base_revision: input.base }, undefined, signal);
    }, draft => onCreated(input.target, draft));
  }

  function recover(onRead: (target: ReleaseTarget, versions: ReleaseVersions, drafts: ReleaseDrafts) => void) {
    const previous = attempt.current;
    if (!previous) return;
    const { input, knownIds } = previous;
    void action.run(signal => Promise.all([governance.versions(input.target, signal), governance.drafts(input.target, signal)]),
      ([versions, drafts]) => {
        onRead(input.target, versions, drafts);
        const found = action.issue?.recovery === 'unknown' && knownIds ? drafts.drafts.filter(draft =>
          !knownIds.has(draft.draft_id) && draft.author_id === actor && draft.base_revision === input.base && draft.draft_version === 1 &&
          (input.restored ? draft.restored_from_revision === input.restored.revision &&
            draft.change_reason_code === 'restore_previous_configuration' &&
            (input.restored.settings === undefined || configChanges(input.restored.settings, draft.settings).length === 0) :
            !draft.restored_from_revision && matchesEditor(draft, input.editor))) : [];
        if (found.length === 1) {
          onCreated(input.target, found[0]);
          return;
        }
        setMatches(found);
        setMessage(found.length ? '找到多筆符合的草稿。請開啟並確認要繼續的草稿。'
          : action.issue?.recovery === 'unknown' ? '已重讀發布狀態，尚未找到相符的新草稿。確認目標與版本後，可以再次儲存。'
            : '已讀取 Gateway 的最新發布狀態。請比對目前版本後再繼續。');
      }, false);
  }

  return { action, create, recover, matches, message, target: attempt.current?.input.target };
}

function CreationFeedback({ creation, onRecover, label }: {
  creation: ReturnType<typeof useDraftCreation>; onRecover: () => void; label?: string;
}) {
  const { action, matches, message, target } = creation;
  return <>
    <ReleaseIssue action={action} onRecover={onRecover} label={label} />
    {message ? <p role="status">{message}</p> : null}
    {target && matches.length ? <ul className="release-options">
      {matches.map(draft => <li key={draft.draft_id}><a href={releaseHref(target, draft.draft_id)}>{draft.draft_id}</a></li>)}
    </ul> : null}
  </>;
}

function CreateCompanyDraft({ governance, session, onAccessLost }: {
  governance: Governance; session: AdminSession; onAccessLost: () => void;
}) {
  const [existing, setExisting] = useState<ReleaseTarget>();
  const creation = useDraftCreation(governance, session.actor?.id, (target, draft) => {
    window.location.hash = releaseHref(target, draft.draft_id);
  }, onAccessLost);
  return <Panel title="建立公司 Agent">
    <div className="ag-stack">
      <CreationFeedback creation={creation} label="確認草稿是否已建立"
        onRecover={() => creation.recover((target, versions) => setExisting(versions.current_revision ? target : undefined))} />
      {existing ? <a href={releaseHref(existing)}>查看此公司 Agent 的生效版本與草稿</a> : null}
      <CompanyAgentForm request={governance.agentResourceRequest} release={{ editLifecycle: canEditLifecycle(session) }}
        onCancel={() => { window.location.hash = '#company-agents'; }}
        onSave={(id, settings, reason) => creation.create({
          target: { agent_id: id }, base: 0, editor: { settings, change_reason_code: reason },
        })} />
    </div>
  </Panel>;
}
type EditorProps = {
  draft?: ReleaseDraft;
  current?: ReleaseRevision;
  onSave: (editor: ReleaseEditor) => Promise<void>;
  onCancel: () => void;
};
type Editor = (props: EditorProps) => ReactNode;
type DraftPreview = (draft: ReleaseDraft, current?: ReleaseRevision) => ReactNode;

function releaseView(query: URLSearchParams) {
  if (query.has('draft_id')) return `draft:${query.get('draft_id')}`;
  if (query.has('revision')) return `revision:${query.get('revision')}`;
  return query.get('view') === 'release' ? 'release' : undefined;
}

function useWorkbenchRecovery(onAccessLost?: () => void) {
  return useCallback(() => {
    clearAgentWorkbench();
    onAccessLost?.();
  }, [onAccessLost]);
}

export function canReadAgentLifecycle(session: AdminSession) {
  return workbenchAction(session, 'agent.write') || workbenchAction(session, 'audit.read');
}

function canEditLifecycle(session: AdminSession) {
  return session.actor.kind === 'human' && workbenchAction(session, 'agent.write');
}

function companyReleaseSettings(settings?: ReleaseConfig | null) {
  return settings && 'capability' in settings ? settings : undefined;
}

function assignmentReleaseSettings(settings?: ReleaseConfig | null) {
  return settings && 'customization' in settings ? settings : undefined;
}

export function GovernedCatalog({ client, catalog, detail, governance, route, session, lifecycleFixtures, summary, showTaskHistory, onAccessLost }: {
  client?: AdminClient; catalog: NonNullable<EnterpriseResources['companyAgents']>; governance: Governance;
  detail?: EnterpriseResources['companyAgent'];
  lifecycleFixtures?: EnterpriseResources['lifecycleFixtures']; showTaskHistory?: boolean;
  route: AdminRoute; session: AdminSession; summary?: ReactNode; onAccessLost: () => void;
}) {
  const agents = useAdminRead(catalog);
  const recover = useWorkbenchRecovery(onAccessLost);
  const denied = useAccessRecovery(agents.failure, recover);
  const named = session.actor.kind === 'human' && workbenchAction(session, 'agent.write');
  const create = named && route.query.has('create') && !route.id;
  const selectedId = route.id || (create ? '' : route.agentId ?? '');
  const agent = agents.data?.find(candidate => candidate.id === selectedId);
  const remote = agent?.kind === 'remote';
  const remoteClient = session.actor.kind === 'human' && workbenchAction(session, 'platform.policy.write') ? client : undefined;
  const releaseOpen = Boolean(route.id && agents.data) && !remote;
  // Entering or leaving the release workbench can follow a publish in another session.
  const readDetail = useCallback((signal: AbortSignal) => detail!(selectedId, signal), [detail, selectedId, releaseOpen]);
  const agentDetail = useAdminRead(readDetail, undefined, Boolean(detail && agent && !remote && !lifecycleFixtures));
  const target = { agent_id: selectedId };
  const owner = sessionKey(session);
  const releaseKey = releaseOpen ? releaseView(route.query) ?? 'release' : undefined;
  const detailData = agentDetail.data;
  const lifecycle: AgentLifecycleSource = lifecycleFixtures ? { kind: 'fixture', data: lifecycleFixtures.get(selectedId) } : {
    kind: 'live', read: agentDetail.loading ? { state: 'loading' }
      : agentDetail.failure instanceof AdminError && agentDetail.failure.status === 403 ? { state: 'denied' }
      : agentDetail.error ? { state: 'failed', retry: agentDetail.reload }
      : !detailData?.lifecycle_supported ? { state: 'unavailable' }
      : !canReadAgentLifecycle(session) ? { state: 'denied' }
      : { state: 'ready', data: detailData.lifecycle ?? {}, revision: detailData.revision },
  };
  const createAction = named && !create ? <a className={`button ${selectedId ? 'secondary' : 'primary'}`}
    href={adminHref('company-agents', { query: { create: '1' } })}>建立 Agent 草稿</a> : undefined;

  if (denied) return null;
  return <>
    {!selectedId ? <PageHeader title="公司 Agent" description="管理 Agent 目錄、發布版本與 Workspace 分配。"
      actions={agents.data?.length !== 0 ? createAction : undefined} /> : null}
    {!selectedId ? summary : null}
    {!selectedId && !create && remoteClient ? <RemoteCatalogPanel client={remoteClient} session={session} onChanged={agents.reload} /> : null}
    {!named && !releaseKey ? <p className="ag-hint">請使用具名管理身分建立或發布草稿。</p> : null}
    {create ? <CreateCompanyDraft governance={governance} session={session} onAccessLost={recover} /> : null}
    <ReadFeedback resource={agents} label="公司 Agent" />
    <AgentWorkbench key={owner} owner={owner} scope="company" listTitle="公司 Agent 目錄" searchLabel="搜尋目錄 Agent"
      secondaryLabel="能力" emptyTitle="尚無已發布的公司 Agent" emptyAction={createAction}
      rows={agents.data?.map(item => ({ agent: item, revision: item.revision, secondary: <code>{item.capability}</code> }))}
      selectedId={selectedId} hrefFor={agentSelectionHref} releaseKey={releaseKey}
      inspector={selectedId ? <AgentInspector id={selectedId} agent={agent} backHref={agentSelectionHref()} backLabel="返回公司 Agent 目錄"
        taskHistoryHref={showTaskHistory && agent && !releaseKey ? agentTaskHistoryHref(agent.id) : undefined}
        releaseOpen={Boolean(releaseKey)} releaseHref={remote ? undefined : releaseKey ? agentSelectionHref(selectedId) : releaseHref(target)}>
        {remote && remoteClient ? <RemoteDetail key={selectedId} id={selectedId} client={remoteClient}
          session={session} onChanged={agents.reload} /> : null}
        {agent && !remote && !releaseKey ? <AgentLifecycle source={lifecycle}
          evaluation={lifecycle.kind === 'live' ? <CompanyEvaluationEntry agent={agent.id} session={session} /> : undefined} /> : null}
        {!agent && agents.data && !releaseKey ? <p>目前找不到這個 Agent。</p> : null}
      </AgentInspector> : undefined}
      release={releaseKey ? <ReleaseWorkbench key={selectedId} lifecycle={agent ? lifecycle : undefined}
        target={target} governance={governance} session={session}
        route={route} writable edit={agent || route.query.has('draft_id') ? props => {
          const settings = companyReleaseSettings(props.draft ? props.draft.settings : props.current?.settings);
          const values = settings ? { id: selectedId, ...settings } : agent;
          return values ? <CompanyAgentForm request={governance.agentResourceRequest} agent={values} release={{ reason: props.draft?.change_reason_code,
            editLifecycle: canEditLifecycle(session) && Boolean(values.lifecycle) }}
            onSave={(_, settings, reason) => props.onSave({ settings, change_reason_code: reason })} onCancel={props.onCancel} /> : null;
        } : undefined} onChanged={() => { agents.reload(); agentDetail.reload(); }} onAccessLost={recover} /> : undefined}
      listFooter={<details className="catalog-lookup"><summary>以 Agent ID 開啟版本與草稿</summary><AdminForm title="查詢版本與草稿" submit="開啟" onSave={async values => {
        window.location.hash = releaseHref({ agent_id: field(values, 'agent_id') });
      }}>
        <TextField label="查詢 Agent ID" name="agent_id" required {...identifier} />
      </AdminForm></details>} />
  </>;
}

export function GovernedAssignments({ resources, project, workspace, session, onAccessLost, canCustomize = true }: {
  resources: EnterpriseResources; project: string; workspace: string;
  session: AdminSession; onAccessLost?: () => void; canCustomize?: boolean;
}) {
  const route = useRoute();
  const read = useCallback((signal: AbortSignal) => resources.workspaceAgents!(workspace, project, signal), [resources, workspace, project]);
  const resource = useAdminRead(read);
  const recover = useWorkbenchRecovery(onAccessLost);
  const governance = resources.governance!;
  const scope = { workspace_id: workspace, project_id: project };
  const platform = workbenchAction(session, 'roles.assign', scope);
  const canAssign = platform && session.actor.kind === 'human';
  const selectedId = route.query.get('agent_id') ?? '';
  const selected = resource.data?.find(assignment => assignment.agent_id === selectedId);
  const [choosing, setChoosing] = useState(false);
  const target = { ...scope, agent_id: selectedId };
  const missing = Boolean(resource.data && !resource.error && selectedId && !selected && !platform);
  const denied = useAccessRecovery(resource.failure ?? (missing ? new AdminError(404) : undefined), recover);
  const releaseKey = selectedId ? releaseView(route.query) : undefined;
  const owner = sessionKey(session);
  const listScope = JSON.stringify([workspace, project]);
  const globalCatalog = workbenchAction(session, 'agent.write');
  const request = governance.agentResourceRequest;
  const readAgent = useCallback((signal: AbortSignal) => resources.companyAgent!(selectedId, signal), [resources, selectedId]);
  const catalogAgent = useAdminRead(readAgent, undefined,
    Boolean(request && globalCatalog && resources.companyAgent && releaseKey && resource.data && !selected));
  const company = selected?.agent ?? catalogAgent.data;
  const companyRevision = selected?.agent.revision;
  const sourceHref = companyRevision && hasScopedAction(session, scope, 'audit.read', 'agent.write', 'release.publish', 'settings.read')
    ? globalCatalog ? releaseHref({ agent_id: selectedId }, undefined, companyRevision)
      : adminHref('audit', { id: selectedId, detail: 'revision', query: { ...scopeQuery(scope), linked: '1', revision: String(companyRevision) } })
    : undefined;
  const canInspect = Boolean(selected || platform);
  const writable = platform || canCustomize && Boolean(selected?.allow_project_customization);
  const previewTarget = { project, workspace, agent: selectedId };
  const assignmentRevision = (current?: ReleaseRevision) => current ? current.deleted ? 0 : current.revision : selected ? selected.revision : 0;

  if (denied) return onAccessLost ? null : <Notice message={releaseAccessMessage} />;
  return <>
    <ReadFeedback resource={resource} label="Agent 分配" />
    <ReadFeedback resource={catalogAgent} label="公司 Agent" />
    <AgentWorkbench key={JSON.stringify([owner, listScope])} owner={owner} scope={listScope} listTitle="Workspace 已分配的 Agent"
      searchLabel="搜尋分配 Agent" revisionLabel="分配版本" secondaryLabel="專案自訂" emptyTitle="這個 Workspace 尚未分配 Agent"
      rows={resource.data?.map(assignment => ({ agent: assignment.agent, revision: assignment.revision,
        secondary: assignment.allow_project_customization ? '開放委派欄位' : '平台設定' }))}
      selectedId={selectedId} hrefFor={id => agentSelectionHref(id, scope)} releaseKey={releaseKey}
      inspector={selectedId ? <AgentInspector id={selectedId} agent={selected?.agent} assignment={selected} scope={{ project, workspace }}
        backHref={projectHref(scope, 'agents')} backLabel="返回 Agent 分配" sourceHref={sourceHref} request={request}
        taskHistoryHref={resources.taskAgentConfiguration && selected && !releaseKey ? agentTaskHistoryHref(selected.agent_id, scope) : undefined}
        readDrafts={writable} releaseOpen={Boolean(releaseKey)}
        releaseHref={canInspect ? releaseKey ? agentSelectionHref(selectedId, scope) : releaseHref(target) : undefined} /> : undefined}
      release={releaseKey && canInspect && resource.data ? <ReleaseWorkbench key={selectedId}
        target={target} governance={governance} session={session} route={route}
        writable={writable} onChanged={resource.reload} onAccessLost={onAccessLost ? recover : undefined}
        preview={request ? (draft, current) => {
          const settings = assignmentReleaseSettings(draft.settings);
          return settings ? <WorkspaceResourcePreview request={request} assignment={settings} label="草稿生效順序預覽"
            scope={{ ...previewTarget, agentRevision: company?.revision, assignmentRevision: assignmentRevision(current) }} /> : null;
        } : undefined}
        edit={writable ? ({ draft, current, onSave, onCancel }) => {
          const live = current?.deleted ? undefined : assignmentReleaseSettings(current?.settings) ?? selected;
          return <WorkspaceAssignmentForm title={platform ? `分配 ${selectedId}` : `編輯 ${selectedId} 的專案自訂`}
            submit="儲存草稿" mode={platform ? 'both' : 'customization'} target={previewTarget}
            request={request} agent={company} assignmentRevision={assignmentRevision(current)}
            live={live} initial={assignmentReleaseSettings(draft?.settings) ?? live}
            release={{ reason: draft?.change_reason_code }} onCancel={onCancel}
            onSave={(settings, reason) => onSave({ settings, change_reason_code: reason })} />;
        } : undefined} /> : undefined}
      listActions={canAssign ? <Button compact variant={selectedId ? 'secondary' : 'primary'} onClick={() => setChoosing(!choosing)}
        aria-expanded={choosing}>分配公司 Agent</Button> : undefined}
      listIntro={choosing && canAssign ? <div className="ag-panel-body">
        <AdminForm title="選擇要分配的公司 Agent" submit="開啟分配草稿" focusOnMount onCancel={() => setChoosing(false)}
          onSave={async values => {
            setChoosing(false);
            window.location.hash = releaseHref({ ...scope, agent_id: field(values, 'agent_id') });
          }}>
          <ReleaseScope target={{ ...scope, agent_id: '' }} />
          <TextField label="公司 Agent ID" name="agent_id" required hint={idHint} {...identifier} />
          {globalCatalog ? <a href={adminHref('company-agents')}>前往公司 Agent 目錄</a> : null}
        </AdminForm>
      </div> : undefined} />
  </>;
}

function ReleaseScope({ target, includeAgent = true }: { target: ReleaseTarget; includeAgent?: boolean }) {
  return <dl className="release-scope">
    {target.project_id ? <><div><dt>Project</dt><dd><code>{target.project_id}</code></dd></div>
      <div><dt>Workspace</dt><dd><code>{target.workspace_id}</code></dd></div></>
      : <div><dt>範圍</dt><dd>公司目錄</dd></div>}
    {includeAgent && target.agent_id ? <div><dt>Agent ID</dt><dd><code>{target.agent_id}</code></dd></div> : null}
  </dl>;
}

function ReleaseWorkbench({ lifecycle, target, governance, session, route, writable, edit, preview, onChanged, onAccessLost }: {
  target: ReleaseTarget; governance: Governance; session: AdminSession; route: AdminRoute;
  lifecycle?: AgentLifecycleSource; writable: boolean; edit?: Editor; preview?: DraftPreview; onChanged: () => void; onAccessLost?: () => void;
}) {
  const { agent_id: agent, project_id: project, workspace_id: workspace } = target;
  const [creating, setCreating] = useState<'edit' | 'remove'>();
  const [olderVersions, setOlderVersions] = useState<{ currentRevision: number; page: ReleaseVersions }>();
  const [olderDrafts, setOlderDrafts] = useState<ReleaseDrafts>();
  const selectedDraft = route.query.get('draft_id') || undefined;
  const returnTo = route.query.get('return_to');
  const inbox = returnTo === '#release-inbox' || returnTo?.startsWith('#release-inbox?') ? returnTo : undefined;
  const selectedRevision = Number(route.query.get('revision'));
  const listId = useId();
  const list = useRef<HTMLDivElement>(null);
  const returnFocus = useRef<string>(undefined);
  // Another administrator can publish between two draft links for the same target.
  const loadVersions = useCallback((signal: AbortSignal) => governance.versions({ agent_id: agent, project_id: project, workspace_id: workspace }, signal),
    [governance, agent, project, workspace, selectedDraft]);
  const loadDrafts = useCallback((signal: AbortSignal) => governance.drafts({ agent_id: agent, project_id: project, workspace_id: workspace }, signal),
    [governance, agent, project, workspace, selectedDraft]);
  const versions = useAdminRead(loadVersions);
  const drafts = useAdminRead(loadDrafts, undefined, writable);
  const denied = useAccessRecovery(versions.failure ?? (drafts.failure instanceof AdminError && drafts.failure.status === 404 ?
    drafts.failure : undefined), onAccessLost);
  const paging = useReleaseAction(onAccessLost);
  const restore = useDraftCreation(governance, session.actor?.id, openDraft, onAccessLost);
  const active = versions.data?.current_revision ?? 0;
  const current = versions.data?.revisions[0];
  const canWrite = writable && session.actor.kind === 'human';
  const platform = workbenchAction(session, 'roles.assign', target);
  const canRemove = Boolean(active && !current?.deleted && platform);
  const baseReady = Boolean(versions.data && !versions.loading && !versions.error);
  const viewingDraft = writable && Boolean(selectedDraft || creating);
  const draftPage = olderDrafts ?? drafts.data;
  const draftRows = new Map<string, ReleaseDraft>();
  for (const draft of drafts.data ? [...drafts.data.drafts, ...(olderDrafts?.drafts ?? [])] : []) {
    if (!draftRows.has(draft.draft_id)) draftRows.set(draft.draft_id, draft);
  }
  const versionPage = olderVersions?.currentRevision === active ? olderVersions.page : undefined;
  const versionCursor = (versionPage ?? versions.data)?.next_before_revision;
  const history = [...(versions.data?.revisions ?? []), ...(versionPage?.revisions ?? [])];
  const draftForbidden = drafts.failure instanceof AdminError && drafts.failure.status === 403;

  useEffect(() => {
    if (viewingDraft || drafts.loading || !returnFocus.current) return;
    (document.getElementById(returnFocus.current) ?? list.current)?.focus();
    returnFocus.current = undefined;
  }, [viewingDraft, drafts.loading]);

  function draftChanged() {
    setOlderDrafts(undefined);
    drafts.reload();
  }

  function openDraft(draftTarget: ReleaseTarget, draft: ReleaseDraft) {
    setOlderDrafts(undefined);
    setCreating(undefined);
    window.location.hash = releaseHref(draftTarget, draft.draft_id);
  }

  function adoptVersions(result: ReleaseVersions, draftPage?: ReleaseDrafts) {
    versions.replace(result);
    setOlderVersions(undefined);
    setOlderDrafts(undefined);
    if (draftPage) drafts.replace(draftPage);
    else drafts.reload();
    onChanged();
  }

  function published() {
    versions.reload();
    setOlderVersions(undefined);
    draftChanged();
    onChanged();
  }

  function closeDraft() {
    returnFocus.current = selectedDraft ? `${listId}-${selectedDraft}` : `${listId}-${creating}`;
    setCreating(undefined);
    if (selectedDraft) window.location.hash = releaseHref(target);
  }

  if (denied) return onAccessLost ? null : <Notice message={releaseAccessMessage} />;
  return <div className="release-workbench">
    {inbox ? <a className="admin-back" href={inbox}>返回待審收件匣</a> : null}
    <header className="release-target">
      <h2>{project ? 'Workspace 分配發布' : '公司 Agent 發布'}</h2>
      <ReleaseScope target={target} />
    </header>
    <ReadFeedback resource={versions} label="發布歷程" />
    {viewingDraft ? <DraftFlow lifecycle={lifecycle} key={selectedDraft ?? creating} id={selectedDraft}
      target={target} governance={governance} session={session} edit={edit} preview={preview} remove={creating === 'remove'} canRemove={canRemove}
      canWrite={canWrite} current={current} baseReady={baseReady} versionRead={versions.error ? 'failed' : versions.loading ? 'loading' : undefined}
      onDraftChanged={draftChanged} onCreated={openDraft}
      onPublished={published} onReadVersions={adoptVersions} onAccessLost={onAccessLost} onClose={closeDraft} /> : null}
    {selectedDraft && !writable ? <div className="release-feedback">
      <p role="alert">目前身分可查看分配版本。請由具名且有權限的管理者處理發布草稿。</p>
      <a href={releaseHref(target)}>查看此目標的發布歷程</a>
    </div> : null}
    <ReleaseIssue action={paging} />
    <div className="release-records">
      <div ref={list} tabIndex={-1}>
        <Panel title="發布草稿" actions={canWrite && edit && baseReady && !viewingDraft ? <div className="ag-actions">
          <Button id={`${listId}-edit`} compact variant="primary" onClick={() => setCreating('edit')}>建立變更草稿</Button>
          {canRemove ? <Button id={`${listId}-remove`} compact variant="danger-outline"
            onClick={() => setCreating('remove')}>建立移除草稿</Button> : null}
        </div> : undefined}>
          <div className="ag-stack">
            {draftForbidden ? <p role="alert">目前身分可查看發布歷程。請由有權限的管理者處理草稿。</p>
              : writable ? <ReadFeedback resource={drafts} label="發布草稿" /> : <p>此分配的發布由有權管理的角色處理。</p>}
            {writable && !canWrite ? <p className="ag-hint">請使用具名管理身分調整或發布草稿。</p> : null}
            {draftRows.size ? <ul className="release-options">
              {[...draftRows.values()].map(draft => <li key={draft.draft_id}>
                <a id={`${listId}-${draft.draft_id}`} href={releaseHref(target, draft.draft_id)}
                  aria-current={draft.draft_id === selectedDraft ? 'page' : undefined} onClick={() => setCreating(undefined)}>{draft.draft_id}</a>
                <span>{draftLabels[draft.state]} · 草稿第 {draft.draft_version} 版</span>
              </li>)}
            </ul> : drafts.data && !viewingDraft ? <p className="ag-hint">尚無草稿。</p> : null}
            {draftPage?.next_before_draft_id && drafts.data ? <div><Button compact disabled={paging.busy || drafts.loading}
              onClick={() => { void paging.run(signal => governance.drafts(target, signal, { before: draftPage.next_before_draft_id }),
                page => setOlderDrafts(previous => ({ ...page, drafts: [...(previous?.drafts ?? []), ...page.drafts] })), false); }}>
              載入較舊草稿
            </Button></div> : null}
          </div>
        </Panel>
      </div>
      <Panel title="發布歷程">
        <div className="ag-stack">
          <CreationFeedback creation={restore} label="確認回復草稿"
            onRecover={() => restore.recover((_, result, draftPage) => adoptVersions(result, draftPage))} />
          {history.length ? <ol className="release-history">
            {history.map(revision => <li key={revision.revision} aria-current={selectedRevision === revision.revision ? 'true' : undefined}>
              <div className="release-history-title">
                <strong>版本 {revision.revision}</strong>
                {active === revision.revision ? <StatusBadge tone={revision.deleted ? 'neutral' : 'success'}>
                  {revision.deleted ? '目前已移除' : '目前生效'}
                </StatusBadge> : revision.deleted ? <StatusBadge>移除版本</StatusBadge> : null}
                {revision.published_at ? <DateTime value={revision.published_at} /> : null}
              </div>
              {revision.published_by || revision.change_reason_code ? <p>
                <code>{revision.published_by}</code> <code>{revision.change_reason_code}</code>
              </p> : null}
              {revision.restored_from_revision != null ? <p>回復自版本 {revision.restored_from_revision}</p> : null}
              {(target.project_id ? hasScopedAction(session, target, 'audit.read', 'agent.write', 'release.publish')
                : workbenchAction(session, 'audit.read') || workbenchAction(session, 'agent.write'))
                ? <a href={revisionAuditHref(target, revision.revision)}>查看版本 {revision.revision} 稽核</a> : null}
              {canWrite && !revision.deleted && active !== revision.revision && (platform ||
                revision.settings && 'customization' in revision.settings && revision.settings.allow_project_customization)
                ? <div><Button compact disabled={!baseReady || restore.action.busy || Boolean(restore.action.issue?.recovery) || restore.matches.length > 0}
                  onClick={() => { void restore.create({ target, base: active, restored: revision }); }}>
                  從版本 {revision.revision} 建立回復草稿
                </Button></div> : null}
            </li>)}
          </ol> : versions.data ? <p className="ag-hint">目前沒有生效版本。</p> : null}
          {selectedRevision && history.some(item => item.revision === selectedRevision) ?
            <p className="ag-hint">目前選取版本 {selectedRevision}</p> : null}
          {versionCursor && versions.data ? <div><Button compact disabled={paging.busy || !baseReady}
            onClick={() => { void paging.run(signal => governance.versions(target, signal, { before: versionCursor }),
              page => setOlderVersions({ currentRevision: active,
                page: { ...page, revisions: [...(versionPage?.revisions ?? []), ...page.revisions] } }), false); }}>
            載入較舊版本
          </Button></div> : null}
        </div>
      </Panel>
    </div>
    {!viewingDraft && lifecycle ? <AgentLifecycle source={lifecycle} /> : null}
  </div>;
}

type Editing = { draft?: ReleaseDraft; removal: boolean };
type DraftAttempt =
  | { kind: 'save'; editor: ReleaseEditor; expectedVersion: number }
  | { kind: 'rebase'; base: number; expectedVersion: number }
  | { kind: 'preflight'; previous?: ReleasePreflight }
  | { kind: 'publish' };

function DraftFlow({ lifecycle, id, target, governance, session, edit, preview, remove, canRemove, canWrite, current, baseReady,
  versionRead, onDraftChanged, onCreated, onPublished, onReadVersions, onClose, onAccessLost }: {
  lifecycle?: AgentLifecycleSource; id?: string; target: ReleaseTarget; governance: Governance; session: AdminSession; edit?: Editor; preview?: DraftPreview;
  remove: boolean; canRemove: boolean; canWrite: boolean; current?: ReleaseRevision; baseReady: boolean;
  versionRead?: 'failed' | 'loading';
  onDraftChanged: () => void; onCreated: (target: ReleaseTarget, draft: ReleaseDraft) => void; onPublished: () => void;
  onReadVersions: (versions: ReleaseVersions, drafts?: ReleaseDrafts) => void; onClose: () => void; onAccessLost?: () => void;
}) {
  const { agent_id: agent, project_id: project, workspace_id: workspace } = target;
  const read = useCallback((signal: AbortSignal) => governance.draft({ agent_id: agent, project_id: project, workspace_id: workspace }, id!, signal),
    [governance, agent, project, workspace, id]);
  const resource = useAdminRead(read, undefined, Boolean(id));
  const forbidden = resource.failure instanceof AdminError && resource.failure.status === 403;
  const operation = useReleaseAction(onAccessLost);
  const creation = useDraftCreation(governance, session.actor?.id, onCreated, onAccessLost);
  const [editing, setEditing] = useState<Editing | undefined>(() => id ? undefined : { removal: remove });
  const [editedByActor, setEditedByActor] = useState(false);
  const [reviewDenied, setReviewDenied] = useState(false);
  const [recheck, setRecheck] = useState(false);
  const [notice, setNotice] = useState('');
  const [publication, setPublication] = useState<ReleaseRevision>();
  const [localCandidate, setLocalCandidate] = useState<ReleaseEditor>();
  const attempt = useRef<DraftAttempt>(undefined);
  const heading = useRef<HTMLHeadingElement>(null);
  const focused = useRef(false);
  const comparisonId = useId();
  const draft = resource.data;
  const platformCase = operation.issue?.platformCase ?? creation.action.issue?.platformCase;
  const base = current?.revision ?? 0;
  const proof = draft?.preflight?.draft_id === draft?.draft_id && draft?.preflight?.draft_version === draft?.draft_version &&
    draft?.preflight?.base_revision === draft?.base_revision ? draft?.preflight : undefined;
  const reviewer = draft?.review?.draft_version === draft?.draft_version &&
    (!draft?.review?.preflight_id || draft.review.preflight_id === proof?.preflight_id) ? draft?.review : undefined;
  const approved = draft?.state === 'approved' && Boolean(reviewer || !draft.review);
  const author = Boolean(session.actor && session.actor.id === draft?.author_id);
  const reviewable = Boolean(canWrite && !author && !editedByActor && !reviewDenied &&
    (project ? workbenchAction(session, 'release.publish', target) || workbenchAction(session, 'agent.write', target) : workbenchAction(session, 'roles.assign')));
  const blocked = Boolean(proof?.blocked);
  const released = draft?.state === 'published';
  const publishedRevision = released ? draft.published_revision : undefined;
  const loadPublication = useCallback((signal: AbortSignal) =>
    governance.version({ agent_id: agent, project_id: project, workspace_id: workspace }, publishedRevision!, false, signal),
  [governance, agent, project, workspace, publishedRevision]);
  const publishedRecord = useAdminRead(loadPublication, undefined, Boolean(publishedRevision && !publication && current?.revision !== publishedRevision));
  const accessFailure = resource.failure ?? publishedRecord.failure;
  const denied = useAccessRecovery(accessFailure instanceof AdminError && accessFailure.status === 404 ? accessFailure : undefined, onAccessLost);
  const currentBase = baseReady && draft?.base_revision === base;
  const locked = (id ? operation.busy || Boolean(operation.issue?.recovery) :
    creation.action.busy || Boolean(creation.action.issue?.recovery) || creation.matches.length > 0) ||
    !baseReady || Boolean(resource.error || resource.loading);
  const removal = remove || draft?.settings === null;
  const authoring = canWrite && (removal ? canRemove : Boolean(edit));
  const canReview = Boolean(proof && !recheck && currentBase && draft?.state === 'draft' && (proof.approval_required || blocked));
  const canPublish = Boolean(proof && !recheck && currentBase && draft?.state !== 'rejected' && !released &&
    !blocked && (!(proof.approval_required || draft?.state === 'approved') || approved));
  const shownProof = released || currentBase && !recheck ? proof : undefined;
  const affected = shownProof ? releaseAffectedWorkspaces(shownProof.affected_workspaces) : undefined;
  const impactRead = resource.error || versionRead === 'failed' ? 'failed'
    : resource.loading || versionRead === 'loading' ? 'loading'
    : operation.issue && attempt.current?.kind === 'preflight' ? 'preflight-failed' : undefined;

  useEffect(() => {
    if (!draft || focused.current) return;
    focused.current = true;
    heading.current?.focus();
  }, [draft]);

  async function save(editor: ReleaseEditor) {
    if (locked) return;
    if (!draft) {
      await creation.create({ target, editor, base });
      return;
    }
    await operation.run(signal => {
      attempt.current = { kind: 'save', editor, expectedVersion: draft.draft_version };
      return governance.save(target, editor, draft, signal);
    }, finishSave);
  }

  function finishSave(result: ReleaseDraft) {
    attempt.current = undefined;
    resource.replace(result);
    setEditedByActor(true);
    setLocalCandidate(undefined);
    setEditing(undefined);
    setNotice('已儲存草稿，請執行預檢。');
    setRecheck(false);
    onDraftChanged();
  }

  function reconcile() {
    if (!id) return;
    const pending = attempt.current;
    const recovery = operation.issue?.recovery;
    void operation.run(async signal => {
      const [latest, versions] = await Promise.all([
        governance.draft(target, id, signal).catch((error: unknown) => {
          if (error instanceof AdminError && error.status === 403 && !signal.aborted) resource.reload();
          throw error;
        }),
        governance.versions(target, signal),
      ]);
      const publishedRevision = latest.published_revision;
      const revision = publishedRevision ? versions.revisions.find(item => item.revision === publishedRevision) ??
        await governance.version(target, publishedRevision, false, signal) : undefined;
      return { latest, versions, revision };
    }, ({ latest, versions, revision }) => {
      resource.replace(latest);
      onReadVersions(versions);
      setPublication(revision);
      const saveConfirmed = recovery === 'unknown' && pending?.kind === 'save' && latest.draft_version > pending.expectedVersion &&
        matchesEditor(latest, pending.editor);
      if (latest.state === 'published') {
        setEditing(undefined);
        setLocalCandidate(undefined);
      } else if (saveConfirmed) {
        setEditing(undefined);
        setLocalCandidate(undefined);
        setEditedByActor(true);
      } else if (pending?.kind === 'save') {
        setLocalCandidate(pending.editor);
      }
      if (recovery === 'unknown' && pending?.kind === 'rebase' && latest.draft_version > pending.expectedVersion &&
        latest.base_revision === pending.base) setEditedByActor(true);
      const unchangedProof = pending?.kind === 'preflight' && pending.previous?.preflight_id === latest.preflight?.preflight_id;
      if (recovery !== 'forbidden') {
        setRecheck(recovery === 'conflict' || recovery === 'unknown' && (!latest.preflight || unchangedProof || pending?.kind === 'publish'));
      }
      attempt.current = undefined;
      setNotice(saveConfirmed ? '已確認草稿儲存。請執行預檢。' :
        recovery === 'unknown' && pending?.kind === 'publish' && latest.state !== 'published' ?
          '已重讀發布狀態，草稿尚未發布。請重新預檢後再確認是否發布。' : '已讀取 Gateway 的最新發布狀態。');
    }, false);
  }

  function runPreflight(candidate: ReleaseDraft) {
    void operation.run(signal => {
      attempt.current = { kind: 'preflight', previous: candidate.preflight };
      return governance.preflight(target, candidate, signal);
    }, result => {
      attempt.current = undefined;
      const changed = result.draft_version !== candidate.draft_version;
      resource.replace({ ...candidate, draft_version: result.draft_version, preflight: result,
        state: changed ? 'draft' : candidate.state, review: changed ? undefined : candidate.review,
        reviewer_id: changed ? undefined : candidate.reviewer_id });
      setRecheck(false);
      setNotice(changed ? `預檢已更新為草稿第 ${result.draft_version} 版。請依當版結果繼續。` :
        result.blocked ? '預檢完成，有阻擋項目。' : '預檢完成。');
      onDraftChanged();
    });
  }

  function review(candidate: ReleaseDraft, decision: 'approve' | 'reject') {
    void operation.run(signal => governance.review(target, candidate, decision, signal).catch((error: unknown) => {
      if (error instanceof AdminError && error.status === 403 && !signal.aborted) setReviewDenied(true);
      throw error;
    }), result => {
      resource.replace(result);
      setNotice(decision === 'approve' ? '已核准這個草稿版本。' : '已駁回這個草稿版本。');
      onDraftChanged();
    });
  }

  function publish(candidate: ReleaseDraft) {
    void operation.run(signal => {
      attempt.current = { kind: 'publish' };
      return governance.publish(target, candidate, signal);
    }, revision => {
      attempt.current = undefined;
      resource.replace({ ...candidate, state: 'published', published_revision: revision.revision });
      setPublication(revision);
      setNotice('');
      onPublished();
    });
  }

  function rebase(candidate: ReleaseDraft) {
    void operation.run(signal => {
      attempt.current = { kind: 'rebase', base, expectedVersion: candidate.draft_version };
      return governance.rebase(target, candidate, base, signal);
    }, result => {
      attempt.current = undefined;
      resource.replace(result);
      setEditedByActor(true);
      setRecheck(false);
      setNotice('已更新草稿基準，請重新預檢。');
      onDraftChanged();
    });
  }

  function startEditing(candidate: ReleaseDraft) {
    setEditing({ draft: candidate, removal });
    setLocalCandidate(undefined);
    setNotice('');
  }

  function cancelEdit() {
    if (!id) onClose();
    else {
      setEditing(undefined);
      setLocalCandidate(undefined);
      attempt.current = undefined;
      heading.current?.focus();
    }
  }

  if (denied) return onAccessLost ? null : <Notice message={releaseAccessMessage} />;
  if (forbidden) return <div className="release-feedback">
    <p role="alert">目前身分無法查看此草稿。可查看此目標的發布歷程，或請有權限的管理者接手。</p>
    <Button compact onClick={onClose}>返回發布草稿</Button>
  </div>;

  const publishedVersion = publication ?? (current?.revision === publishedRevision ? current : publishedRecord.data);
  const currentPricing = current?.settings && 'pricing' in current.settings ? current.settings.pricing : undefined;
  const draftPricing = draft?.settings && 'pricing' in draft.settings ? draft.settings.pricing : undefined;
  return <section className="release-draft" aria-labelledby={`${comparisonId}-title`}>
    <header className="release-draft-header">
      <div>
        <h2 id={`${comparisonId}-title`} ref={heading} tabIndex={-1}>{draft
          ? <>草稿 <code className="release-draft-id">{draft.draft_id}</code></> : id ? '發布審閱' : '建立發布草稿'}</h2>
        {draft ? <p className="release-meta">
          <StatusBadge tone={draft.state === 'approved' || released ? 'success' : draft.state === 'rejected' ? 'danger' : 'neutral'}>{draftLabels[draft.state]}</StatusBadge>
          <span>草稿第 {draft.draft_version} 版</span><span>基準版本 {draft.base_revision}</span>
        </p> : <p>基準版本 {baseReady ? base : '讀取中'}</p>}
      </div>
      <Button compact variant="quiet" disabled={operation.busy || creation.action.busy} onClick={onClose}>返回發布草稿</Button>
    </header>
    <ReadFeedback resource={resource} label="草稿" />
    <ReleaseIssue action={operation} onRecover={reconcile} />
    <CreationFeedback creation={creation} onRecover={() => creation.recover((_, result, draftPage) => onReadVersions(result, draftPage))} />
    {platformCase && workspace && project ?
      <PlatformCaseMountLinks scope={{ workspace_id: workspace, project_id: project }} problem={platformCase}
        refs={assignmentPlatformCaseRefs(assignmentReleaseSettings(draft?.settings)?.customization.agent_resources)} /> : null}
    {notice && !operation.issue ? <p role="status" className={shownProof?.blocked ? 'release-warning' : 'admin-success'}>{notice}</p> : null}
    {draft?.restored_from_revision != null ? <p>回復自版本 {draft.restored_from_revision}{released ? '。' : '，發布後會取得新的版本。'}</p> : null}
    {removal ? <p>此草稿會移除目前的生效設定。</p> : null}
    {released && publishedRevision != null ? <>
      <ReadFeedback resource={publishedRecord} label="發布結果" />
      <PublishedResult revision={publishedRevision} version={publishedVersion} draft={draft} target={target} session={session} />
    </> : null}
    {draft || editing ? <div className="release-review">
      <div className="release-comparison">
        {draftPricing && !released ? <section className="release-surface" aria-labelledby={`${comparisonId}-pricing`}>
          <h3 id={`${comparisonId}-pricing`}>每筆成功任務費率</h3>
          <dl className="release-check-values">
            <div><dt>目前費率</dt><dd>{!baseReady ? '待確認' : currentPricing ? formatAgentPrice(currentPricing)
              : current && !current.deleted ? '未回報' : '尚無生效設定'}</dd></div>
            <div><dt>草稿費率</dt><dd>{formatAgentPrice(draftPricing)}</dd></div>
          </dl>
        </section> : null}
        {localCandidate && draft ? <div className="release-feedback">
          <h3>本地輸入與最新草稿</h3>
          <p>目前是草稿第 {draft.draft_version} 版。請確認下列差異後再儲存，儲存後需重新預檢。</p>
          <p>變更原因 <code>{draft.change_reason_code}</code> ／ <code>{localCandidate.change_reason_code}</code></p>
          <ReleaseComparison changes={configChanges(draft.settings, editorSettings(localCandidate, draft))} caption="本地輸入與最新草稿"
            beforeLabel="最新草稿" afterLabel="本地輸入" beforeExists={draft.settings != null} afterExists={localCandidate.settings != null} />
        </div> : null}
        {draft && shownProof ? <Preflight result={shownProof} target={target} session={session} comparisonId={comparisonId}
          historical={released} beforeExists={released ? shownProof.base_revision > 0 : Boolean(current && !current.deleted)}
          afterExists={draft.settings != null} showInstructions /> : draft && !released ? <section className="release-surface">
          <h3>設定比對</h3>
          <p className="ag-hint">目前版本 {base}／草稿第 {draft.draft_version} 版</p>
          {baseReady && (current?.settings !== undefined || !current || current.deleted) ?
            <ReleaseComparison changes={configChanges(current?.settings, draft.settings)} caption="目前設定與草稿"
              beforeExists={Boolean(current && !current.deleted)} afterExists={draft.settings != null} />
            : <p className="ag-hint">生效設定未能讀取。取得可用版本後可比對草稿。</p>}
        </section> : null}
        {draft && currentBase && !released && !editing ? preview?.(draft, current) : null}
        {editing && canWrite && !released && (!id || draft) ? <section className="release-surface">
          <fieldset className="release-editor-frame" disabled={locked} aria-label="草稿設定">
            {editing.removal ? <AdminForm title="移除生效設定" submit="儲存移除草稿" danger focusOnMount onCancel={cancelEdit}
              onSave={data => save({ settings: null, change_reason_code: field(data, 'change_reason_code') })}>
              <p>發布後，新任務將無法使用此項設定。</p>
              <TextField label="變更原因代碼" name="change_reason_code" required defaultValue={editing.draft?.change_reason_code} {...identifier} />
            </AdminForm> : edit?.({ draft: editing.draft, current, onSave: save, onCancel: cancelEdit })}
          </fieldset>
        </section> : null}
      </div>
      <aside className="release-decision release-surface" aria-labelledby={`${comparisonId}-decision`}>
        <h3 id={`${comparisonId}-decision`}>審閱與發布</h3>
        <ReleaseScope target={target} includeAgent={false} />
        <dl className="release-meta-list">
          <div><dt>生效版本</dt><dd>{baseReady ? base || '尚無生效版本' : '待確認'}</dd></div>
          {draft ? <>
            <div><dt>草稿版本</dt><dd>{draft.draft_version}（基準 {draft.base_revision}）</dd></div>
            <div><dt>作者</dt><dd><code>{draft.author_id ?? '未回報'}</code></dd></div>
            <div><dt>變更原因</dt><dd><code>{draft.change_reason_code}</code></dd></div>
            <div><dt>預檢</dt><dd>{shownProof ? <>
              {blocked ? '有阻擋項目' : '已完成'} <DateTime value={shownProof.at} />
            </> : proof || recheck ? '需要重新預檢' : '尚未預檢'}</dd></div>
            {shownProof ? <div><dt>影響範圍</dt><dd>{affected ? affectedLabel(affected) : '未知'}</dd></div> : null}
            <div><dt>審查</dt><dd>{draft.state === 'approved' && !shownProof ? '核准待重新確認'
              : draft.state === 'approved' || draft.state === 'rejected' ? draftLabels[draft.state]
              : released ? (reviewer || draft.reviewer_id ? '已核准' : '已發布')
              : canReview && !blocked ? '待核准' : shownProof && !shownProof.approval_required ? '可直接發布' : '待確認'}
              {reviewer || draft.reviewer_id ? <span className="release-reviewer">
                <code>{reviewer?.actor_id ?? draft.reviewer_id}</code>{reviewer?.actor_role ? ` · ${(workbenchRoles as Record<string, string>)[reviewer.actor_role] ?? reviewer.actor_role}` : null}
                {reviewer?.at ? <><br /><DateTime value={reviewer.at} /></> : null}
              </span> : null}
            </dd></div>
          </> : null}
        </dl>
        {draft && !released && baseReady && !currentBase ? <div className="release-feedback">
          <p>生效版本已更新為 {base}。比對目前設定後，更新草稿基準再預檢。</p>
          {authoring ? <Button compact variant="primary" disabled={locked} onClick={() => rebase(draft)}>更新草稿基準</Button> : null}
        </div> : null}
        {draft?.state === 'rejected' && !editing ? <p>請編輯並儲存新草稿版本後再預檢。</p> : null}
        {shownProof?.blocked && !released ? <Button compact onClick={() => {
          const checks = document.getElementById(`${comparisonId}-checks`);
          if (checks instanceof HTMLDetailsElement) checks.open = true;
          document.getElementById(`${comparisonId}-blocked`)?.focus();
        }}>查看阻擋項目</Button> : null}
        {canReview && !reviewable && !blocked ? <p>此草稿須由未參與編輯的另一位具名管理者審查。</p> : null}
        {draft && canWrite && !editing && !released ? <div className="release-actions">
          {canPublish ? <Button variant="primary" disabled={locked} onClick={() => publish(draft)}>發布草稿</Button> : null}
          {canReview && reviewable && !blocked ? <Button variant="primary" disabled={locked}
            onClick={() => review(draft, 'approve')}>核准草稿</Button> : null}
          <Button compact variant={!canPublish && (!canReview || !reviewable || blocked) && currentBase ? 'primary' : 'secondary'}
            disabled={locked || draft.state === 'rejected' || !currentBase} onClick={() => runPreflight(draft)}>預檢差異</Button>
          {canReview && reviewable ? <Button compact variant="danger-outline" disabled={locked}
            onClick={() => review(draft, 'reject')}>駁回草稿</Button> : null}
          {authoring ? <Button compact disabled={locked} onClick={() => startEditing(draft)}>編輯草稿</Button> : null}
        </div> : null}
      </aside>
    </div> : null}
    {lifecycle ? <AgentLifecycle source={lifecycle} draft={draft} currentRevision={baseReady ? base : undefined}
      impactRead={impactRead} recheck={recheck || operation.issue?.recovery === 'conflict'} /> : null}
  </section>;
}

function PublishedResult({ revision, version, draft, target, session }: {
  revision: number; version?: ReleaseRevision; draft: ReleaseDraft; target: ReleaseTarget; session: AdminSession;
}) {
  const canAudit = target.project_id
    ? hasScopedAction(session, target, 'audit.read', 'agent.write', 'release.publish')
    : workbenchAction(session, 'audit.read') || workbenchAction(session, 'agent.write');
  return <section className="release-published">
    <p role="status"><strong>版本 {revision} 已發布。</strong></p>
    <dl className="release-scope">
      <div><dt>發布者</dt><dd><code>{version?.published_by ?? '未回報'}</code></dd></div>
      <div><dt>發布時間</dt><dd><DateTime value={version?.published_at} /></dd></div>
    </dl>
    {canAudit ? <a href={revisionAuditHref(target, revision)}>查看發布稽核</a> : null}
    {!target.project_id && draft.settings && workbenchAction(session, 'agent.write') ? <div className="release-next">
      <p>選擇 Project 與 Workspace，再以這個 Agent 建立分配草稿。</p>
      <a href={adminHref('projects')}>前往 Workspace 分配</a>
    </div> : null}
  </section>;
}

const diffLabels: Record<string, string> = {
  name: '名稱', enabled: '啟用', capability: '能力', provider_id: 'Provider ID', model_id: '模型 ID', model_route: '模型路由', model_requests: '模型請求上限',
  tools: '工具白名單', skills: '核准 Skill', pricing: '計價設定', 'pricing.kind': '計價方式',
  'pricing.amount_minor': '費率金額（最小貨幣單位）', 'pricing.currency': '幣別', allow_project_customization: '允許 Project 自訂',
  'customization.skills': 'Workspace Skill', deleted: '移除設定',
  'agent_resources.harness_refs': '平台 Harness 引用',
  'agent_resources.allowed_harness_refs': '允許選用的 Harness',
  'agent_resources.required_skill_refs': '必要平台 Skill',
  'agent_resources.allowed_skill_refs': '允許選用的平台 Skill',
  'agent_resources.default_skill_refs': '預設平台 Skill',
  'customization.agent_resources.harness_refs': 'Workspace Harness 引用',
  'customization.agent_resources.platform_skill_refs': '選用的平台 Skill',
  'customization.agent_resources.project_skill_refs': 'Project Skill 引用',
  ...Object.fromEntries(delegationKeys.map(key => [`agent_resource_delegation.${key}`, `委派 · ${delegationLabels[key]}`])),
  ...lifecycleFieldLabels,
};
const privateDiffs: Record<string, string> = {
  harness: '平台 Harness', 'customization.domain_instructions': '領域指示',
  'customization.agent_resources.manual_harness': 'Workspace 手寫 Harness',
  'agent_resources.manual_skills': '公司手寫 Skill',
  'customization.agent_resources.manual_skills': 'Workspace 手寫 Skill',
};
const numericDiffFields = new Set(['model_requests', 'pricing.amount_minor']);
const platformSkillField = 'customization.agent_resources.platform_skill_refs';

function resourceDiffFields(prefix: string, settings?: object) {
  return Object.fromEntries(Object.entries(settings ?? {}).map(([key, value]) => [`${prefix}.${key}`, value]));
}

const resourceDiffDefaults: Record<string, unknown> = {
  ...resourceDiffFields('agent_resources', emptyCatalogResources),
  ...resourceDiffFields('agent_resource_delegation', noResourceDelegation),
  ...resourceDiffFields('customization.agent_resources', emptyAssignmentResources),
};

function sameDiffValue(field: string, before: unknown, after: unknown) {
  const fallback = resourceDiffDefaults[field] ?? null;
  return configValueJSON(before ?? fallback) === configValueJSON(after ?? fallback);
}

function configFields(settings?: ReleaseConfig | null): Record<string, unknown> {
  if (!settings) return {};
  if ('customization' in settings) return {
    allow_project_customization: settings.allow_project_customization,
    'customization.domain_instructions': settings.customization.domain_instructions,
    'customization.skills': settings.customization.skills === null ? null : [...new Set(settings.customization.skills)].sort(),
    ...resourceDiffFields('agent_resource_delegation', settings.agent_resource_delegation),
    ...resourceDiffFields('customization.agent_resources', settings.customization.agent_resources),
  };
  const { name, enabled, capability, provider_id, model_id, model_route, model_requests, tools, harness, skills, pricing, lifecycle } = settings;
  return {
    name, enabled, capability, provider_id, model_id, model_route, model_requests: String(model_requests),
    tools: [...new Set(tools)].sort(), harness, skills: [...new Set(skills)].sort(),
    'pricing.kind': pricing.kind, 'pricing.amount_minor': String(pricing.amount_minor), 'pricing.currency': pricing.currency,
    'lifecycle.owner_actor_id': lifecycle?.owner_actor_id ?? null,
    'lifecycle.purpose': lifecycle?.purpose ?? null,
    ...resourceDiffFields('agent_resources', settings.agent_resources),
  };
}

function configChanges(before?: ReleaseConfig | null, after?: ReleaseConfig | null): ReleaseDiff[] {
  const first = configFields(before);
  const second = configFields(after);
  return [...new Set([...Object.keys(first), ...Object.keys(second)])].flatMap(field =>
    sameDiffValue(field, first[field], second[field]) ? [] : [{ field, before: first[field], after: second[field] }]);
}

function editorSettings(editor: ReleaseEditor, draft: ReleaseDraft): ReleaseConfig | null {
  const settings = companyReleaseSettings(editor.settings);
  const inherited = companyReleaseSettings(draft.settings)?.lifecycle;
  if (!settings || !inherited) return editor.settings;
  return { ...settings, lifecycle: { ...inherited, ...settings.lifecycle } };
}

function matchesEditor(draft: ReleaseDraft, editor: ReleaseEditor) {
  return draft.change_reason_code === editor.change_reason_code && configChanges(draft.settings, editorSettings(editor, draft)).length === 0;
}

function diffValue(value: unknown, field: string, exists = false): ReactNode {
  if (Object.hasOwn(lifecycleFieldLabels, field) && value == null) return '未設定';
  if (value == null) return exists && field === 'customization.skills' ? '繼承公司 Skill'
    : exists && field === platformSkillField ? '繼承平台預設' : '—';
  if (field === 'lifecycle.purpose' && typeof value === 'string') return <span className="agent-lifecycle-purpose">{value}</span>;
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (Object.hasOwn(privateDiffs, field) && typeof value === 'string') {
    return value ? <details className="release-instructions">
      <summary>查看內容</summary><p>{value}</p>
    </details> : '未設定';
  }
  if (Array.isArray(value) && field.endsWith('.manual_skills')) return <ManualSkillValues value={value as ManualAgentSkill[]} />;
  if (Array.isArray(value) && field.endsWith('_refs')) return value.length || field !== platformSkillField
    ? <ReferenceValues value={value as AgentResourceRef[]} /> : '明確選用零個選用版本';
  if (Array.isArray(value) && value.every(item => typeof item === 'string')) {
    return value.length ? <IdentifierList values={value} /> : field === 'customization.skills' ? '明確指定零個 Skill' : '無';
  }
  if (field === 'model_route' && typeof value === 'string' && Object.hasOwn(modelRoutes, value)) {
    return modelRoutes[value as keyof typeof modelRoutes];
  }
  if (field === 'pricing.kind' && value === 'free') return '免費';
  if (field === 'pricing.kind' && value === 'fixed') return '固定費率';
  if (typeof value === 'number' || typeof value === 'string') {
    if (value === '') return '未設定';
    return numericDiffFields.has(field) ? String(value) : <code>{String(value)}</code>;
  }
  if (field === 'pricing' && typeof value === 'object' && 'kind' in value) {
    if (value.kind === 'free') return '免費';
    if (value.kind === 'fixed' && 'amount_minor' in value && 'currency' in value &&
      (typeof value.amount_minor === 'number' || typeof value.amount_minor === 'string') && typeof value.currency === 'string') {
      return formatAgentPrice({ kind: 'fixed', currency: value.currency, amount_minor: String(value.amount_minor) });
    }
  }
  return '設定已變更';
}

function changeKind(change: ReleaseDiff, beforeExists: boolean, afterExists: boolean) {
  if ((change.field === 'customization.skills' || change.field === platformSkillField) && beforeExists && afterExists) return '調整';
  if (change.before == null || change.before === '') return '新增';
  if (change.after == null || change.after === '') return '移除';
  return '調整';
}

function ReleaseComparison({ changes, caption, comparisonId, beforeLabel = '目前', afterLabel = '草稿',
  beforeExists, afterExists, showInstructions = true }: {
  changes: ReleaseDiff[]; caption: string; comparisonId?: string; beforeLabel?: string; afterLabel?: string;
  beforeExists: boolean; afterExists: boolean; showInstructions?: boolean;
}) {
  if (!changes.length) return <p className="ag-hint">沒有欄位異動。</p>;
  return <div className="release-table-wrap">
    <table className="release-table" role="table">
      <caption className="ag-sr-only">{caption}</caption>
      <thead><tr><th scope="col">欄位</th><th scope="col">{beforeLabel}</th><th scope="col">{afterLabel}</th></tr></thead>
      <tbody role="rowgroup">{changes.map((change, index) => {
        const field = change.field;
        const masked = !showInstructions && Object.hasOwn(privateDiffs, field);
        const kind = changeKind(change, beforeExists, afterExists);
        return <tr key={`${field}-${index}`} role="row" data-numeric={numericDiffFields.has(field) || undefined}
          data-change={kind === '新增' ? 'added' : kind === '移除' ? 'removed' : 'updated'}>
          <th scope="row" role="rowheader" id={comparisonId ? `${comparisonId}-field-${index}` : undefined} tabIndex={comparisonId ? -1 : undefined}>
            {diffLabels[field] ?? privateDiffs[field] ?? field}
            <span className="release-change">{kind}</span>
          </th>
          <td role="cell"><span className="release-value-label">{beforeLabel}</span>
            {masked ? '—' : diffValue(change.before, field, beforeExists)}</td>
          <td role="cell"><span className="release-value-label">{afterLabel}</span>
            {masked ? '內容已變更' : diffValue(change.after, field, afterExists)}</td>
        </tr>;
      })}</tbody>
    </table>
  </div>;
}

const blockingFields: Record<string, string[]> = {
  policy_denied: ['capability', 'tools', 'provider_id', 'model_id', 'model_route'],
  model_not_ready: ['provider_id', 'model_id', 'model_route'],
  skill_not_allowed: ['customization.skills', 'skills'],
};

function affectedLabel(affected: NonNullable<ReturnType<typeof releaseAffectedWorkspaces>>) {
  const projects = new Set(affected.map(scope => scope.project_id));
  return `${projects.size} 個 Project、${affected.length} 個 Workspace`;
}

function WorkspaceCheck({ check, target, session, changes, comparisonId, historical }: {
  check: NonNullable<ReleasePreflight['workspace_checks']>[number]; target: ReleaseTarget; session: AdminSession;
  changes: ReleaseDiff[]; comparisonId: string; historical?: boolean;
}) {
  const { project_id: project, workspace_id: workspace } = check;
  const reason = check.after?.reason_code;
  const fields = reason && Object.hasOwn(blockingFields, reason) ? blockingFields[reason] : undefined;
  const checkScope = workspace && project ? { workspace_id: workspace, project_id: project } : undefined;
  const canManageProject = Boolean(checkScope && (workbenchAction(session, 'project.write', checkScope) || workbenchAction(session, 'settings.read', checkScope)));
  const canManageModels = Boolean(workspace && workbenchAction(session, 'provider.read'));
  const culprit = fields ? changes.findIndex(change => fields.includes(change.field)) : -1;
  const destination = reason === 'policy_denied' && canManageProject && checkScope ? { href: projectHref(checkScope, 'policy'), label: '前往政策與配額' }
    : reason === 'model_not_ready' && canManageModels ? { href: adminHref('providers', { query: { workspace_id: workspace } }), label: '前往 Provider 與模型' }
    : reason === 'skill_not_allowed' && workbenchAction(session, 'agent.write') ?
      { href: agentSelectionHref(target.agent_id), label: '前往公司 Agent 設定' } : undefined;
  return <li>
    <h4><code>{project}/{workspace}</code></h4>
    <dl className="release-check-values">
      {([['目前', check.before], ['草稿', check.after]] as const).map(([label, value]) => <div key={label}>
        <dt>{label}</dt><dd>{value?.reason_code ? releaseReadinessLabel(value.reason_code) : '未回報檢查結果'}</dd>
        {value?.model_id ? <dd>Provider／Model <code>{value.provider_id}／{value.model_id}</code>
          {value.model_route ? <> · <code>{value.model_route}</code></> : null}
          {value.model_version != null ? <> · 版本 {value.model_version}</> : null}</dd> : null}
        {value?.tools?.length ? <dd>工具 <code>{value.tools.join('、')}</code></dd> : null}
        {value?.pricing ? <dd>費率 {diffValue(value.pricing, 'pricing')}</dd> : null}
      </div>)}
    </dl>
    {!historical && fields ? <div className="release-check-actions">
      {culprit >= 0 ? <Button compact onClick={() => document.getElementById(`${comparisonId}-field-${culprit}`)?.focus()}>
        查看{diffLabels[changes[culprit].field]}差異
      </Button> : null}
      {destination ? <a href={destination.href}>{destination.label}</a> :
        <p className="ag-hint">{reason === 'skill_not_allowed' ? '請調整 Workspace 的 Skill 覆寫，或請平台管理者確認核准清單。'
          : '請由有權限的管理者確認此 Project 的設定。'}</p>}
    </div> : null}
  </li>;
}

function Preflight({ result, target, session, comparisonId, historical, beforeExists, afterExists, showInstructions }: {
  result: ReleasePreflight; target: ReleaseTarget; session: AdminSession; comparisonId: string; historical?: boolean;
  beforeExists: boolean; afterExists: boolean; showInstructions?: boolean;
}) {
  const affected = releaseAffectedWorkspaces(result.affected_workspaces);
  const changes = (result.changes ?? []).filter(({ field, before, after }) =>
    (Object.hasOwn(diffLabels, field) || Object.hasOwn(privateDiffs, field)) &&
    (!Object.hasOwn(resourceDiffDefaults, field) || !sameDiffValue(field, before, after)));
  const checks = result.workspace_checks ?? [];
  return <section className="release-surface release-preflight">
    <header className="release-comparison-header">
      <h3>預檢差異</h3>
      <p className="ag-hint">基準版本 {result.base_revision}／草稿第 {result.draft_version} 版</p>
    </header>
    <ReleaseComparison changes={changes} caption="草稿結構化差異" comparisonId={comparisonId}
      beforeExists={beforeExists} afterExists={afterExists} showInstructions={showInstructions}
      beforeLabel={historical ? '發布前' : '目前'} />
    <div className="release-impact">
      <h4>Workspace 影響</h4>
      <p>{affected ? `影響 ${affectedLabel(affected)}` : '影響範圍未知'}</p>
      {affected?.length ? <details className="release-details">
        <summary>查看受影響的 Workspace</summary>
        <ul>{affected.map(scope => <li key={`${scope.project_id}/${scope.workspace_id}`}>
          <code>{scope.project_id}/{scope.workspace_id}</code>
        </li>)}</ul>
      </details> : null}
      {result.blocked ? <div id={`${comparisonId}-blocked`} className="release-blocked" tabIndex={-1}>
        <p><strong>預檢阻擋發布</strong></p>
        <p>請依 Workspace 檢查結果處理阻擋原因，完成後重新預檢。</p>
      </div> : <p>{result.approval_required ? '發布前需要另一位具名管理者核准。' : '預檢允許直接發布。'}</p>}
      {checks.length ? <details id={`${comparisonId}-checks`} className="release-details" open={result.blocked || undefined}>
        <summary>Workspace 檢查結果</summary>
        <ul className="release-check-list">
          {checks.map(check => <WorkspaceCheck key={`${check.project_id}/${check.workspace_id}`} check={check}
            target={target} session={session} changes={changes} comparisonId={comparisonId} historical={historical} />)}
        </ul>
      </details> : null}
    </div>
    {historical ? null : <p className="ag-hint">新送件採用發布版本。既有任務保留送件時的快照。</p>}
  </section>;
}
