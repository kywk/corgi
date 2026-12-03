import { useCallback, useMemo, useRef, useState } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import type { BadgeTone } from '@agent-gateway/ui';
import { AdminError } from './api';
import type { AdminRequest, AdminSession } from './api';
import { DateTime, isIdentifier, Panel, ReadFeedback, useAdminAction, useAdminRead } from './components';
import { money } from './enterprise/costs';
import { ResourceEntry } from './enterprise/task-agent-configuration';
import { adminHref } from './routes';
import { legacyScopeForProject, workbenchAction, workbenchHref, workbenchScopeQuery } from './workbench-auth';
import type { WorkbenchScope } from './workbench-auth';
import type { PublicationTarget } from './workbench-api';
import { rehearsalAPI } from './workbench-rehearsal-api';
import type { RehearsalCandidate, RehearsalFault, RehearsalRun, RehearsalStatus, RehearsalTarget } from './workbench-rehearsal-api';
import { DetailHeader } from './workbench-shell';
import './workbench-rehearsal.css';

type RehearsalAPI = ReturnType<typeof rehearsalAPI>;
const faultLabels: Record<RehearsalFault, string> = {
  normal: '正常請求',
  first_connect_timeout: '首個可用 Agent 連線逾時',
  all_connect_timeout: '所有可用 Agent 連線逾時',
  response_timeout: '上游回應逾時，送達結果未知',
};
const statusLabels: Record<RehearsalStatus, [string, BadgeTone]> = {
  succeeded: ['成功', 'success'], failed: ['失敗', 'danger'], blocked: ['受阻', 'active'], unknown: ['結果未知', 'active'],
};
const outcomeLabels: Record<RehearsalCandidate['outcome'], [string, BadgeTone]> = {
  succeeded: statusLabels.succeeded, blocked: statusLabels.blocked, unknown: statusLabels.unknown,
  not_sent: ['確認未送達', 'danger'], skipped: ['已略過', 'neutral'], not_reached: ['未輪到', 'neutral'],
};
const reasonLabels: Record<string, string> = {
  no_eligible_candidate: '沒有可調度的候選 Agent', provider_connect_failed: '上游連線逾時，已確認未送達',
  outcome_unknown: '模擬送達結果未知，停止備援', policy_denied: '模型、授權或政策未放行',
  not_found: 'Agent 或目前的分配已不可用', resource_revoked: '資源版本已撤銷',
  resource_policy_emergency_disabled: '資源遭緊急封鎖', project_concurrency_exhausted: '已達 Project 併行上限',
  model_budget_exhausted: '已達 Project 模型請求額度',
  model_cost_budget_exhausted: '模型預留金額超出 Project 硬上限',
  model_cost_route_unavailable: '此模型路徑不具備硬上限要求的費率或計量條件',
};

export function canReadRehearsals(session: AdminSession, scope: WorkbenchScope) {
  if (session.actor?.kind !== 'human' || !scope.workspace_id || !scope.project_id) return false;
  if (workbenchAction(session, 'evaluation.run', scope) || workbenchAction(session, 'roles.assign')) return true;
  const legacy = legacyScopeForProject(session, scope);
  return Boolean(legacy && session.grants?.some(grant => grant.role === 'platform_admin' &&
    grant.permissions?.includes('agent.evaluation.read') &&
    (!grant.scope.project_id || grant.scope.project_id === legacy.project_id) &&
    (!grant.scope.workspace_id || grant.scope.workspace_id === legacy.workspace_id)));
}

export function rehearsalHref(scope: WorkbenchScope, route: { run_id?: string; before_run_id?: string } = {}) {
  return adminHref('workbench', { id: 'rehearsal', query: { ...workbenchScopeQuery(scope), ...route } });
}

function targetKey(target: PublicationTarget) { return `${target.type}:${target.id}`; }
function targetLabel(target: PublicationTarget) { return `${target.type === 'group' ? 'Group' : 'Agent'} · ${target.id}`; }
function isDenied(failure: unknown) { return failure instanceof AdminError && [401, 403, 404].includes(failure.status); }

export function WorkbenchRehearsalPage({ request, scope, query }: { request: AdminRequest; scope: Required<WorkbenchScope>; query: URLSearchParams }) {
  const { workspace_id, project_id } = scope;
  const api = useMemo(() => rehearsalAPI(request, workspace_id, project_id), [request, workspace_id, project_id]);
  const runID = query.get('run_id');
  if (runID !== null) {
    return isIdentifier(runID) ? <RehearsalDetail key={runID} api={api} scope={scope} id={runID} /> :
      <Notice message="找不到這筆演練紀錄。" />;
  }
  const before = query.get('before_run_id') ?? '';
  return <RehearsalHome api={api} scope={scope} before={before} />;
}

function RehearsalHome({ api, scope, before }: { api: RehearsalAPI; scope: Required<WorkbenchScope>; before: string }) {
  const catalog = useAdminRead(api.targets);
  const history = useAdminRead(useCallback(signal => api.runs(before, signal), [api, before]));
  const action = useAdminAction();
  const pending = useRef<{ intent: string; key: string } | undefined>(undefined);
  const [selection, select] = useState('');
  const [fault, setFault] = useState<RehearsalFault>('normal');
  const [latest, setLatest] = useState<RehearsalRun>();
  const target = catalog.data?.targets.find(item => targetKey(item) === selection) ?? catalog.data?.targets[0];
  const unavailable = isDenied(catalog.failure) || isDenied(history.failure) || isDenied(action.failure);
  const refresh = () => { action.reset(); setLatest(undefined); catalog.reload(); history.reload(); };
  const publication = catalog.data;
  const enabled = Boolean(publication?.can_run && !catalog.loading && !catalog.error && !action.busy);

  return <>
    <PageHeader title="調度演練" description="依目前發布設定驗證選路與備援，使用隔離情境記錄每次候選及費用狀態。"
      actions={<a className="button" href={workbenchHref('workbench', scope)}>返回專案工作台</a>} />
    {unavailable ? <Notice message="這個 Project 的隔離演練目前無法存取。" retry={refresh} retryLabel="重新檢查存取權" /> : <>
      <ReadFeedback resource={catalog} label="已發布的調用目標" />
      {publication && !catalog.error ? <Panel title="已發布的調用目標" actions={<Button compact disabled={catalog.loading || action.busy}
        onClick={refresh}>重新整理</Button>}>
        {target ? <>
          {publication.can_run ? <form method="post" aria-label="執行調度演練" onSubmit={event => {
            event.preventDefault();
            if (!enabled) return;
            void action.run(async () => {
              const revision = publication.publication_revision;
              const intent = JSON.stringify([target.type, target.id, revision, fault]);
              if (!pending.current || pending.current.intent !== intent) pending.current = { intent, key: crypto.randomUUID() };
              const run = await api.start({ type: target.type, id: target.id }, revision, fault, pending.current.key);
              pending.current = undefined;
              setLatest(run);
              if (before) window.location.hash = rehearsalHref(scope);
              else history.reload();
            });
          }}>
            <fieldset className="rehearsal-fields" disabled={!enabled}>
              <legend className="ag-sr-only">演練設定</legend>
              <Field label="調用目標">{control => <select {...control} name="target" value={targetKey(target)} onChange={event => {
                select(event.currentTarget.value); action.reset(); setLatest(undefined);
              }}>
                {publication.targets.map(item => <option key={targetKey(item)} value={targetKey(item)}>{targetLabel(item)}</option>)}
              </select>}</Field>
              <Field label="演練情境">{control => <select {...control} name="fault" value={fault} onChange={event => {
                setFault(event.currentTarget.value as RehearsalFault); action.reset(); setLatest(undefined);
              }}>
                {Object.entries(faultLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
              </select>}</Field>
              <Button variant="primary" type="submit">{action.busy ? '執行中…' : '執行演練'}</Button>
            </fieldset>
          </form> : <p>目前可查閱紀錄，執行演練未開放。</p>}
          {action.error ? <Notice message={action.error} retry={action.failure instanceof AdminError &&
            action.failure.code === 'version_conflict' ? refresh : undefined} retryLabel="重新載入發布目標" /> : null}
          <RehearsalTopology project={scope.project_id} target={target} revision={publication.publication_revision} />
        </> : <EmptyState heading="h3" title="此 Project 尚未發布 Agent 或 Group" />}
      </Panel> : null}
      <div role="status" className="ag-sr-only">{latest ? `演練完成，${statusLabels[latest.status][0]}。` : ''}</div>
      {latest ? <RehearsalResult run={latest} detailHref={rehearsalHref(scope, { run_id: latest.run_id })} /> : null}
      <Panel title="演練歷程" flush>
        <div className="admin-table-feedback"><ReadFeedback resource={history} label="演練歷程" /></div>
        {history.data?.runs.length ? <DataTable caption="隔離調度演練歷程">
          <thead><tr><th scope="col">演練</th><th scope="col">情境</th><th scope="col">結果</th><th scope="col">時間</th></tr></thead>
          <tbody>{history.data.runs.map(run => <tr key={run.run_id}>
            <th scope="row"><a href={rehearsalHref(scope, { run_id: run.run_id })}>{targetLabel(run.target)}</a>
              <small className="admin-subline">發布 v{run.publication_revision}</small></th>
            <td>{faultLabels[run.fault]}</td><td><RunStatus status={run.status} /></td><td><DateTime value={run.created_at} /></td>
          </tr>)}</tbody>
        </DataTable> : history.data ? <EmptyState heading="h3" title="此頁沒有演練紀錄" /> : null}
        {before || history.data?.next_before_run_id ? <nav className="rehearsal-pagination ag-actions" aria-label="演練歷程分頁">
          {before ? <a className="button" href={rehearsalHref(scope)}>最新紀錄</a> : null}
          {history.data?.next_before_run_id ? <a className="button" href={rehearsalHref(scope, { before_run_id: history.data.next_before_run_id })}>較早紀錄</a> : null}
        </nav> : null}
      </Panel>
    </>}
  </>;
}

function RehearsalTopology({ project, target, revision }: { project: string; target: RehearsalTarget; revision: number }) {
  return <ol className="rehearsal-topology" aria-label="已發布調用拓樸">
    <li><small>Project</small><strong>{project}</strong></li>
    <li><small>{target.type === 'agent' ? '直呼 Agent' : target.strategy === 'ordered' ? '依序備援' : '輪流分流'}</small>
      <strong>{target.id}</strong><small>發布 v{revision}</small></li>
    <li><small>發布成員</small><ul>{target.agent_ids.map(id => <li key={id}><strong>{id}</strong></li>)}</ul></li>
  </ol>;
}

function RehearsalDetail({ api, scope, id }: { api: RehearsalAPI; scope: WorkbenchScope; id: string }) {
  const run = useAdminRead(useCallback(signal => api.run(id, signal), [api, id]));
  return <>
    <DetailHeader title="調度演練明細" id={id} backHref={rehearsalHref(scope)} backLabel="返回調度演練" focusHeading />
    <ReadFeedback resource={run} label="演練明細" />
    {run.data ? <RehearsalResult run={run.data} /> : null}
  </>;
}

function RunStatus({ status }: { status: RehearsalStatus }) {
  const [label, tone] = statusLabels[status];
  return <StatusBadge tone={tone}>{label}</StatusBadge>;
}

function RehearsalResult({ run, detailHref }: { run: RehearsalRun; detailHref?: string }) {
  return <Panel title={detailHref ? '演練結果' : '調度與候選紀錄'} actions={<RunStatus status={run.status} />}>
    <div className="rehearsal-result-summary ag-stack">
      <p>{targetLabel(run.target)} · 發布 v{run.publication_revision} · {faultLabels[run.fault]}</p>
      {run.reason_code ? <p>{reasonLabels[run.reason_code] ?? run.reason_code}</p> : null}
      {detailHref ? <p><a href={detailHref}>開啟演練明細</a></p> :
        <p>執行者 <code>{run.requested_by}</code> · <DateTime value={run.created_at} /></p>}
    </div>
    <ol className="rehearsal-candidates" aria-label="候選調用順序">
      {run.candidates.map(step => <li key={step.agent_id}><RehearsalStep step={step} showResources={!detailHref} /></li>)}
    </ol>
  </Panel>;
}

function RehearsalStep({ step, showResources }: { step: RehearsalCandidate; showResources: boolean }) {
  const [label, tone] = outcomeLabels[step.outcome];
  const snapshot = step.snapshot;
  const ceiling = step.pending_cost_ceiling;
  return <>
    <div className="rehearsal-step-heading"><strong>{step.agent_id}</strong><StatusBadge tone={tone}>{label}</StatusBadge></div>
    {snapshot ? <p>Provider／Model <code>{snapshot.provider_id}／{snapshot.provider_model_id}</code></p> : null}
    {step.reason_code ? <p>{reasonLabels[step.reason_code] ?? step.reason_code}</p> : null}
    {step.cost_state === 'unknown' ? <p>演練費用未知{ceiling ? <> · 模擬預留上限 {money(ceiling.amount_micros, ceiling.currency, true)}（費率 v{step.price_version}）</> : ' · 無生效費率可估上限'}</p> :
      step.cost_state === 'released' ? <p>模擬預留已釋放</p> : null}
    {snapshot ? <p className="admin-subline">公司版 v{snapshot.company_revision} · 分配版 v{snapshot.assignment_revision} · 模型版 v{snapshot.model_version} · 政策版 v{snapshot.policy_version}</p> : null}
    {showResources && snapshot?.agent_resources?.entries.length ? <details className="admin-details">
      <summary>當次有效資源</summary>
      <ul>{snapshot.agent_resources.entries.map((entry, index) => <li key={index}><ResourceEntry entry={entry} /></li>)}</ul>
    </details> : null}
  </>;
}
