import { createContext, useContext, type ReactNode } from 'react';
import type { Fields } from './api';
import { Badge } from './components/feedback';
import { CostBudgets } from './cost-budgets';
import { formatDate, formatMicros, formatRelative, term } from './format';
import { millisecondsPerDay } from './keys/key-lifecycle';

/** 識別碼對應名稱，讓清單顯示人看得懂的對象。 */
export const NamesContext = createContext<ReadonlyMap<string, string>>(new Map());

export function Named({ id }: { id: unknown }) {
  const name = useContext(NamesContext).get(String(id));
  if (id == null || id === '') return '—';
  return name ? <span title={String(id)}>{name}</span> : <code>{String(id)}</code>;
}

export function Time({ value, ago }: { value: unknown; ago?: boolean }) {
  if (typeof value !== 'string') return <span className="faint">{ago ? '尚無紀錄' : '—'}</span>;
  const exact = formatDate(value);
  return (
    <time dateTime={value} title={exact}>
      {ago ? formatRelative(value) : exact}
    </time>
  );
}

function Expiry({ value }: { value: unknown }) {
  if (typeof value !== 'string') return '不會到期';
  const left = Date.parse(value) - Date.now();
  const soon = left > 0 && left <= 30 * millisecondsPerDay;
  return (
    <>
      <Time value={value} />
      {soon && <Badge tone="warn">{formatRelative(value)}到期</Badge>}
    </>
  );
}

function ReviewRequest({ value }: { value: Fields }) {
  return (
    <>
      {term(value.action)}
      {term(value.targetType)} <Named id={value.targetId} />
      <small>
        第 {String(value.revision)} 版{value.reason ? `，${value.reason}` : ''}
      </small>
    </>
  );
}

const list = (value: unknown) => (Array.isArray(value) ? value : []);
function Events({ value }: { value: unknown }) {
  const names = list(value).map(term);
  if (!names.length) return '—';
  return <span title={names.join('、')}>{names.length > 2 ? `${names.slice(0, 2).join('、')} 等 ${names.length} 種` : names.join('、')}</span>;
}

type Render = (value: unknown, row: Fields) => ReactNode;
const code: Render = (value) => (value == null || value === '' ? '—' : <code>{String(value)}</code>);
const exact: Render = (value) => <Time value={value} />;
const ago: Render = (value) => <Time value={value} ago />;
const badge: Render = (value) => (value == null ? '—' : <Badge value={value} />);
const words: Render = (value) => (value == null || value === '' ? '—' : term(value));
const named: Render = (value) => <Named id={value} />;
const version: Render = (value) => (value ? `第 ${value} 版` : '尚未發布');

const renderers: Record<string, Render> = {
  id: code,
  slug: code,
  alias: code,
  maskedKey: code,
  externalProjectId: code,
  taskId: code,
  subject: code,
  createdAt: exact,
  publishedAt: exact,
  at: exact,
  requestedAt: ago,
  lastUsedAt: ago,
  lastSeenAt: ago,
  eventId: code,
  nextAttemptAt: (value) => (value ? <Time value={value} ago /> : '—'),
  expiresAt: (value) => <Expiry value={value} />,
  // 投遞紀錄與覆核申請共用 pending，意思不同。
  status: (value, row) => (row.eventId && value === 'pending' ? <Badge tone="warn">等待投遞</Badge> : badge(value, row)),
  outcome: badge,
  costBudgets: (value) => <CostBudgets value={value} />,
  state: badge,
  enabled: (value) => <Badge tone={value ? 'good' : 'muted'}>{value ? '啟用中' : '未啟用'}</Badge>,
  published: (value, row) => {
    if (!value) return <Badge tone="muted">{row.publishableRevision ? '未發布' : '已停用'}</Badge>;
    return row.publishableRevision ? <Badge tone="warn">已發布，新版本待核准</Badge> : <Badge tone="good">已發布</Badge>;
  },
  publicationRevision: version,
  publishableRevision: version,
  connectionMode: words,
  role: words,
  environment: words,
  kind: words,
  serving: (value) => (value ? <Badge tone="good">用戶端使用中</Badge> : '—'),
  current: (value) => (value ? '是' : '否'),
  projects: (value, row) => (row.role === 'member' ? `${list(value).length} 個專案` : '全部專案'),
  directorySubject: code,
  action: words,
  workspaceId: named,
  projectId: named,
  agentId: named,
  accessClient: named,
  revision: version,
  latestRevision: version,
  grants: (value) => (list(value).length ? `${list(value).length} 個專案` : '未授權專案'),
  agentIds: (value) => `${list(value).length} 個 Agent`,
  eventTypes: (value) => <Events value={value} />,
  request: (value) => <ReviewRequest value={value as Fields} />,
  actor: (value) => String((value as Fields | undefined)?.id ?? '—'),
  publishedBy: (value) => String((value as Fields | undefined)?.id ?? '—'),
  estimatedCostMicros: (value, row) => formatMicros(value, row.currency),
  availableSlots: (value, row) => `${value} / ${row.capacity}`,
};

export function renderCell(column: string, row: Fields): ReactNode {
  const value = row[column];
  const render = renderers[column];
  if (render) return render(value, row);
  if (value == null || value === '') return '—';
  return typeof value === 'boolean' ? (value ? '是' : '否') : String(value);
}

const numeric = new Set(['availableSlots', 'estimatedCostMicros']);
export const isNumeric = (column: string) => numeric.has(column);
