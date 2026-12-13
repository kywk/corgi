import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, DataTable, StatusBadge } from '@agent-gateway/ui';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { DateTime, isIdentifier, Panel, useAdminRead } from '../components';
import { isSuperadmin, workbenchAction } from '../workbench/workbench-auth';
import type { ReleaseTarget } from '../enterprise/model';
import { useScopedClient } from '../enterprise/scoped-client';
import { ResourceActor, ResourceContent, ResourceReadFeedback, ReviewRecord } from './agent-resource-content';
import { ResourceLifecycle } from './agent-resource-lifecycle';
import { agentResourceOperationsAPI } from './agent-resource-operations-api';
import { ResourceRevoke } from './agent-resource-revoke';
import { ResourceUpgrade } from './agent-resource-upgrade';
import { ResourceUsage, ResourceUsagePanel, useResourceUsage } from './agent-resource-usage';
import { resourceKindLabel, resourceStatusLabel } from './agent-resources-api';
import type { AgentResource, AgentResourcesAPI, ResourceAccess, ResourceStatus, ResourceVersion } from './agent-resources-api';
import { PlatformResourcePolicy } from '../agent-resource-policy/platform';
import { NavIcon } from '../brand';
import { DetailHeader } from '../workbench/workbench-shell';
import { SectionNav } from '../section-nav';
import { useRoute } from '../routes';
import { RudyEntry, useRudyPageContext } from '../rudy/rudy-context';
import type { RudyPageContext } from '../rudy/rudy-context';
import { RudySandbox } from '../rudy/rudy-sandbox';
import { RudyReleaseEvidence } from '../rudy/rudy-resource-evidence';
import './agent-resource-operations.css';

type ResourceVersionWithRetention = ResourceVersion & { body_purged_at?: string };

export function ResourceStatusBadge({ status }: { status: ResourceStatus }) {
  return <StatusBadge tone={status === 'active' ? 'success' : 'neutral'}>{resourceStatusLabel[status]}</StatusBadge>;
}

function VersionStatus({ status }: { status: ResourceVersion['status'] }) {
  return <StatusBadge tone={status === 'published' ? 'success' : 'danger'}>{status === 'published' ? '已發布' : '已撤銷'}</StatusBadge>;
}

export function ResourceDetail({ api, request, id, scope, access, session, governance, revision, before, listHref, href,
  reviewExclusions, reloadList, announce, policyView, policyHref }: {
  api: AgentResourcesAPI;
  request: AdminRequest;
  id: string;
  scope?: Required<AdminScope>;
  access: ResourceAccess;
  session: AdminSession;
  governance?: boolean;
  revision?: number;
  policyView: boolean;
  policyHref: string;
  before?: number;
  listHref: string;
  href: (revision?: number, before?: number) => string;
  reviewExclusions: Map<string, number>;
  reloadList: () => void;
  announce: (message: string) => void;
}) {
  const actor = session.actor;
  const heading = useRef<HTMLHeadingElement>(null);
  const { query } = useRoute();
  const sandboxView = Boolean(scope && !revision && !policyView && query.get('sandbox') === '1');
  const selectedRun = query.get('sandbox_run') ?? '';
  const sandboxRevision = Number(query.get('sandbox_revision'));
  const policyRevision = Number(query.get('platform_policy_revision'));
  const caseIds = query.get('platform_case_ids') ?? query.get('platform_case_id');
  const platformFocus = query.get('platform_cases') === '1' ? {
    field: query.get('platform_case_field') ?? undefined,
    policy: query.get('platform_policy') ?? undefined,
    policyRevision: Number.isSafeInteger(policyRevision) && policyRevision > 0 ? policyRevision : undefined,
    caseIds: caseIds?.split(',').filter(Boolean),
    revision: Number.isSafeInteger(sandboxRevision) && sandboxRevision > 0 ? sandboxRevision : undefined,
  } : undefined;
  const sandboxHref = (run?: string) => `${href()}&sandbox=1${run ? `&sandbox_run=${encodeURIComponent(run)}` : ''}`;
  const resource = useAdminRead(useCallback(signal => api.get(id, signal), [api, id]));
  const versions = useAdminRead(useCallback(signal => api.versions(id, before, signal), [api, id, before]), undefined, !revision && !policyView && !sandboxView);
  const draft = useAdminRead(useCallback(signal => api.draft(id, signal), [api, id]), undefined, access === 'manage' && !revision && !policyView);
  const version = useAdminRead(useCallback(signal => api.version(id, revision!, signal), [api, id, revision]), undefined, Boolean(revision && !policyView));
  const operations = useMemo(() => agentResourceOperationsAPI(request, id, scope), [request, id, scope]);
  useEffect(() => { if (!sandboxView || !selectedRun) heading.current?.focus(); }, [before, revision, policyView, sandboxView, selectedRun]);

  const item = resource.data;
  const name = version.data?.name ?? item?.name;
  const title = revision && !policyView ? [name, `版本 v${revision}`].filter(Boolean).join(' · ') : item?.name ?? '資源詳情';
  const canReadUsage = access === 'manage' || workbenchAction(session, 'audit.read', scope ?? {}) || isSuperadmin(session);
  const readPolicy = !scope && (access === 'manage' || workbenchAction(session, 'audit.read', {}) || isSuperadmin(session));
  const namedManager = access === 'manage' && actor?.kind === 'human' && Boolean(actor.id);
  const draftVersion = namedManager && item?.status === 'active' && !resource.failure && !draft.failure && !revision && !policyView &&
    (!sandboxView || !selectedRun) ? draft.data?.draft_version : undefined;
  const draftSource = useMemo<RudyPageContext | undefined>(() => draftVersion ? {
    draft: { kind: 'resource', id, version: draftVersion }, scope,
  } : undefined, [id, draftVersion, scope]);
  useRudyPageContext(draftSource);
  const metadata = item ? <div className="resource-detail-labels">
    <span>{resourceKindLabel[item.kind]}</span>
    {revision && version.data ? <VersionStatus status={version.data.status} /> : null}
    {!revision || item.status === 'archived' ? <ResourceStatusBadge status={item.status} /> : null}
  </div> : null;
  return <article className="resource-detail">
    <header className="resource-detail-header">
      {scope ? <>
        <div className="resource-detail-title project-page-header">
          <a className="project-back" href={listHref} aria-label="返回資源清單" title="返回資源清單"><NavIcon name="back" /></a>
          <h2 ref={heading} tabIndex={-1}>{title}</h2>
        </div>
        {metadata}
      </> : <DetailHeader title={title} id={item?.slug} idLabel="Slug" headingRef={heading} focusHeading
        metadata={metadata} backHref={listHref} backLabel="返回資源清單" />}
      {item ? <>
        <SectionNav label="資源詳情分頁" items={[
          ...(item.latest_revision || revision ? [{ label: '資源內容', icon: 'agent-resources' as const,
            href: href(revision ?? item.latest_revision, before), current: Boolean(revision && !policyView) }] : []),
          { label: '版本與管理', icon: 'audit', href: href(undefined, before), current: !revision && !policyView && !sandboxView },
          ...(scope ? [{ label: '隔離試跑', icon: 'tasks' as const, href: sandboxHref(), current: sandboxView }] : []),
          ...(readPolicy ? [{ label: '適用 Project', icon: 'shield' as const, href: policyHref, current: policyView }] : []),
        ]} />
        {draftSource ? <div className="ag-actions"><RudyEntry source={draftSource} label="用 Rudy 詢問草稿" /></div> : null}
        {!revision && !policyView && item.description ? <p className="resource-preserve">{item.description}</p> : null}
      </> : null}
    </header>
    <ResourceReadFeedback read={resource} label="資源" />
    {item && policyView && !readPolicy ? <p className="ag-hint">目前身分無權查閱平台資源政策。</p> : null}
    {item && policyView && readPolicy && !resource.failure ? <PlatformResourcePolicy resource={item} request={request} actor={actor} manage={access === 'manage'} /> : null}
    {item && revision && !policyView ? <>
      <ResourceReadFeedback read={version} label="版本詳情" />
      {version.data ? <>
        <VersionDetail key={revision} api={api} version={version.data} canReadSettings={access === 'manage'}
          sandboxHref={scope ? sandboxHref : undefined} />
        {canReadUsage ? <VersionOperations key={`operations-${revision}`} library={api} request={request} resource={item} version={version.data}
          scope={scope} session={session} namedManager={namedManager}
          fresh={!resource.loading && !resource.failure && !version.loading && !version.failure} reload={version.reload}
          onRevoked={saved => {
            version.replace(saved);
            version.reload();
            versions.reload();
            reloadList();
            heading.current?.focus();
            announce(`「${saved.name}」v${saved.revision} 已撤銷。`);
          }} /> : null}

      </> : null}
    </> : null}
    {item && scope && sandboxView && !resource.failure ? <>
      {namedManager ? <ResourceReadFeedback read={draft} label="資源草稿" /> : null}
      {selectedRun && !isIdentifier(selectedRun) ? <p className="ag-hint">試跑編號格式有誤。</p> : null}
      <RudySandbox request={request} scope={scope} resource={id} active={item.status === 'active'} actorId={namedManager ? actor?.id : undefined}
        draft={item.status === 'active' && !draft.failure ? draft.data ?? undefined : undefined}
        runId={isIdentifier(selectedRun) ? selectedRun : undefined} href={sandboxHref} releaseHref={href()} reloadDraft={draft.reload}
        platformFocus={platformFocus} />
    </> : null}
    {item && !revision && !policyView && !sandboxView ? <>
      <dl className="resource-facts">
        {scope ? <div><dt>Slug</dt><dd><code>{item.slug}</code></dd></div> : null}
        <div><dt>最新發布</dt><dd>{item.latest_revision ? <a className="resource-action-link" href={href(item.latest_revision, before)}>v{item.latest_revision}</a> : '尚未發布'}</dd></div>
        <div><dt>建立時間</dt><dd><DateTime value={item.created_at} /></dd></div>
      </dl>
      {item.archive ? <p className="ag-hint">封存於 <DateTime value={item.archive.at} /> · <ResourceActor actor={item.archive.actor} />
        {' · '}<code>{item.archive.change_reason_code}</code></p> : null}
      {access === 'manage' ? <ResourceLifecycle api={api} resource={item} scope={scope} draftRead={draft} governance={governance} actor={actor}
        sandboxHref={scope ? sandboxHref : undefined}
        reviewExclusions={reviewExclusions}
        fresh={!resource.loading && !resource.failure}
        reload={() => { resource.reload(); draft.reload(); versions.reload(); }}
        updated={() => { resource.reload(); reloadList(); }}
        archived={saved => {
          resource.replace(saved);
          draft.reload();
          reloadList();
          announce('資源「' + saved.name + '」已封存。');
        }}
        published={(saved, origin) => {
          resource.replace({
            ...item, name: saved.name, slug: saved.slug, description: saved.description, latest_revision: saved.revision,
          });
          versions.reload();
          reloadList();
          announce('資源「' + saved.name + '」已發布 v' + saved.revision + '。');
          if (window.location.hash === origin) window.location.hash = href(saved.revision);
        }}
        announce={announce} /> : null}
      <Panel heading="h3" title="版本紀錄" flush>
        {versions.loading && !versions.data || versions.failure ? <div className="ag-panel-body">
          <ResourceReadFeedback read={versions} label="版本紀錄" />
        </div> : null}
        {versions.data?.versions.length ? <DataTable caption="已發布版本" className="resource-table resource-version-table">
          <thead><tr><th scope="col">版本</th><th scope="col">狀態</th><th scope="col">發布時間</th></tr></thead>
          <tbody>{versions.data.versions.map(item => <tr key={item.revision}>
            <th scope="row"><a className="admin-row-link" href={href(item.revision, before)}>v{item.revision}</a></th>
            <td><VersionStatus status={item.status} /></td>
            <td><DateTime value={item.published_at} /></td>
          </tr>)}</tbody>
        </DataTable> : versions.data ? <p className="ag-panel-body ag-hint">這一頁沒有已發布版本。</p> : null}
        {before || versions.data?.next_before_revision ? <nav className="ag-panel-body admin-pagination" aria-label="版本紀錄分頁">
          {before ? <a className="resource-action-link" href={href()}>返回最新版本</a> : <span />}
          {versions.data?.next_before_revision ? <a className="resource-action-link" href={href(undefined, versions.data.next_before_revision)}>
            更早的版本
          </a> : null}
        </nav> : null}
      </Panel>
      {canReadUsage ? <ResourceUsage api={operations} versionHref={selected => href(selected, before)} /> : null}
    </> : null}
  </article>;
}

function VersionOperations({ library, request, resource, version, scope, session, namedManager, fresh, reload, onRevoked }: {
  library: AgentResourcesAPI;
  request: AdminRequest;
  resource: AgentResource;
  version: ResourceVersion;
  scope?: Required<AdminScope>;
  session: AdminSession;
  namedManager: boolean;
  fresh: boolean;
  reload: () => void;
  onRevoked: (version: ResourceVersion) => void;
}) {
  const { request: scoped } = useScopedClient({ request });
  const id = resource.resource_id;
  const api = useMemo(() => agentResourceOperationsAPI(scoped, id, scope), [scoped, id, scope]);
  const usage = useResourceUsage(api, version.revision);
  const canUpgrade = namedManager && resource.status === 'active' && resource.latest_revision > 1;
  function canSelect(target: ReleaseTarget) {
    if (scope && (target.workspace_id !== scope.workspace_id || target.project_id !== scope.project_id)) return false;
    const action = target.project_id ? 'release.publish' : 'agent.write';
    return workbenchAction(session, action, { workspace_id: target.workspace_id, project_id: target.project_id }) || isSuperadmin(session);
  }

  return <>
    {canUpgrade ? <ResourceUpgrade library={library} api={api} version={version} usage={usage} fresh={fresh} canSelect={canSelect} />
      : <ResourceUsagePanel usage={usage} />}
    {namedManager && version.status === 'published' ? <ResourceRevoke api={api} version={version} scope={scope}
      usageTotal={usage.read.data?.total} disabled={!fresh || !usage.fresh} reload={reload}
      onRevoked={saved => { usage.read.reload(); onRevoked(saved); }} /> : null}
  </>;
}

function VersionDetail({ api, version, canReadSettings, sandboxHref }: {
  api: AgentResourcesAPI; version: ResourceVersionWithRetention; canReadSettings: boolean;
  sandboxHref?: (run?: string) => string;
}) {
  const [comparing, setComparing] = useState(false);
  const { resource_id: id, previous_revision: previous } = version;
  const purged = version.content_purged || version.body_purged_at;
  const settings = canReadSettings && !purged ? version.settings : undefined;
  const prior = useAdminRead<ResourceVersionWithRetention>(useCallback(signal => api.version(id, previous, signal), [api, id, previous]),
    undefined, comparing && Boolean(previous && settings));
  const priorPurged = prior.data?.content_purged || prior.data?.body_purged_at;
  return <Panel heading="h3" title="資源內容">
    <div className="ag-stack">

      {settings ? <>
        {previous ? <div className="ag-actions"><Button compact onClick={() => setComparing(!comparing)} aria-expanded={comparing}>
          {comparing ? '檢視完整設定' : '比較上一版'}
        </Button></div> : null}
        {comparing ? <>
          <ResourceReadFeedback read={prior} label="上一版本" />
          {prior.data?.settings && !priorPurged ? <ResourceContent settings={settings} base={prior.data.settings}
            baseLabel={'上一版 v' + previous} nextLabel={'此版 v' + version.revision} />
            : prior.data ? <p className="ag-hint">{priorPurged
              ? '上一版的正文與資產已依保留政策清理。' : '上一版的正文與資產目前無法查閱。'}</p> : null}
        </> : <ResourceContent settings={settings} />}
      </> : <>
        <dl className="resource-content-fields">
          <div><dt>Slug</dt><dd><code>{version.slug}</code></dd></div>
          {version.description ? <div><dt>用途</dt><dd className="resource-preserve">{version.description}</dd></div> : null}
          <div><dt>正文與資產</dt><dd className="ag-hint">{purged ? '已依保留政策清理，仍可查閱版本中繼資料。'
            : canReadSettings ? '目前無法查閱。' : '目前身分可查閱版本中繼資料。'}
            {version.body_purged_at ? <span className="admin-subline">清理時間 <DateTime value={version.body_purged_at} /></span> : null}
          </dd></div>
        </dl>
      </>}
      {version.rudy_evidence ? <RudyReleaseEvidence evidence={version.rudy_evidence} href={sandboxHref} /> : null}
      <details className="admin-details"><summary>版本與技術資料</summary>
      <dl className="resource-facts">
        <div><dt>資源 ID</dt><dd><code>{id}</code></dd></div>
        <div><dt>狀態</dt><dd><VersionStatus status={version.status} /></dd></div>
        <div><dt>發布時間</dt><dd><DateTime value={version.published_at} /></dd></div>
        <div><dt>作者</dt><dd><ResourceActor actor={version.author} /></dd></div>
        <div><dt>發布者</dt><dd><ResourceActor actor={version.published_by} /></dd></div>
        <div><dt>草稿版本</dt><dd>{version.draft_version}</dd></div>
        <div><dt>上一版本</dt><dd>{previous ? 'v' + previous : '首版'}</dd></div>
        <div><dt>變更原因</dt><dd><code>{version.change_reason_code}</code></dd></div>
        <div><dt>正文格式</dt><dd><code>{version.content_format}</code> · {version.text_size_bytes} 位元組</dd></div>
        <div className="resource-digest"><dt>SHA-256</dt><dd><code>{version.text_sha256}</code></dd></div>
        {version.review ? <ReviewRecord review={version.review} /> : null}
        {version.revocation ? <div><dt>撤銷紀錄</dt><dd><DateTime value={version.revocation.at} /> · <ResourceActor actor={version.revocation.actor} />
          {' · '}<code>{version.revocation.change_reason_code}</code></dd></div> : null}
      </dl>
      </details>
    </div>
  </Panel>;
}
