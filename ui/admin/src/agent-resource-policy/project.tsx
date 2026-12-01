import { useCallback, useId, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, DataTable, EmptyState, Field } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminActor, AdminRequest } from '../api';
import { agentResourcesAPI, resourceKindLabel } from '../agent-resources-api';
import { field, idHint, identifier, isIdentifier, Panel, TextField, useAdminAction, useAdminRead } from '../components';
import { useScopedClient } from '../enterprise/scoped-client';
import { agentResourcesHref, useRoute } from '../routes';
import { policyNeedsReload, policyUnavailable, projectResourcePolicyAPI } from './api';
import type { EffectiveResource, ProjectSelection } from './api';
import { PolicyFailure, PolicyReadFeedback, PolicyStateBadge, policyReason, selectionLabels } from './presentation';
import './policy.css';

const effectiveLabels: Record<NonNullable<EffectiveResource['effective_state']>, string> = {
  enabled: '已套用', disabled: '已停用', conditional: '依條件套用', blocked: '已封鎖',
};

export function ProjectEffectiveResources({ project, request, actor, legacy }: {
  project: string; request: AdminRequest; actor?: AdminActor; legacy: ReactNode;
}) {
  const { query } = useRoute();
  const cursor = query.get('cursor') || undefined;
  const localCursor = query.get('own_cursor') || undefined;
  const kindParam = query.get('kind');
  const kind = kindParam === 'harness' || kindParam === 'skill' ? kindParam : undefined;
  const q = query.get('q') || undefined;
  const { request: scoped } = useScopedClient({ request });
  const api = useMemo(() => projectResourcePolicyAPI(scoped, project), [scoped, project]);
  const library = useMemo(() => agentResourcesAPI(scoped, project), [scoped, project]);
  const read = useAdminRead(useCallback(signal => api.list({ kind, q, cursor }, signal), [api, kind, q, cursor]));
  const local = useAdminRead(useCallback(signal => library.list({ kind, q, cursor: localCursor, status: 'active' }, signal),
    [library, kind, q, localCursor]));
  const [editing, setEditing] = useState<string>();
  const [message, setMessage] = useState('');
  const selectionAction = useAdminAction();
  const namedManager = actor?.kind === 'human' && Boolean(actor.id);
  const ownHref = agentResourcesHref(project, { library: 'own' });
  const href = agentResourcesHref(project);
  const page = (platform?: string, own?: string) => agentResourcesHref(project, { q, kind, cursor: platform, own_cursor: own });
  const platformRows = read.data?.resources ?? [];
  const localRows = local.data?.resources ?? [];

  if (policyUnavailable(read.failure)) return legacy;
  return <div className="policy-workspace">
    <header className="ag-page-header">
      <div><h2>Harness 與 Skill</h2></div>
      <div className="ag-actions"><a className="button secondary" href={ownHref}>管理自有資源</a></div>
    </header>
    <Panel title="Project 生效資源" heading="h3" flush>
      <search className="policy-panel-padding">
        <form method="get" action={href} className="policy-filters" aria-label="篩選 Project 資源" key={JSON.stringify([kind, q])}
          onSubmit={event => {
            event.preventDefault();
            const data = new FormData(event.currentTarget);
            window.location.hash = agentResourcesHref(project, { q: field(data, 'q').trim(), kind: field(data, 'kind') });
          }}>
          <Field label="資源名稱">{control => <input {...control} type="search" name="q" defaultValue={q} maxLength={128} onInput={event => {
            const input = event.currentTarget;
            input.setCustomValidity(new TextEncoder().encode(input.value.trim()).length > 128 ? '搜尋詞上限為 128 個 UTF-8 位元組。' : '');
          }} />}</Field>
          <Field label="類型">{control => <select {...control} name="kind" defaultValue={kind ?? ''}>
            <option value="">全部類型</option><option value="harness">Harness</option><option value="skill">Skill</option>
          </select>}</Field>
          <Button type="submit">套用篩選</Button>
          {kind || q ? <a href={href}>清除篩選</a> : null}
        </form>
      </search>
      <div className="policy-read-feedback">
        <PolicyReadFeedback read={read} label="平台政策資源" />
        <PolicyReadFeedback read={local} label="Project 自有資源" />
        {selectionAction.failure instanceof AdminError && [403, 404].includes(selectionAction.failure.status) ?
          <PolicyFailure failure={selectionAction.failure} /> : null}
      </div>
      {read.data?.mode === 'legacy' ? <p className="policy-panel-padding ag-hint">此 Project 沿用既有 Agent／Workspace 委派設定。</p> : null}
      {read.data?.mode === 'enforced' && !namedManager ? <p className="policy-panel-padding ag-hint">使用具名管理者帳號登入後即可調整 Project 選擇。</p> : null}
      {platformRows.length || localRows.length ? <DataTable caption="Project 生效資源" className="policy-table policy-project-table">
        <thead><tr><th scope="col">資源與用途</th><th scope="col">來源與版本</th><th scope="col">套用理由</th><th scope="col">Project 選擇</th></tr></thead>
        <tbody>{platformRows.map(resource => {
          const choices = namedManager ? selectionOptions(resource) : [];
          const active = editing === resource.resource_id && choices.length > 0 && !read.failure;
          const canChange = !read.failure && !read.loading && choices.length > 0;
          return <EffectiveResourceRow key={resource.resource_id} resource={resource} active={active}
            canChange={canChange} busy={selectionAction.busy} onEdit={() => {
              setMessage('');
              selectionAction.reset();
              setEditing(resource.resource_id);
            }}>
            {active ? <SelectionForm key={`${resource.policy_revision}-${resource.selection_version}`} resource={resource}
              choices={choices} action={selectionAction} loading={read.loading}
              onCancel={() => setEditing(undefined)} onReload={() => {
                selectionAction.reset();
                setEditing(undefined);
                read.reload();
              }} onSave={(value, reason) => {
                if (!canChange || !choices.includes(value)) return;
                void selectionAction.run(async () => {
                  try {
                    const saved = await api.save(resource, value, reason);
                    setMessage(`已更新「${saved.name}」的 Project 選擇為${selectionLabels[saved.selection ?? value]}。`);
                    setEditing(undefined);
                    read.reload();
                  } catch (error) {
                    if (error instanceof AdminError && [403, 404].includes(error.status)) {
                      read.replace({ ...read.data!, resources: [] });
                      setEditing(undefined);
                      read.reload();
                    }
                    throw error;
                  }
                });
              }} /> : null}
          </EffectiveResourceRow>;
        })}
        {localRows.map(resource => <tr key={`owned-${resource.resource_id}`}>
          <th scope="row"><a className="admin-row-link" href={agentResourcesHref(project, {
            library: 'own', resource_id: resource.resource_id, revision: resource.latest_revision ? String(resource.latest_revision) : undefined,
          })}>{resource.name}</a><span className="admin-subline">{resourceKindLabel[resource.kind]}</span>
            {resource.description ? <span className="admin-subline policy-purpose">{resource.description}</span> : null}</th>
          <td><strong>Project 自有</strong><span className="admin-subline">{resource.latest_revision ? `資源 v${resource.latest_revision}` : '尚未發布'}</span></td>
          <td>{resource.latest_revision ? '依 Agent／Workspace 配置引用' : '發布後可供配置引用'}</td><td>—</td>
        </tr>)}</tbody>
      </DataTable> : read.data && local.data ? <EmptyState heading="h3" title={kind || q ? '沒有符合條件的資源' : '此頁沒有可見資源'} /> : null}
      {cursor || localCursor || read.data?.next_cursor || local.data?.next_cursor ?
        <nav className="policy-panel-padding policy-inline" aria-label="Project 資源分頁">
          {cursor ? <a href={page(undefined, localCursor)}>平台資源第一頁</a> : null}
          {read.data?.next_cursor ? <a href={page(read.data.next_cursor, localCursor)}>下一頁平台資源</a> : null}
          {localCursor ? <a href={page(cursor)}>自有資源第一頁</a> : null}
          {local.data?.next_cursor ? <a href={page(cursor, local.data.next_cursor)}>下一頁自有資源</a> : null}
        </nav> : null}
      {message ? <p className="policy-panel-padding admin-success" role="status">{message}</p> : null}
    </Panel>
  </div>;
}

function selectionOptions(resource: EffectiveResource): ProjectSelection[] {
  if (resource.state === 'required' || resource.effective_state === 'blocked' ||
    resource.policy_revision === undefined || resource.selection_version === undefined) return [];
  return resource.allowed_actions;
}

function EffectiveResourceRow({ resource, active, canChange, busy, onEdit, children }: {
  resource: EffectiveResource; active: boolean; canChange: boolean; busy: boolean; onEdit: () => void; children: ReactNode;
}) {
  const id = useId();
  const source = resource.policy_source === 'project_override' ? '平台 · Project 例外'
    : resource.policy_source === 'baseline' ? '平台 · 基準' : '平台 · 既有委派';
  const revisions = resource.resource_revision ? [resource.resource_revision] : resource.eligible_revisions ?? [];
  const effective = resource.effective_state && effectiveLabels[resource.effective_state];
  return <>
    <tr className={active ? 'admin-row-selected' : undefined}>
      <th scope="row">{resource.name}<span className="admin-subline">{resourceKindLabel[resource.kind]}</span>
        {resource.purpose ? <span className="admin-subline policy-purpose">{resource.purpose}</span> : null}</th>
      <td><strong>{source}</strong>
        {revisions.length ? <span className="admin-subline">資源 {revisions.map(revision => `v${revision}`).join('、')}
          {resource.policy_revision ? ` · 政策 v${resource.policy_revision}` : null}
        </span> : null}
        {resource.state ? <PolicyStateBadge state={resource.state} /> : null}
      </td>
      <td>{effective ? <strong>{effective}</strong> : null}
        {resource.reason_code ? <span className={effective ? 'admin-subline' : undefined}>{policyReason(resource.reason_code)}</span> : null}
        {resource.agent_ids?.length || resource.capabilities?.length ? <span className="admin-subline">
          {[resource.agent_ids?.length ? `指定 ${resource.agent_ids.length} 個 Agent` : '', resource.capabilities?.join('、')].filter(Boolean).join(' · ')}
        </span> : null}
      </td>
      <td>{resource.state === 'required' ? '由平台鎖定' : resource.selection ? selectionLabels[resource.selection] : '—'}
        {canChange || active ? <Button className="policy-row-action" compact disabled={busy}
          aria-label={`調整選擇 · ${resource.name}`} aria-expanded={active} aria-controls={active ? id : undefined}
          onClick={() => active ? document.getElementById(id)?.querySelector('select')?.focus() : onEdit()}>調整選擇</Button> : null}
      </td>
    </tr>
    {children ? <tr className="policy-row-editor"><td colSpan={4} id={id}>{children}</td></tr> : null}
  </>;
}

function SelectionForm({ resource, choices, action, loading, onSave, onCancel, onReload }: {
  resource: EffectiveResource; choices: ProjectSelection[]; action: ReturnType<typeof useAdminAction>; loading: boolean;
  onSave: (value: ProjectSelection, reason: string) => void; onCancel: () => void; onReload: () => void;
}) {
  const id = useId();
  const [value, setValue] = useState(resource.selection ?? 'inherit');
  const stale = policyNeedsReload(action.failure);
  return <form method="post" className="ag-stack" aria-labelledby={id} onSubmit={event => {
    event.preventDefault();
    const reason = field(new FormData(event.currentTarget), 'reason');
    if (isIdentifier(reason)) onSave(value, reason);
  }}>
    <h4 id={id}>調整「{resource.name}」的 Project 選擇</h4>
    <PolicyFailure failure={action.failure} reload={stale ? onReload : undefined} />
    <fieldset className="policy-fields" disabled={action.busy || stale || loading} aria-labelledby={id}>
      <Field label="套用方式" required>{control => <select {...control} autoFocus name="selection" value={value}
        onChange={event => setValue(event.currentTarget.value as ProjectSelection)}>
        {choices.map(choice => <option key={choice} value={choice}>{selectionLabels[choice]}</option>)}
      </select>}</Field>
      <TextField label="變更原因代碼" name="reason" hint={idHint} required {...identifier} />
    </fieldset>
    <div className="ag-actions">
      <Button type="submit" variant="primary" disabled={action.busy || stale || loading || value === resource.selection}>儲存 Project 選擇</Button>
      <Button disabled={action.busy} onClick={event => {
        event.currentTarget.closest('tr')?.previousElementSibling?.querySelector('button')?.focus();
        onCancel();
      }}>取消</Button>
    </div>
  </form>;
}
