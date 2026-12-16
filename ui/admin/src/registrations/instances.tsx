import { useCallback, useRef, useState } from 'react';
import { Button, Field, Notice } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest, AdminSession } from '../api';
import { ReadFeedback, useAdminRead } from '../components';
import { workbenchAction } from '../workbench/workbench-auth';
import type { Item, Scope } from './reviews';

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

const reasons: Record<string, string> = {
  permission_denied: '消費端未獲授權', binding_disabled: '配給未啟用', project_suspended: '專案已暫停',
  dependency_unavailable: '相依資源無法使用', runtime_unavailable: '執行環境或佇列目前無法收件',
};

export function BindingRuntime({ item, allowed }: { item: Item; allowed: boolean }) {
  if (!allowed || item.kind !== 'agent' || !item.bindingId || !item.bindingRevision) return null;
  const r = item.runtime;
  if (!r) return <p>狀態未知 · 最後送件未知 · 版本個體數未知</p>;
  const online = r.online === 'unknown' ? '狀態未知' : r.online === 'offline' ? '離線' :
    r.reason === 'capacity_busy' ? '在線但忙碌' : '在線';
  return <div>
    <div>{r.enabled ? '配給已啟用' : '配給未啟用'} · Agent {online}</div>
    <div>{r.available ? r.ready ? '可送件' : '可送件（可排隊）' : '不可送件'} · {r.ready ? '可立即執行' : '無法立即執行'}</div>
    {r.reason && reasons[r.reason] && <div>{reasons[r.reason]}</div>}
    <div>最近觀測 · {timestamp(r.observedAt)}</div>
    <div>最後送件 · {r.lastSubmittedAt ? timestamp(r.lastSubmittedAt) : '未知'}</div>
    <div>近 90 秒可確認使用此版本的個體數 · {r.instanceCount ?? '未知'}</div>
  </div>;
}
