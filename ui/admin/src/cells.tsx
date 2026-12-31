import { createContext, useContext, type ReactNode } from 'react';
import type { Fields } from './api';
import { Badge } from './components/feedback';
import { CostBudgets } from './cost-budgets';
import { formatDate, formatMicros, formatRelative, term } from './format';
import { millisecondsPerDay } from './keys/key-lifecycle';
import { join, scope } from './i18n';

const t = scope('list');

/** 識別碼對應名稱，讓清單顯示人看得懂的對象。 */
export const NamesContext = createContext<ReadonlyMap<string, string>>(new Map());

export function Named({ id }: { id: unknown }) {
  const name = useContext(NamesContext).get(String(id));
  if (id == null || id === '') return '—';
  return name ? <span title={String(id)}>{name}</span> : <code>{String(id)}</code>;
}

export function Time({ value, ago }: { value: unknown; ago?: boolean }) {
  if (typeof value !== 'string') return <span className="faint">{ago ? t('noRecord') : '—'}</span>;
  const exact = formatDate(value);
  return (
    <time dateTime={value} title={exact}>
      {ago ? formatRelative(value) : exact}
    </time>
  );
}

function Expiry({ value }: { value: unknown }) {
  if (typeof value !== 'string') return t('neverExpires');
  const left = Date.parse(value) - Date.now();
  const soon = left > 0 && left <= 30 * millisecondsPerDay;
  return (
    <>
      <Time value={value} />
      {soon && <Badge tone="warn">{t('expiresWhen', { time: formatRelative(value) })}</Badge>}
    </>
  );
}

function ReviewRequest({ value }: { value: Fields }) {
  return (
    <>
      {t.rich('reviewTarget', { action: term(value.action), target: term(value.targetType), name: <Named id={value.targetId} /> })}
      <small>{t(value.reason ? 'reviewVersionWithReason' : 'reviewVersion', { version: value.revision, reason: value.reason })}</small>
    </>
  );
}

const list = (value: unknown) => (Array.isArray(value) ? value : []);
function Events({ value }: { value: unknown }) {
  const names = list(value).map(term);
  if (!names.length) return '—';
  return <span title={join(names)}>{names.length > 2 ? t('eventTypes', { names: join(names.slice(0, 2)), count: names.length }) : join(names)}</span>;
}

type Render = (value: unknown, row: Fields) => ReactNode;
const code: Render = (value) => (value == null || value === '' ? '—' : <code>{String(value)}</code>);
const exact: Render = (value) => <Time value={value} />;
const ago: Render = (value) => <Time value={value} ago />;
const badge: Render = (value) => (value == null ? '—' : <Badge value={value} />);
const words: Render = (value) => (value == null || value === '' ? '—' : <span className="word">{term(value)}</span>);
const named: Render = (value) => <Named id={value} />;
const version: Render = (value) => (value ? t('version', { count: value }) : t('notPublished'));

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
  status: (value, row) => (row.eventId && value === 'pending' ? <Badge tone="warn">{t('deliveryPending')}</Badge> : badge(value, row)),
  outcome: badge,
  costBudgets: (value) => <CostBudgets value={value} />,
  state: badge,
  enabled: (value) => <Badge tone={value ? 'good' : 'muted'}>{value ? t('enabled') : t('notEnabled')}</Badge>,
  published: (value, row) => {
    if (!value) return <Badge tone="muted">{row.publishableRevision ? t('unpublished') : t('disabled')}</Badge>;
    return row.publishableRevision ? <Badge tone="warn">{t('newVersionPending')}</Badge> : <Badge tone="good">{t('published')}</Badge>;
  },
  publicationRevision: version,
  publishableRevision: version,
  connectionMode: words,
  role: words,
  environment: words,
  kind: words,
  serving: (value) => (value ? <Badge tone="good">{t('inUse')}</Badge> : '—'),
  current: (value) => (value ? t('yes') : t('no')),
  projects: (value, row) => (row.role === 'member' ? t('projects', { count: list(value).length }) : t('allProjects')),
  directorySubject: code,
  action: words,
  workspaceId: named,
  projectId: named,
  agentId: named,
  accessClient: named,
  revision: version,
  latestRevision: version,
  grants: (value) => (list(value).length ? t('projects', { count: list(value).length }) : t('noProjects')),
  agentIds: (value) => t('agents', { count: list(value).length }),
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
  return typeof value === 'boolean' ? (value ? t('yes') : t('no')) : String(value);
}

const numeric = new Set(['availableSlots', 'estimatedCostMicros']);
export const isNumeric = (column: string) => numeric.has(column);
