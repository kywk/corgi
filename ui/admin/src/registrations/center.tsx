import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';
import { Button, DataTable, EmptyState, Field, Notice, PageHeader, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest, AdminSession } from '../api';
import { Panel, ReadFeedback, useAdminRead } from '../components';
import { scopedHref } from '../routes';
import { workbenchAction } from '../workbench/workbench-auth';
import { BindingRuntime, Observations } from './instances';
import { ExportPanel } from './export';
import { ReviewDetail } from './detail';
import { blockers, elapsed, initial, kinds, listReviews, matches, needsMe, pending, reviewPath, states, views } from './reviews';
import type { Filters, Review, Scope } from './reviews';
import type { Run } from './workflow';
import { useWorkflow } from './workflow';
import './reviews.css';

type Props = { request: AdminRequest; session: AdminSession; scope: Scope; id: string; onAccessLost: () => void };
type Position = { id: string; top: number };
function scroller(element: HTMLElement) {
  const main = element.closest('main');
  return main && ['auto', 'scroll'].includes(getComputedStyle(main).overflowY) ? main : document.scrollingElement;
}

// The workbench remounts this boundary on scope or authorization changes.
export function RegistrationCenter(props: Props) {
  const [history] = useState(() => new Map<string, Record<string, Run>>());
  const [filters, setFilters] = useState(initial);
  const [pages, setPages] = useState(['']);
  const position = useRef<Position | null>(null);
  const { id, scope } = props;
  return <div className="registration-center ag-stack">
    {id ? <Application history={history} {...props} key={id} /> : <>
      <PageHeader title="註冊審核中心" />
      {workbenchAction(props.session, 'binding.export', scope) && <ExportPanel request={props.request} scope={scope}
        development={workbenchAction(props.session, 'resource.export', scope)} />}
      <FilterBar filters={filters} apply={next => { setFilters(next); setPages(['']); }} />
      <ReviewList {...props} filters={filters} pages={pages} position={position}
        change={setPages} clear={() => { setFilters({ ...initial, view: 'history' }); setPages(['']); }} />
      <small>目前範圍為 {scope.workspace_id} ／ {scope.project_id}。歷程包含所有申請狀態。</small>
    </>}
  </div>;
}

function Application({ request, session, scope, id, onAccessLost, history }: Props & { history: Map<string, Record<string, Run>> }) {
  const read = useAdminRead(useCallback(async (signal: AbortSignal) => {
    const review = await request<Review>(reviewPath(scope, id), { signal });
    if (review.registrationId !== id) throw new AdminError(404);
    return review;
  }, [request, scope, id]));
  const flow = useWorkflow(request, scope, session, id, read.reload, onAccessLost, read.loading || !!read.failure, history);
  const title = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (title.current) {
      scroller(title.current)?.scrollTo(0, 0);
      title.current.focus({ preventScroll: true });
    }
  }, []);
  return <>
    <a href={scopedHref('registrations', scope)}>← 返回申請清單</a>
    <h1 ref={title} tabIndex={-1}>申請 {id}</h1>
    <ReadFeedback resource={read} label="申請詳情" />
    <div role="status">{flow.messages.map((m, i) => <p key={i}>{m}</p>)}</div>
    {read.data && flow.can('binding.export') && <ExportPanel key={flow.epoch} request={request} scope={scope}
      client={read.data.accessClient} development={flow.can('resource.export')} />}
    {read.data && <ReviewDetail flow={flow} review={read.data} actor={session.actor.id}
      preview={workbenchAction(session, 'registration.preview', scope) ? request : undefined}
      path={reviewPath(scope, id)} onAccessLost={onAccessLost} />}
  </>;
}

function FilterBar({ filters, apply }: { filters: Filters; apply: (next: Filters) => void }) {
  const [draft, setDraft] = useState(filters);
  useLayoutEffect(() => setDraft(filters), [filters]);
  const options = {
    kind: ['申請類型', kinds], status: ['狀態', states],
    wait: ['等待時間', { short: '少於 1 小時', long: '至少 1 小時' }],
  } as const;
  return <div className="ag-stack">
    <div className="review-actions" role="group" aria-label="申請檢視">
      {(Object.keys(views) as Filters['view'][]).map(view => <Button key={view}
        variant={view === filters.view ? 'primary' : 'secondary'} aria-pressed={view === filters.view}
        onClick={() => apply({ ...filters, view, status: '', mine: false })}>{views[view]}</Button>)}
    </div>
    <form className="review-actions" onSubmit={event => {
      event.preventDefault();
      apply({ ...draft, accessClient: draft.accessClient.trim() });
    }}>
      {(Object.keys(options) as (keyof typeof options)[]).map(key =>
        <Field key={key} label={options[key][0]}>{control =>
          <select {...control} value={draft[key]} onChange={e => setDraft({ ...draft, [key]: e.target.value })}>
            <option value="">全部</option>
            {Object.entries(options[key][1]).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>}</Field>)}
      <Field label="消費端">{control => <input {...control} placeholder="Access Client ID" value={draft.accessClient}
        pattern="ac_[A-Za-z0-9_\-]{1,125}" title="請輸入 ac_ 開頭的完整識別碼"
        onChange={e => setDraft({ ...draft, accessClient: e.target.value })} />}</Field>
      <label className="admin-check"><input type="checkbox" checked={draft.mine}
        onChange={e => setDraft({ ...draft, mine: e.target.checked })} />需我處理</label>
      <Button type="submit" variant="primary">篩選</Button>
      <Button onClick={() => apply({ ...initial, view: filters.view })}>清除條件</Button>
    </form>
  </div>;
}

function ageText(age: number) {
  if (!Number.isFinite(age)) return '未提供提交時間';
  const minutes = Math.floor(age / 60000);
  return minutes < 60 ? minutes + ' 分鐘' : Math.floor(minutes / 60) + ' 小時 ' + minutes % 60 + ' 分鐘';
}

function ReviewList({ request, scope, session, filters, pages, position, change, clear }: Props & {
  filters: Filters; pages: string[]; position: RefObject<Position | null>; change: (pages: string[]) => void; clear: () => void;
}) {
  const cursor = pages.at(-1)!;
  const read = useAdminRead(useCallback((signal: AbortSignal) =>
    listReviews(request, scope, filters, cursor, signal), [request, scope, filters, cursor]));
  const list = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const saved = position.current;
    if (!read.data || !saved || !list.current) return;
    position.current = null;
    const link = Array.from(list.current.querySelectorAll('a')).find(a => a.dataset.review === saved.id);
    scroller(list.current)?.scrollTo(0, saved.top);
    (link ?? list.current).focus({ preventScroll: true });
    link?.scrollIntoView({ block: 'nearest' });
  }, [read.data, position]);
  const now = Date.parse(read.updatedAt ?? '');
  const canObserve = session.actor.kind === 'human' && !!session.actor.id && workbenchAction(session, 'instance.read', scope);
  const rows = read.data?.registrations.filter(r => matches(r, filters, session.actor.id, now));
  const next = read.data?.nextCursor;
  const empty = filters.view !== 'enabled' && !cursor && !next && !read.data?.registrations.length && !filters.kind && !filters.status && !filters.accessClient;
  return <div ref={list} tabIndex={-1}>
    <Panel title={views[filters.view]} actions={<Button disabled={read.loading} onClick={read.reload}>重新整理</Button>}>
      {read.failure instanceof AdminError && read.failure.status === 404
        ? <Notice message="無法取得申請清單。請確認專案授權與 Gateway 服務版本。" retry={read.reload} />
        : <ReadFeedback resource={read} label="申請清單" />}
      {filters.view === 'enabled' && !read.failure && rows && <>
        <Observations request={request} session={session} scope={scope} client={filters.accessClient}
          clients={[...new Set(rows.map(r => r.accessClient))]} />
        {rows.some(r => r.items.some(i => i.kind === 'agent' && i.status === 'enabled')) && <div>
          <h3>已啟用配給</h3>
          {canObserve && <p className="ag-hint">依消費端的專案授權評估。實際送件仍須驗證使用的 API Key。個體數只計入可對應此配給版本的心跳。</p>}
        </div>}
      </>}
      {rows && <>
        <p role="status">第 {pages.length} 頁 · 本頁符合 {rows.length} 筆 · {new Date(now).toLocaleString('zh-TW')} 更新</p>
        {rows.length > 0 && <p className="ag-hint">申請未提供風險等級。請開啟詳情核對工具與權限。</p>}
        {rows.length ? <DataTable className="review-table" caption="註冊申請">
          <thead><tr><th>消費端與申請</th><th>項目與狀態</th><th>{filters.view === 'enabled' ? '配給版本與相依狀態' : '相依與阻擋原因'}</th><th>提交至今</th></tr></thead>
          <tbody>{rows.map(review => {
            const { registrationId, accessClient, items } = review;
            const reasons = blockers(review);
            return <tr key={registrationId}>
              <th scope="row"><a data-review={registrationId} href={scopedHref('registrations', scope, registrationId)}
                onClick={event => {
                  if (!event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey)
                    position.current = { id: registrationId, top: scroller(event.currentTarget)?.scrollTop ?? 0 };
                }}>{accessClient} · 檢視申請 <code>{registrationId}</code></a></th>
              <td>{items.filter(i => i.kind === 'agent').length} 項需求 · {items.filter(i => i.kind === 'skill' || i.kind === 'harness').length} 項資源
                <div>{[...new Set(items.map(i => kinds[i.kind]))].join('、')}</div>
                {[...new Set(items.map(i => i.status))].map(status => <StatusBadge key={status}>
                  {states[status]} {items.filter(i => i.status === status).length}</StatusBadge>)}</td>
              <td>{filters.view === 'enabled' && items.filter(i => i.kind === 'agent' && i.status === 'enabled').map(i =>
                <div key={i.itemId}><strong>{i.name}</strong> · {i.bindingId && i.bindingRevision
                  ? i.bindingId + ' r' + i.bindingRevision : '未提供配給版本'}
                  <BindingRuntime item={i} allowed={canObserve} />
                </div>)}
                {items.some(i => needsMe(i, session.actor.id)) && <div><strong>需我處理</strong></div>}
                {reasons.length ? reasons.join('、') : items.some(pending) ? '待檢視處理條件' : '未回報阻擋原因'}</td>
              <td>{ageText(elapsed(review, now))}</td>
            </tr>;
          })}</tbody>
        </DataTable> : empty ? <EmptyState title="尚無申請" heading="h3" text="請確認消費端已獲申請權限並提交需求。" />
          : <div>本頁沒有符合的申請。<Button onClick={clear}>清除條件並查看歷程</Button></div>}
      </>}
      {(cursor || next) && <div className="review-actions">
        <Button disabled={!cursor || read.loading} onClick={() => change(pages.slice(0, -1))}>上一頁</Button>
        <Button disabled={!next || read.loading} onClick={() => next && change([...pages, next])}>下一頁</Button>
      </div>}
    </Panel>
  </div>;
}
