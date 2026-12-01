import { useCallback, useId, useState } from 'react';
import { Button, DataTable, EmptyState, Field, StatusBadge } from '@agent-gateway/ui';
import { DateTime, Panel, useAdminRead } from '../components';
import type { ProjectOption } from '../enterprise/model';
import { agentResourcesHref } from '../routes';
import type { PolicyImpact, PolicyPreflight, PolicyRules, ResourcePolicyAPI } from './api';
import { PolicyProblems, PolicyReadFeedback, RuleSummary, policyReason, stateLabels } from './presentation';

export function ProjectPolicyScope({ settings, projects, revision }: {
  settings: PolicyRules; revision: number; projects: ReturnType<typeof useAdminRead<ProjectOption[]>>;
}) {
  const [filter, setFilter] = useState('');
  const [states, setStates] = useState('');
  const byProject = new Map(settings.project_overrides.map(({ project_id, rule }) => [project_id, rule]));
  const names = new Map((projects.failure ? [] : projects.data ?? []).map(project => [project.id, project]));
  const known = new Map(names);
  for (const id of byProject.keys()) if (!known.has(id)) known.set(id, { id, name: id });
  const term = filter.trim().toLocaleLowerCase('zh-TW');
  const items = Array.from(known.values()).filter(({ id, name }) => {
    const rule = byProject.get(id) ?? settings.baseline;
    return (!term || name.toLocaleLowerCase('zh-TW').includes(term)) && (!states || rule.state === states);
  });
  return <>
    <div className="policy-baseline">
      <div className="policy-inline"><h4>所有 Project 的基準</h4>
        <StatusBadge tone={revision ? 'success' : 'neutral'}>{revision ? `生效政策 v${revision}` : '尚未發布政策'}</StatusBadge></div>
      <RuleSummary rule={settings.baseline} />
    </div>
    <PolicyReadFeedback read={projects} label="可見 Project" />
    {known.size ? <>
      <search className="policy-fields" aria-label="篩選 Project 適用規則">
        <Field label="找 Project">{control => <input {...control} name="filter" type="search" value={filter}
          onChange={event => setFilter(event.currentTarget.value)} />}</Field>
        <Field label="政策狀態">{control => <select {...control} name="state" value={states} onChange={event => setStates(event.currentTarget.value)}>
          <option value="">全部狀態</option>
          {Object.entries(stateLabels).map(([state, label]) => <option key={state} value={state}>{label}</option>)}
        </select>}</Field>
      </search>
      {items.length ? <DataTable className="policy-table policy-scroll-rows" caption="可見 Project 設定範圍">
        <thead><tr><th scope="col">Project</th><th scope="col">政策來源</th><th scope="col">設定規則</th></tr></thead>
        <tbody>{items.map(({ id, name }) => <tr key={id}>
          <th scope="row">{names.has(id) ?
            <a className="admin-row-link" href={agentResourcesHref(id)}>{name}</a> : name}</th>
          <td>{byProject.has(id) ? 'Project 例外' : '平台基準'}</td>
          <td><RuleSummary rule={byProject.get(id) ?? settings.baseline} /></td>
        </tr>)}</tbody>
      </DataTable> : <p className="ag-hint">沒有符合條件的 Project。</p>}
    </> : projects.data ? <p className="ag-hint">此身分目前看不到個別 Project。</p> : null}
  </>;
}

const impactLabels: Record<keyof PolicyImpact, string> = {
  added: '新增', removed: '移除', required: '強制', conflicts: '衝突', stale_configurations: '待更新設定',
};

const impactRowLabels: Record<string, string> = { ...impactLabels, conflict: '衝突', stale_configuration: '待更新設定' };

export function PreflightImpact({ api, preflight, projects }: { api: ResourcePolicyAPI; preflight: PolicyPreflight; projects: ProjectOption[] }) {
  const [cursor, setCursor] = useState('');
  const { preflight_id: id, impact, blockers } = preflight;
  const read = useAdminRead(useCallback(signal => api.impacts(id, cursor, signal), [api, id, cursor]));
  const names = new Map(projects.map(project => [project.id, project.name]));
  return <section className="ag-stack" aria-label="預檢與可見影響">
    <div className="policy-inline"><h4>預檢與可見影響</h4>
      <StatusBadge tone={blockers.length ? 'danger' : 'success'}>{blockers.length ? '預檢受阻' : '預檢通過'}</StatusBadge>
      {preflight.at ? <DateTime value={preflight.at} /> : null}
    </div>
    <dl className="policy-impact-counts">{Object.entries(impactLabels).map(([key, label]) => <div key={key}>
      <dt>{label}</dt><dd>{impact[key as keyof PolicyImpact].toLocaleString('zh-TW')}</dd>
    </div>)}</dl>
    {blockers.length ? <PolicyProblems problems={blockers} /> : null}
    <PolicyReadFeedback read={read} label="可見影響明細" />
    {read.data?.impacts.length ? <DataTable className="policy-table" caption="預檢影響明細">
      <thead><tr><th scope="col">可見範圍</th><th scope="col">變更</th><th scope="col">固定版本／原因</th></tr></thead>
      <tbody>{read.data.impacts.map((row, index) => <tr key={index}>
        <th scope="row">{names.get(row.project_id) ?? row.project_id}
          {row.workspace_id || row.agent_id ? <span className="admin-subline">{[row.workspace_id, row.agent_id].filter(Boolean).join(' · ')}</span> : null}
        </th>
        <td>{impactRowLabels[row.kind] ?? row.kind}{row.field ? <code className="admin-subline">{row.field}</code> : null}</td>
        <td>{row.resource_revision ? `資源 v${row.resource_revision}` : null}
          {row.problem ? <span className="admin-subline">{policyReason(row.problem.code)}{row.problem.field && row.problem.field !== row.field
            ? <> · <code>{row.problem.field}</code></> : null}</span> : null}
          {!row.resource_revision && !row.problem ? '—' : null}</td>
      </tr>)}</tbody>
    </DataTable> : read.data ? <p className="ag-hint">此頁沒有影響明細。</p> : null}
    <PolicyPagination cursor={cursor} next={read.data?.next_cursor} onPage={setCursor} />
  </section>;
}

export function PolicyPagination<T extends string | number>({ cursor, next, onPage }: { cursor: T; next?: T; onPage: (cursor: T) => void }) {
  if (!cursor && !next) return null;
  const first = typeof cursor === 'number' ? 0 : '';
  return <nav className="admin-pagination" aria-label="明細分頁">
    {cursor ? <Button compact onClick={() => onPage(first as T)}>返回第一頁</Button> : <span />}
    {next ? <Button compact onClick={() => onPage(next)}>下一頁</Button> : null}
  </nav>;
}

export function PolicyHistory({ api, projects }: { api: ResourcePolicyAPI; projects: ProjectOption[] }) {
  const detailId = useId();
  const [before, setBefore] = useState(0);
  const [selection, setSelection] = useState<number>();
  const read = useAdminRead(useCallback(signal => api.history(before || undefined, signal), [api, before]));
  const selected = !read.failure ? read.data?.revisions.find(item => item.revision === selection) : undefined;
  const names = new Map(projects.map(({ id, name }) => [id, name]));
  return <Panel title="政策版本紀錄" heading="h3">
    <div className="ag-stack">
      <PolicyReadFeedback read={read} label="政策版本紀錄" />
      {read.data?.revisions.length ? <DataTable className="policy-table" caption="政策版本紀錄">
        <thead><tr><th scope="col">政策</th><th scope="col">平台基準</th><th scope="col">發布時間</th><th scope="col">覆核／原因</th></tr></thead>
        <tbody>{read.data.revisions.map(row => <tr key={row.revision}>
          <th scope="row"><Button compact variant="quiet" aria-expanded={selection === row.revision}
            aria-controls={selection === row.revision ? detailId : undefined} onClick={() => {
            setSelection(value => value === row.revision ? undefined : row.revision);
          }}>政策 v{row.revision}</Button>{row.settings.project_overrides.length ?
            <span className="admin-subline">{row.settings.project_overrides.length} 個 Project 例外</span> : null}</th>
          <td><RuleSummary rule={row.settings.baseline} /></td>
          <td>{row.published_at ? <DateTime value={row.published_at} /> : '—'}</td>
          <td>{row.review?.decision === 'approved' ? '已核准' : '—'}{row.reason ? <span className="admin-subline">{row.reason}</span> : null}</td>
        </tr>)}</tbody>
      </DataTable> : read.data ? <EmptyState title="尚未發布政策" heading="h3" /> : null}
      {selected ? <section id={detailId} className="ag-stack policy-baseline" aria-label={`政策 v${selected.revision} 的設定`}>
        <h4>政策 v{selected.revision} 的設定</h4>
        <p className="ag-hint">{selected.previous_revision ? `前一版 v${selected.previous_revision}` : '首個發布版'}</p>
        <dl className="ag-stack">
          <div><dt>平台基準</dt><dd><RuleSummary rule={selected.settings.baseline} /></dd></div>
          {selected.settings.project_overrides.map(({ project_id, rule }) => <div key={project_id}>
            <dt>{names.get(project_id) ?? project_id}</dt><dd><RuleSummary rule={rule} /></dd>
          </div>)}
          {selected.author ? <div><dt>作者</dt><dd><code>{selected.author.id}</code></dd></div> : null}
          {selected.review ? <div><dt>覆核者</dt><dd><code>{selected.review.actor.id}</code></dd></div> : null}
          {selected.published_by ? <div><dt>發布者</dt><dd><code>{selected.published_by.id}</code></dd></div> : null}
        </dl>
      </section> : null}
      <PolicyPagination cursor={before} next={read.data?.next_before_revision} onPage={value => { setSelection(undefined); setBefore(value); }} />
    </div>
  </Panel>;
}
