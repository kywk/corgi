import { useMemo, useState } from 'react';
import { Button, StatusBadge } from '@agent-gateway/ui';
import { AdminError } from '../api';
import type { AdminRequest, AdminScope, AdminSession } from '../api';
import { DateTime, Panel, ReadFeedback } from '../components';
import { taskReasons } from '../operations';
import { RudyEntry, rudyScopeAllowed } from '../rudy/rudy-context';
import { inboxRows, itemHref, readInbox, sourceLabels } from './overview-client';
import type { InboxItem, Kind } from './overview-client';
import { useLive } from './overview-live';
import type { OverviewWindow } from './overview-model';
import { utcBoundary } from './overview-links';
import { useAccessRecovery } from './scoped-client';

const impact: Record<Kind, string> = {
  provider: '推論服務無法使用', review: '草稿等待發布審核', key: '到期後呼叫將遭拒絕',
  budget: '請檢查本期用量', task: '任務執行失敗',
};
const reasons = new Map([
  ...Object.entries(taskReasons),
  ['provider_unavailable', '已啟用但不可用'], ['pending_review', '等待審核'],
  ['warning', '達預算警示門檻'], ['shadow_limit_reached', '影子模式達上限'],
  ['hard_limit_reached', '達硬上限，後續呼叫可能受限'],
  ...[1, 7, 30].map(days => [`key_expiring_${days}d`, `${days} 天內到期`] as const),
]);
const severityLabels = { critical: '立即處理', action: '待處理', warning: '警告', history: '歷史' };
const actions = { provider: '查看服務', review: '查看待審草稿', key: '管理 Key', budget: '查看預算', task: '查看任務證據' };

function Item({ item, session, period, back }: {
  item: InboxItem; session: AdminSession; period: OverviewWindow; back: string;
}) {
  const { kind, scope, severity, source_id: id, reason_code: reason } = item;
  const href = itemHref(session, item, period, back);
  return <li>
    <div>
      <StatusBadge tone={severity === 'critical' ? 'danger' : severity === 'history' ? 'neutral' : 'active'}>
        {severityLabels[severity]} · {sourceLabels[kind]}
      </StatusBadge>
      <strong>{reasons.get(reason) ?? reason} · {impact[kind]}</strong>
      <small>{[scope.workspace_id, scope.project_id].filter(Boolean).join(' / ') || '平台'} · <code>{id}</code>
        {' · '}<DateTime value={item.occurred_at} utc /></small>
    </div>
    {href ? <a href={href}>{actions[kind]}</a> : null}
    {href && (kind === 'provider' || kind === 'task') && rudyScopeAllowed(session, scope)
      ? <RudyEntry source={{ scope, reasonCode: reason, ...(kind === 'task' ? { taskId: id } : { providerId: id }) }} /> : null}
  </li>;
}

export function OverviewInbox({ request, session, scope, period, refresh, back, onAccessLost }: {
  request: AdminRequest; session: AdminSession; scope: AdminScope; period: OverviewWindow;
  refresh: number; back: string; onAccessLost: () => void;
}) {
  const [page, setPage] = useState<{ kind?: Kind; cursor?: string; version?: number }>({});
  const { kind } = page;
  const cursor = page.version === refresh ? page.cursor : undefined;
  const read = useMemo(() => readInbox(request, scope, period, kind, cursor),
    [request, scope.workspace_id, scope.project_id, period.from, period.before, kind, cursor]);
  const result = useLive(read, true, refresh, !cursor);
  const missing = result.failure instanceof AdminError && result.failure.status === 404 && !result.failure.code;
  const denied = useAccessRecovery(missing ? undefined : result.failure, onAccessLost);
  if (denied) return null;
  const data = result.data;
  const { known, visible } = data ? inboxRows(data, scope) : { known: new Set<Kind>(), visible: [] };
  return <Panel title="待處理與歷史異常" actions={kind || cursor ? <Button compact onClick={() => setPage({})}>回到全部待辦</Button> : undefined}>
    <div className="overview-context">
      <span>{[scope.workspace_id, scope.project_id].filter(Boolean).join(' / ') || '全部已授權範圍'}</span>
      <span>任務建立時間 {utcBoundary(period.from)} 至 {utcBoundary(period.before)}（UTC，不含結束日）</span>
      <span>其他來源依目前狀態，皆不限 Agent 與幣別。</span>
      {data ? <span>快照 <DateTime value={data.as_of} utc /></span> : null}
    </div>
    {missing ? <p>此 Gateway 尚未提供維運待辦。</p> : <ReadFeedback resource={result} label="待辦" />}
    {result.error && !missing ? <p>{cursor ? '無法延續快照，請回到全部待辦重新查詢。' : '待辦未取得，無法判定。'}
      {result.updatedAt ? <>最後成功 <DateTime value={result.updatedAt} utc /></> : null}</p> : null}
    {data ? <>
      <div className="overview-sources">
        {data.sources.map(source => <div key={source.kind}>
          {known.has(source.kind)
            ? <Button compact disabled={kind === source.kind && !cursor} onClick={() => setPage({ kind: source.kind })}>
              {sourceLabels[source.kind]} {source.total} 件</Button>
            : <StatusBadge tone="neutral">{sourceLabels[source.kind]} 未知</StatusBadge>}
          <small>最後成功 {source.last_success_at ? <DateTime value={source.last_success_at} utc /> : '未取得'}</small>
        </div>)}
      </div>
      {!data.sources.length ? <p>此範圍沒有可檢視的待辦來源。</p>
        : !known.size ? <p>來源皆未取得，無法判定。</p>
          : !visible.length ? <p>已取得的來源沒有符合項目。</p> : null}
      {(['current', 'history'] as const).map(group => {
        const rows = visible.filter(item => (item.kind === 'task') === (group === 'history'));
        return rows.length ? <div key={group}>
          {group === 'history' ? <h3>歷史失敗紀錄</h3> : null}
          <ul className="overview-events">{rows.map(item => <Item
            key={JSON.stringify([item.kind, item.scope.workspace_id, item.scope.project_id, item.object_key, item.event_version])}
            item={item} session={session} period={period} back={back} />)}</ul>
        </div> : null;
      })}
      {data.next_cursor ? <Button onClick={() => setPage({ kind, cursor: data.next_cursor, version: refresh })}>下一頁</Button> : null}
    </> : null}
  </Panel>;
}
