import { Children, useDeferredValue, useMemo, type ReactNode } from 'react';
import { ApiError } from './api';
import { t } from './i18n/list';
import { ErrorNotice } from './components/feedback';
import { searchText } from './format';
import { useLocale } from './i18n/locale';
import type { Page } from './pages';
import { navigate, useFilters, useRoute } from './router';

/** 空查詢略過全文索引。輸入下一個字時沿用同一份資料的索引。 */
export function useRowSearch(rows: readonly unknown[] | undefined, query: string) {
  const needle = useDeferredValue(query).trim().toLowerCase();
  const source = needle ? rows : undefined;
  const language = useLocale();
  const index = useMemo(() => source?.map((row) => searchText(row).toLowerCase()), [source, language]);
  return useMemo(() => (i: number) => !index || index[i].includes(needle), [index, needle]);
}

export function PageHeading({ page, children }: { page: Page; children?: ReactNode }) {
  return (
    <div className="ds-head">
      <h1 className="ds-title">{page.title}</h1>
      {Children.count(children) > 0 && <div className="ds-actions">{children}</div>}
      {page.hint && <p className="ds-lead">{page.hint}</p>}
    </div>
  );
}

/** 篩選條件存在網址，重新整理或分享連結都會保留。 */
function Filters({ page }: { page: Page }) {
  const { values, set } = useFilters();
  return page.filters?.map(({ key, title, options }) => (
    <select key={key} aria-label={title} value={values[key] ?? ''} onChange={(e) => set(key, e.target.value)}>
      <option value="">{t('filterAll', { name: title })}</option>
      {Object.entries(options).map(([value, text]) => (
        <option key={value} value={value}>
          {text}
        </option>
      ))}
    </select>
  ));
}

export function ListTools({
  page,
  searchLabel,
  placeholder = searchLabel,
  count,
  refreshing,
  onReload,
}: {
  page: Page;
  searchLabel: string;
  placeholder?: string;
  count?: string;
  refreshing: boolean;
  onReload: () => void;
}) {
  const { query } = useRoute();
  return (
    <div className="ds-toolbar">
      <span className="count">{count}</span>
      <div className="ds-toolbar-end">
        <input
          type="search"
          placeholder={placeholder}
          aria-label={searchLabel}
          value={query}
          onChange={(e) => navigate({ query: e.target.value }, { replace: true })}
        />
        <Filters page={page} />
        <button type="button" className="quiet" disabled={refreshing} onClick={onReload}>
          {refreshing ? t('refreshing') : t('refresh')}
        </button>
      </div>
    </div>
  );
}

/** 沒有權限時重試也不會成功，因此不提供重試。 */
export function ListError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  if (error === undefined) return null;
  return <ErrorNotice error={error} retry={error instanceof ApiError && error.problem.status === 403 ? undefined : onRetry} />;
}
