import { useCallback, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError, adminResources } from '../api';
import type { AdminRequest, AdminSession, GatewayTask } from '../api';
import { ReadFeedback, useAdminRead } from '../components';
import { scopedHref } from '../routes';
import { workbenchAction } from '../workbench/workbench-auth';
import type { Impact, Item, Scope } from './reviews';
import type { Workflow } from './workflow';

type Instance = {
  instanceId: string; lastSeen: string; expiresAt: string;
  appName?: string; appVersion?: string; sdkLanguage?: string; sdkVersion?: string; manifestHash?: string;
};
type Page = { onlineCount: number; instances: Instance[]; nextCursor?: string };
type Props = { request: AdminRequest; scope: Scope; client: string };

export function listInstances({ request, scope, client }: Props, cursor: string, signal: AbortSignal) {
  const params = new URLSearchParams({ limit: '50' });
  if (cursor) params.set('cursor', cursor);
  const root = '/workspaces/' + encodeURIComponent(scope.workspace_id) + '/projects/' + encodeURIComponent(scope.project_id);
  return request<Page>(root + '/access-clients/' + encodeURIComponent(client) + '/instances?' + params, { signal });
}

function timestamp(value: string) {
  return <time dateTime={value}>{new Date(value).toLocaleString('zh-TW', { hour12: false })}</time>;
}

export function InstanceResults({ page, number, updated }: { page: Page; number: number; updated: string }) {
  const { instances, onlineCount } = page;
  const versions = new Map<string, number>();
  for (const i of instances) {
    const version = [i.appName ?? '應用未回報', i.appVersion ?? '版本未回報', i.sdkLanguage ?? 'SDK 未回報',
      i.sdkVersion ?? '版本未回報'].join(' · ');
    versions.set(version, (versions.get(version) ?? 0) + 1);
  }
  return <>
    <div role="status">
      <strong>近 90 秒在線 {onlineCount} 個執行個體</strong> · 第 {number} 頁 · 本頁 {instances.length} 筆 · {timestamp(updated)} 查詢
      {number === 1 && instances.length > 0 && <p>最後觀測（心跳） · {timestamp(instances[0].lastSeen)}</p>}
    </div>
    {!instances.length ? number > 1 ? <p>本頁已無有效紀錄，請回到第一頁更新。</p> : <>
      <p>尚未收到服務回報。沒有有效觀測資料，可能未回報個體 ID 或紀錄已到期。</p>
      <details><summary>串接指南</summary>
        確認 SDK 已啟動此專案的心跳，並在成功的請求中附上每個程序隨機產生的 Corgi-Instance-Id（UUID）。
        請勿使用主機名稱或私人路徑。詳見 docs/guides/consumer-integration.md。
      </details>
    </> : <>
      <h4>本頁回報版本（含超過 90 秒的保留紀錄）</h4>
      <ul>{[...versions].map(([version, count]) => <li key={version}>{version} × {count}</li>)}</ul>
      <div className="instance-list">{instances.map(i => <details key={i.instanceId}>
        <summary>{i.appName ?? '未提供應用名稱'} · {i.appVersion ?? '未提供版本'} · {timestamp(i.lastSeen)} · {i.instanceId}</summary>
        <dl>
          <div><dt>最後觀測</dt><dd>{timestamp(i.lastSeen)}</dd></div>
          <div><dt>紀錄到期</dt><dd>{timestamp(i.expiresAt)}</dd></div>
          <div><dt>SDK</dt><dd>{i.sdkLanguage ?? '語言未回報'} · {i.sdkVersion ?? '版本未回報'}</dd></div>
          <div><dt>Manifest 摘要</dt><dd><code>{i.manifestHash ?? '未回報'}</code></dd></div>
        </dl>
      </details>)}</div>
    </>}
  </>;
}

export function Observations({ session, clients, ...props }: Props & { session: AdminSession; clients: string[] }) {
  const [selected, select] = useState('');
  if (session.actor.kind !== 'human' || !session.actor.id || !workbenchAction(session, 'instance.read', props.scope))
    return <p>未獲此專案的執行個體觀測權限，請洽 Workspace 管理者。</p>;
  const client = props.client || (clients.includes(selected) ? selected : '');
  return <section className="ag-stack">
    <h3>執行個體觀測</h3>
    {!props.client && <div className="review-actions">
      <Field label="本頁消費端">{control =>
        <select {...control} value={client} onChange={event => select(event.target.value)} disabled={!clients.length}>
          <option value="">{clients.length ? '選擇消費端查看心跳' : '本頁沒有可選的消費端'}</option>
          {clients.map(id => <option key={id} value={id}>{id}</option>)}
        </select>}</Field>
      <span>也可在上方輸入完整消費端 ID 篩選。</span>
    </div>}
    {client && <InstancePages {...props} client={client} key={client} />}
  </section>;
}

function InstancePages({ request, scope, client }: Props) {
  const [pages, setPages] = useState(['']);
  const heading = useRef<HTMLHeadingElement>(null);
  const cursor = pages.at(-1)!;
  const read = useAdminRead(useCallback((signal: AbortSignal) =>
    listInstances({ request, scope, client }, cursor, signal), [request, scope, client, cursor]));
  const next = read.data?.nextCursor;
  function move(stack: string[]) {
    heading.current?.focus();
    setPages(stack);
  }
  return <div className="ag-stack">
    <h4 tabIndex={-1} ref={heading}>{client} · 此專案的消費端心跳</h4>
    <p>在線數按最近成功心跳未滿 90 秒的個體 ID 去重，涵蓋所有頁面。心跳無法判斷 Agent 是否離線、可否送件或使用哪個配給版本。</p>
    <div className="review-actions">
      <Button onClick={() => cursor ? move(['']) : read.reload()}>{cursor ? '回第一頁更新' : '更新觀測'}</Button>
      <Button disabled={!cursor || read.loading} onClick={() => move(pages.slice(0, -1))}>上一頁個體</Button>
      <Button disabled={!next || read.loading || !!read.failure} onClick={() => next && move([...pages, next])}>下一頁個體</Button>
    </div>
    {read.failure instanceof AdminError && read.failure.status === 403
      ? <Notice message="無權查看執行個體，請聯絡 Workspace 管理者確認專案權限。" retry={read.reload} />
      : read.failure instanceof AdminError && read.failure.status === 404
      ? <Notice message="找不到可見的消費端，請確認專案與消費端 ID。" />
      : <ReadFeedback resource={read} label="執行個體觀測" />}
    {!read.failure && !read.loading && read.data && <InstanceResults page={read.data} number={pages.length} updated={read.updatedAt!} />}
  </div>;
}

export function latestVisibleTask(scope: Scope, tasks: GatewayTask[], related: string[]) {
  const ids = new Set(related);
  return tasks.find(t => t.workspace_id === scope.workspace_id && t.project_id === scope.project_id && ids.has(t.task_id));
}

// Preview can span multiple revisions. Only attribute tasks when the pin is unambiguous.
export function LastSubmission({ item, impact, client, flow }: {
  item: Item; impact: Impact; client: string; flow: Workflow;
}) {
  const [cursor, search] = useState<string>();
  const { request, scope, can } = flow;
  const settings = can('settings.read');
  const allowed = settings || can('statistics.read');
  const pin = impact.bindings[0];
  const exact = impact.bindings.length === 1 && pin.bindingId === item.bindingId && pin.bindingRevision === item.bindingRevision &&
    impact.clients?.length === 1 && impact.clients[0] === client;
  const read = useAdminRead(useCallback(async (signal: AbortSignal) => {
    // Gateway lists newest first. Stop at the first match and discard unrelated tasks.
    const page = await adminResources(request).tasks({
      workspace: scope.workspace_id, project: scope.project_id, view: settings ? undefined : 'statistics',
      status: '', query: '', limit: 100, cursor,
    }, signal);
    const match = latestVisibleTask(scope, page.tasks, impact.tasks ?? []);
    return { match, next: page.next_cursor };
  }, [request, scope, settings, cursor, impact]), undefined, cursor !== undefined && allowed && exact);
  if (!allowed) return <p>最後送件 · 未獲任務查詢權限。</p>;
  if (!exact) return <p>最後送件 · 無法從預覽確認單一配給版本，請逐筆核對關聯任務。</p>;
  if (!impact.tasks?.length) return <p>最後送件 · 預覽中沒有關聯任務。</p>;
  const { match, next } = read.data ?? {};
  return <section>
    <h4>最後送件 · {pin.bindingId} r{pin.bindingRevision}</h4>
    <p>依本次預覽的關聯任務建立時間查核，心跳不計入送件。</p>
    <Button aria-disabled={read.loading} onClick={() => {
      if (read.loading) return;
      if (!match && next && !read.failure) search(next);
      else if (cursor === '') read.reload();
      else search('');
    }}>{!match && next && !read.failure ? '繼續查詢較早任務' : '查詢最後送件'}</Button>
    <ReadFeedback resource={read} label="關聯任務" />
    <div role="status">{!read.failure && !read.loading && read.data && (match ?
      <a href={scopedHref('tasks', scope, match.task_id)}>{timestamp(match.created_at)} · {match.task_id}</a> :
      next ? '本頁尚未比對到關聯任務。' : '沒有可見的關聯任務，送件時間未知。')}</div>
  </section>;
}
