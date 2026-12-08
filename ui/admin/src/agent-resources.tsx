import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader } from '@agent-gateway/ui';
import type { AdminActor, AdminGrant, AdminRequest } from './api';
import { field, isIdentifier, Panel, useAdminRead } from './components';
import { useScopedClient } from './enterprise/scoped-client';
import { agentResourcesHref, useRoute } from './routes';
import { ResourceReadFeedback } from './agent-resource-content';
import { ResourceDetail, ResourceStatusBadge } from './agent-resource-detail';
import { byteSize, ResourceEditor, useResourceOperationKey } from './agent-resource-editor';
import { agentResourcesAPI, resourceKindLabel, resourceStatusLabel } from './agent-resources-api';
import type { ResourceAccess } from './agent-resources-api';
import { ProjectEffectiveResources } from './agent-resource-policy/project';
import './agent-resources.css';

const title = 'Harness 與 Skill';
const normalizeQuery = (query: string) => query.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '');

function positiveNumber(value: string | null) {
  const number = Number(value);
  return value && /^[1-9]\d*$/.test(value) && Number.isSafeInteger(number) ? number : undefined;
}

interface ResourceLibraryProps {
  request: AdminRequest;
  projectId?: string;
  access: ResourceAccess;
  actor?: AdminActor;
  grants?: AdminGrant[];
}

export function AgentResourcesPage(props: ResourceLibraryProps) {
  const { query } = useRoute();
  const { request, projectId, access, actor } = props;
  const own = query.get('library') === 'own' || query.has('resource_id') || query.has('status');
  const library = <ResourceLibrary {...props} />;
  return projectId && access === 'manage' && !own
    ? <ProjectEffectiveResources key={projectId} project={projectId} request={request} actor={actor} legacy={library} /> : library;
}

function ResourceLibrary({ request, projectId, access, actor, grants }: ResourceLibraryProps) {
  const { query } = useRoute();
  const { request: scoped } = useScopedClient({ request });
  const api = useMemo(() => agentResourcesAPI(scoped, projectId), [scoped, projectId]);
  const resourceParam = query.get('resource_id');
  const resourceId = resourceParam && isIdentifier(resourceParam) ? resourceParam : undefined;
  const revisionParam = query.get('revision');
  const revision = positiveNumber(revisionParam);
  const before = positiveNumber(query.get('before_revision'));
  const kindParam = query.get('kind');
  const statusParam = query.get('status');
  const kind = kindParam === 'harness' || kindParam === 'skill' ? kindParam : undefined;
  const status = statusParam === 'active' || statusParam === 'archived' ? statusParam : undefined;
  const q = normalizeQuery(query.get('q') ?? '') || undefined;
  const cursor = query.get('cursor') || undefined;
  const ownLibrary = projectId && query.get('library') === 'own' ? 'own' : undefined;
  const policyView = !projectId && query.get('policy') === '1';
  const filters = { kind, status, q, cursor, library: ownLibrary };
  const listHref = agentResourcesHref(projectId, filters);
  const read = useAdminRead(useCallback(signal => api.list({ kind, status, q, cursor }, signal), [api, kind, status, q, cursor]));
  const governance = useAdminRead(api.governance, 15000, access === 'manage' && !policyView);
  const governed = governance.failure ? undefined : governance.data;
  const needsNamedActor = governed === true && (actor?.kind !== 'human' || !actor.id);
  const canCreate = access === 'manage' && governed !== undefined && !needsNamedActor;
  const [creating, setCreating] = useState(false);
  const [message, setMessage] = useState<{ resourceId: string; text: string }>();
  const previousResource = useRef(resourceId);
  const createButtonId = useId();
  const searchInput = useRef<HTMLInputElement>(null);
  const listHeading = useRef<HTMLHeadingElement>(null);
  const previousFilters = useRef(listHref);
  const reviewExclusions = useRef(new Map<string, number>()).current;
  const creationKey = useResourceOperationKey();

  function resourceHref(id: string, selectedRevision?: number, beforeRevision?: number) {
    return agentResourcesHref(projectId, {
      ...filters, resource_id: id, revision: selectedRevision?.toString(), before_revision: beforeRevision?.toString(),
    });
  }

  useEffect(() => {
    const previous = previousResource.current;
    previousResource.current = resourceId;
    if (!resourceId && previous) {
      (document.getElementById('resource-row-' + previous) ?? searchInput.current)?.focus();
    } else if (!resourceId && previousFilters.current !== listHref) {
      listHeading.current?.focus();
    }
    previousFilters.current = listHref;
  }, [listHref, resourceId]);

  const create = !resourceId && canCreate ? <Button id={createButtonId} variant="primary" disabled={creating} onClick={() => {
    setMessage(undefined);
    setCreating(true);
  }}>新增資源</Button> : undefined;
  const noMatches = Boolean(kind || status || q);
  const clearHref = agentResourcesHref(projectId, { library: ownLibrary });
  return <div className="resource-library">
    {resourceId ? null : projectId ? <header className="ag-page-header">
      <div><h2>{ownLibrary ? 'Project 自有 Harness 與 Skill' : title}</h2></div>
      {ownLibrary || create ? <div className="ag-actions">
        {ownLibrary ? <a className="button secondary" href={agentResourcesHref(projectId)}>返回生效資源</a> : null}{create}
      </div> : null}
    </header> : <PageHeader title={title} actions={create} />}
    <p className="resource-announcement admin-success" role="status">{message?.resourceId === resourceId ? message?.text : ''}</p>
    {resourceParam && !resourceId ? <Notice message="資源連結中的識別碼格式有誤。" /> : null}
    {resourceId && revisionParam && !revision ? <Notice message="資源連結中的版本號格式有誤。" /> : null}
    <ResourceReadFeedback read={governance} label="發布治理設定" />
    {needsNamedActor ? <p className="ag-hint">此範圍啟用了發布治理。請使用具名企業帳號建立、編輯及發布草稿。</p> : null}
    {creating && !resourceId ? <Panel title="新增資源">
      <ResourceEditor title="資源設定" locked={!canCreate}
        onCancel={() => {
          setCreating(false);
          requestAnimationFrame(() => document.getElementById(createButtonId)?.focus());
        }}
        onSave={async (edit, selectedKind) => {
          const origin = window.location.hash;
          const evidence = projectId && actor?.kind === 'human' && !edit.settings.package ? true : undefined;
          const { resource } = await api.create(selectedKind, edit, creationKey({ kind: selectedKind, ...edit, evidence }), evidence);
          setCreating(false);
          setMessage({ resourceId: resource.resource_id, text: '已建立資源「' + resource.name + '」及初始草稿。' });
          read.reload();
          if (window.location.hash === origin) window.location.hash = resourceHref(resource.resource_id);
        }} />
    </Panel> : null}

    <div className="resource-library-layout" data-selected={Boolean(resourceId)} hidden={creating && !resourceId}>
      <div className="resource-list">
        <Panel title="資源清單" headingRef={listHeading} flush>
          <search className="ag-panel-body">
            <form method="get" action={clearHref} className="resource-filters" aria-label="搜尋資源" key={JSON.stringify([q, kind, status])}
              onSubmit={event => {
                event.preventDefault();
                const data = new FormData(event.currentTarget);
                const term = normalizeQuery(field(data, 'q'));
                if (byteSize(term) > 128) {
                  searchInput.current?.setCustomValidity('搜尋詞上限為 128 個 UTF-8 位元組。');
                  searchInput.current?.reportValidity();
                  return;
                }
                const next = agentResourcesHref(projectId, { q: term, kind: field(data, 'kind'), status: field(data, 'status'), library: ownLibrary });
                if (window.location.hash === next) read.reload();
                else window.location.hash = next;
              }}>
              <Field label="名稱或 Slug">{control => <input {...control} ref={searchInput} name="q" type="search" defaultValue={q}
                spellCheck={false} autoCorrect="off" autoCapitalize="none"
                onInput={event => event.currentTarget.setCustomValidity('')} />}</Field>
              <Field label="類型">{control => <select {...control} name="kind" defaultValue={kind ?? ''}>
                <option value="">全部類型</option>
                <option value="harness">{resourceKindLabel.harness}</option>
                <option value="skill">{resourceKindLabel.skill}</option>
              </select>}</Field>
              <Field label="狀態">{control => <select {...control} name="status" defaultValue={status ?? ''}>
                <option value="">全部狀態</option>
                <option value="active">{resourceStatusLabel.active}</option>
                <option value="archived">{resourceStatusLabel.archived}</option>
              </select>}</Field>
              <Button type="submit">套用篩選</Button>
            </form>
          </search>
          {read.loading && !read.data || read.failure ? <div className="ag-panel-body">
            <ResourceReadFeedback read={read} label="資源清單" />
          </div> : null}
          {read.data?.resources.length ? <DataTable caption="Harness 與 Skill 資源" className="resource-table resource-list-table">
            <thead><tr>
              <th scope="col">名稱</th>
              <th scope="col" className="resource-wide-column">類型</th>
              <th scope="col" className="resource-wide-column">狀態</th>
              <th scope="col" className="resource-revision-column">最新發布</th>
            </tr></thead>
            <tbody>{read.data.resources.map(resource => {
              const selected = resourceId === resource.resource_id;
              const target = resourceHref(resource.resource_id, resource.latest_revision || undefined);
              return <tr key={resource.resource_id} onClick={event => {
                if (!(event.target as Element).closest('a') && !window.getSelection()?.toString()) window.location.hash = target;
              }} className={selected ? 'admin-row-selected' : undefined}>
                <th scope="row">
                  <a className="admin-row-link" id={'resource-row-' + resource.resource_id} href={target}
                    aria-current={selected ? revision ? 'location' : 'page' : undefined}>{resource.name}</a>
                  {resource.description && <span className="admin-subline">{resource.description}</span>}
                  <span className="resource-compact-info"><span>{resourceKindLabel[resource.kind]}</span><ResourceStatusBadge status={resource.status} /></span>
                </th>
                <td className="resource-wide-column">{resourceKindLabel[resource.kind]}</td>
                <td className="resource-wide-column"><ResourceStatusBadge status={resource.status} /></td>
                <td>{resource.latest_revision ? 'v' + resource.latest_revision : '尚未發布'} <span className="resource-chevron" aria-hidden="true">›</span></td>
              </tr>;
            })}</tbody>
          </DataTable> : read.data ? <EmptyState heading="h3"
            title={noMatches ? '沒有符合的資源' : cursor ? '這一頁沒有資源' : '尚未建立資源'}
            text={noMatches ? '請試試其他名稱、Slug 或篩選條件。' : !cursor && canCreate ? '使用「新增資源」建立第一份草稿。' : undefined}
            action={noMatches ? <a className="resource-action-link" href={clearHref}>清除篩選</a> : undefined} /> : null}
          <div className="ag-panel-body admin-pagination">
            <span className="admin-result-count" role="status">{read.data ? '此頁 ' + read.data.resources.length + ' 筆資源' : ''}</span>
            <nav aria-label="資源清單分頁" className="ag-actions">
              {cursor ? <a className="resource-action-link" href={agentResourcesHref(projectId, { ...filters, cursor: undefined })}>返回第一頁</a> : null}
              {read.data?.next_cursor ? <a className="resource-action-link"
                href={agentResourcesHref(projectId, { ...filters, cursor: read.data.next_cursor })}>下一頁</a> : null}
            </nav>
          </div>
        </Panel>
      </div>
      {resourceId ? <ResourceDetail key={resourceId} id={resourceId} api={api} request={scoped} projectId={projectId}
        access={access} actor={actor} grants={grants}
        governance={governed} revision={revision} before={before} listHref={listHref} policyView={policyView}
        policyHref={agentResourcesHref(undefined, { ...filters, resource_id: resourceId, policy: '1' })}
        href={(selected, boundary) => resourceHref(resourceId, selected, boundary)}
        reviewExclusions={reviewExclusions}
        reloadList={read.reload} announce={text => setMessage({ resourceId, text })} /> : null}
    </div>
  </div>;
}
