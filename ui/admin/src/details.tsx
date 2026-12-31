import { useState, type ReactNode } from 'react';
import type { Fields } from './api';
import { Named, renderCell } from './cells';
import { t } from './i18n/list';
import { CopyButton } from './components/feedback';
import { formatDate, formatMicros, formatRelative, isTimestamp, term } from './format';
import { locale } from './i18n/locale';
import { label } from './labels';

const identifiers = /(?:^id|Id|accessClient|alias|slug|maskedKey|url|Sha256|directorySubject)$/;
const resolvable = new Set(['projectId', 'workspaceId', 'parentProjectId', 'targetId', 'accessClient', 'agentId', 'sourceWorkspaceId']);

const unlimitedAtZero = new Set(['rateLimitRps', 'maxConcurrency']);
/** 空值本身有意義的欄位；其他空欄位不列出，完整內容在原始 JSON。 */
const meaningfulWhenEmpty = new Set(['expiresAt', 'lastUsedAt', 'lastSeenAt']);
const isEmpty = (value: unknown) => value == null || value === '';

function Scalar({ name, value }: { name: string; value: string | number | boolean }) {
  if (typeof value === 'boolean') return value ? t('yes') : t('no');
  if (value === 0 && unlimitedAtZero.has(name)) return t('unlimited');
  if (typeof value === 'number') return value.toLocaleString(locale());
  if (isTimestamp(value)) return t('timeWithRelative', { time: formatDate(value), relative: formatRelative(value) });
  if (name.endsWith('Micros')) return formatMicros(value);
  if (!identifiers.test(name)) return term(value);
  return (
    <span className="identifier">
      {resolvable.has(name) ? <Named id={value} /> : <code>{value}</code>}
      <CopyButton text={value} name={label(name)} />
    </span>
  );
}

function List({ name, items }: { name: string; items: unknown[] }) {
  if (!items.length) return t('none');
  if (typeof items[0] !== 'object')
    return (
      <ul className="tags">
        {items.map((item) => (
          <li key={String(item)}>{resolvable.has(name.replace(/s$/, '')) ? <Named id={item} /> : term(item)}</li>
        ))}
      </ul>
    );
  return items.map((item, i) => <FieldList key={i} value={item as Fields} />);
}

function Value({ name, value }: { name: string; value: unknown }): ReactNode {
  if (Array.isArray(value)) return <List name={name} items={value} />;
  if (typeof value === 'object') return <FieldList value={value as Fields} />;
  return <Scalar name={name} value={value as string | number | boolean} />;
}

export function FieldList({ value, skip = [] }: { value: Fields; skip?: string[] }) {
  return (
    <dl className="fields">
      {Object.entries(value)
        .filter(([key, item]) => !skip.includes(key) && (!isEmpty(item) || meaningfulWhenEmpty.has(key)))
        .map(([key, item]) => (
          <div key={key}>
            <dt>{label(key)}</dt>
            <dd>
              {['status', 'enabled', 'published', 'publicationRevision', 'publishableRevision', 'revision', 'expiresAt'].includes(key) || isEmpty(item) ? renderCell(key, value) : <Value name={key} value={item} />}
            </dd>
          </div>
        ))}
    </dl>
  );
}

/** 展開時才序列化，避免每次開啟詳情都處理整份資料。 */
export function RawJson({ value, title = t('rawJson') }: { value: unknown; title?: string }) {
  const [open, setOpen] = useState(false);
  return (
    <details className="raw" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{title}</summary>
      {open && <pre>{JSON.stringify(value, null, 2)}</pre>}
    </details>
  );
}
