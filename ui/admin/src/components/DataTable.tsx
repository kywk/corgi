import { useMemo, useState, type ReactNode } from 'react';
import { inline, perLocale } from '../i18n/locale';
import { Menu, type MenuItem } from './Menu';
import { t } from '../i18n/list';

export interface Column<T> {
  key: string;
  label: string;
  render: (row: T) => ReactNode;
  sort?: (row: T) => string | number;
  numeric?: boolean;
}
type Sort = { key: string; descending: boolean };

function Pager({ page, pageSize, total, onPage }: { page: number; pageSize: number; total: number; onPage: (page: number) => void }) {
  const pages = Math.ceil(total / pageSize);
  if (pages < 2) return null;
  return (
    <nav className="pager" aria-label={t('pagination')}>
      <span>
        {t('range', { from: page * pageSize + 1, to: Math.min(total, (page + 1) * pageSize), total })}
      </span>
      <button type="button" disabled={!page} onClick={() => onPage(page - 1)}>
        {t('previous')}
      </button>
      <button type="button" disabled={page >= pages - 1} onClick={() => onPage(page + 1)}>
        {t('next')}
      </button>
    </nav>
  );
}

const collator = perLocale((locale) => new Intl.Collator(locale, { numeric: true }));

function compare(a: string | number, b: string | number) {
  return typeof a === 'number' && typeof b === 'number' ? a - b : collator().compare(String(a), String(b));
}

interface RowActions<T> {
  rowName: (row: T) => string;
  onOpen?: (row: T) => void;
  menu?: (row: T) => MenuItem[];
  inline?: (row: T) => ReactNode;
}

function HeaderCell<T>({ column, sort, onSort }: { column: Column<T>; sort?: Sort; onSort: (key: string) => void }) {
  const active = sort?.key === column.key;
  const direction = active ? (sort.descending ? 'descending' : 'ascending') : undefined;
  return (
    <th scope="col" aria-sort={direction} className={column.numeric ? 'numeric' : undefined}>
      {column.sort ? (
        <button type="button" className="sort" onClick={() => onSort(column.key)}>
          {column.label}
          <svg width="10" height="12" viewBox="0 0 10 12" aria-hidden="true" fill="currentColor">
            <path className="up" d="M5 0l4 5H1z" />
            <path className="down" d="M5 12L1 7h8z" />
          </svg>
        </button>
      ) : (
        column.label
      )}
    </th>
  );
}

function Row<T>({ row, columns: [first, ...rest], rowName, onOpen, menu, inline }: RowActions<T> & { row: T; columns: Column<T>[] }) {
  return (
    <tr>
      <th scope="row">
        {onOpen ? (
          <button type="button" className="link" onClick={() => onOpen(row)}>
            {first.render(row)}
          </button>
        ) : (
          first.render(row)
        )}
      </th>
      {rest.map((column) => (
        <td key={column.key} data-label={column.label} className={column.numeric ? 'numeric' : undefined}>
          {column.render(row)}
        </td>
      ))}
      {(menu || inline) && (
        <td className="actions">
          {inline?.(row)}
          {menu && <Menu label={t('rowActions', { name: rowName(row) })} items={menu(row)} />}
        </td>
      )}
    </tr>
  );
}

export function sortedRows<T>(rows: T[], by: (row: T) => string | number, descending: boolean) {
  const direction = descending ? -1 : 1;
  return rows
    .map((row) => ({ row, value: by(row) }))
    .sort((a, b) => direction * compare(a.value, b.value))
    .map(({ row }) => row);
}

function useSorted<T>(rows: T[], columns: Column<T>[], sort?: Sort) {
  return useMemo(() => {
    const by = sort && columns.find((column) => column.key === sort.key)?.sort;
    return by ? sortedRows(rows, by, sort.descending) : rows;
  }, [rows, columns, sort]);
}

function CardSort<T>({ caption, columns, sort, onSort }: {
  caption: string;
  columns: Column<T>[];
  sort?: Sort;
  onSort: (sort?: Sort) => void;
}) {
  const options = columns.filter((column) => column.sort).flatMap(({ key, label }) =>
    [false, true].map((descending) => ({ key, descending, label: t(descending ? 'sortDescending' : 'sortAscending', { name: label }) })),
  );
  if (!options.length) return null;
  const selected = options.findIndex((o) => o.key === sort?.key && o.descending === sort.descending);
  return (
    <label className="card-sort">
      {t('sort')}
      <select aria-label={t('sortOf', { name: inline(caption) })} value={selected} onChange={(e) => onSort(options[Number(e.target.value)])}>
        <option value={-1}>{t('originalOrder')}</option>
        {options.map((o, i) => <option key={i} value={i}>{o.label}</option>)}
      </select>
    </label>
  );
}

/** 原生表格。窄容器改成卡片，欄名由 data-label 補上。 */
export function DataTable<T>({
  caption,
  columns,
  rows,
  rowKey,
  rowName,
  onOpen,
  menu,
  inline,
  pageSize = 50,
}: RowActions<T> & {
  caption: string;
  pageSize?: number;
  columns: Column<T>[];
  rows: T[];
  rowKey: (row: T) => string;
}) {
  const [sort, setSort] = useState<Sort>();
  const [requested, setPage] = useState(0);
  const sorted = useSorted(rows, columns, sort);
  const page = Math.min(requested, Math.max(0, Math.ceil(rows.length / pageSize) - 1));
  const hasActions = !!(menu || inline);

  function changeSort(next?: Sort) {
    setPage(0);
    setSort(next);
  }

  function toggle(key: string) {
    changeSort(sort?.key !== key ? { key, descending: false } : sort.descending ? undefined : { key, descending: true });
  }

  return (
    <>
      <div className="table" role="region" aria-label={caption} tabIndex={0}>
        <CardSort caption={caption} columns={columns} sort={sort} onSort={changeSort} />
        <table>
          <thead>
            <tr>
              {columns.map((column) => (
                <HeaderCell key={column.key} column={column} sort={sort} onSort={toggle} />
              ))}
              {hasActions && (
                <th scope="col" className="actions">
                  <span className="sr-only">{t('actions')}</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {sorted.slice(page * pageSize, (page + 1) * pageSize).map((row) => (
              <Row key={rowKey(row)} {...{ row, columns, rowName, onOpen, menu, inline }} />
            ))}
          </tbody>
        </table>
      </div>
      <Pager page={page} pageSize={pageSize} total={rows.length} onPage={setPage} />
    </>
  );
}
