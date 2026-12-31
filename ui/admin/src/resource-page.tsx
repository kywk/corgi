import { Suspense, useMemo, useState } from 'react';
import type { Client, Fields, KeyEntry } from './api';
import { NamesContext, isNumeric, renderCell } from './cells';
import { useCostBudgets } from './cost-budgets';
import { DataTable, type Column } from './components/DataTable';
import { t } from './i18n/list';
import { Empty, SkeletonRows } from './components/feedback';
import { deferred } from './deferred';
import { RowDrawer } from './row-drawer';
import { searchText } from './format';
import { inline, locale } from './i18n/locale';
import { matchesKeyLifecycle, type KeyLifecycleFilter } from './keys/key-lifecycle';
import { label } from './labels';
import { ListError, ListTools, PageHeading, useRowSearch } from './list-tools';
import { availableActions, context, isDanger, rowId, rowTitle, type Action, type Page } from './pages';
import { useResource } from './resources';
import { clearFilters, navigate, useFilters, useRoute } from './router';
import { useScopeNames } from './scope-names';

export const Editor = deferred(() => import('./editor'));

export interface PageProps {
  page: Page;
  client: Client;
  scope: { workspaceId: string; projectId: string };
  actor: string;
}
interface Editing {
  action: Action;
  subject?: string;
  initial: Fields;
}

function sortValue(value: unknown): string | number {
  if (typeof value === 'number') return value;
  if (Array.isArray(value)) return value.length;
  return searchText(value);
}

const tableColumns = (names: string[]): Column<Fields>[] =>
  names.map((key) => ({
    key,
    label: label(key),
    render: (row) => renderCell(key, row),
    sort: (row) => sortValue(row[key]),
    numeric: isNumeric(key),
  }));

function split(page: Page, data: unknown): { rows: Fields[]; meta: Fields } {
  const { [page.collection]: items, ...meta } = (data ?? {}) as Fields;
  return { rows: Array.isArray(items) ? items : [], meta };
}

/** 接在動詞後的名稱。中文句中遇到英文名稱時留一個空格。 */
const object = ({ noun, title }: Page) => {
  const name = noun ?? title;
  return locale() === 'zh-TW' && /^[A-Za-z]/.test(name) ? ` ${name}` : inline(name);
};

function NoMatch() {
  return (
    <Empty
      title={t('noMatch')}
      action={
        <button type="button" onClick={clearFilters}>
          {t('clearFilters')}
        </button>
      }
    />
  );
}

function matchesDecision(row: Fields, decision: string | undefined, actor: string) {
  if (!decision) return true;
  return row.status === 'pending' && (decision !== 'mine' || row.requestedBy !== actor);
}

function countText(shown: number, loaded: number, limit?: number) {
  return t(limit && loaded >= limit ? 'countLimited' : 'count', { n: shown, limit });
}

function useFiltered(rows: Fields[], query: string, filter: Record<string, string>, actor: string) {
  const matches = useRowSearch(rows, query);
  return useMemo(() => {
    const now = Date.now();
    return rows.filter(
      (row, i) =>
        matches(i) &&
        matchesKeyLifecycle(row as unknown as KeyEntry, filter.lifecycle as KeyLifecycleFilter, now) &&
        matchesDecision(row, filter.decision, actor) &&
        (!filter.kind || row.kind === filter.kind),
    );
  }, [rows, matches, filter, actor]);
}

function usePageRows(page: Page, scope: PageProps['scope'], actor: string) {
  const route = useRoute();
  const { values: filter } = useFilters();
  const query = {
    workspaceId: scope.workspaceId,
    projectId: page.scope === 'workspace' ? undefined : scope.projectId,
    limit: page.limit,
  };
  const resource = useResource<unknown>(page.list, page.scope === 'global' ? {} : query);
  const { rows: listed, meta } = useMemo(() => split(page, resource.data), [page, resource.data]);
  const rows = useCostBudgets(listed, scope.workspaceId, page.slug === 'budgets');
  const visible = useFiltered(rows, route.query, filter, actor);
  const selected = route.item ? rows.find((row) => rowId(page, row) === route.item) : undefined;
  return { ...resource, rows, meta, visible, selected };
}

function FirstUse({ page, onAction }: { page: Page; onAction: (action: Action) => void }) {
  const [first] = page.actions;
  return (
    <Empty
      title={t('empty', { name: object(page) })}
      action={
        first && (
          <button type="button" onClick={() => onAction(first)}>
            {first[1]}
          </button>
        )
      }
    >
      {page.empty}
    </Empty>
  );
}

function RowTable({
  page,
  rows,
  actions,
  onAction,
}: {
  page: Page;
  rows: Fields[];
  actions: (row: Fields) => Action[];
  onAction: (action: Action, row: Fields) => void;
}) {
  const route = useRoute();
  const columns = useMemo(() => tableColumns(page.columns), [page]);
  const items = (row: Fields) =>
    actions(row).map((action) => ({ label: action[1], danger: isDanger(action), onSelect: () => onAction(action, row) }));
  const buttons = (row: Fields) =>
    items(row).map(({ label: text, onSelect }) => (
      <button key={text} type="button" onClick={onSelect}>
        {text}
      </button>
    ));
  // 覆核是這一頁的主要工作，動作直接列出，不收進選單。
  const inline = page.slug === 'reviews';
  return (
    <DataTable
      // 條件改變時回到第一頁
      key={`${route.query}:${route.filter}`}
      caption={t('caption', { name: page.title })}
      columns={columns}
      rows={rows}
      rowKey={(row) => rowId(page, row)}
      rowName={rowTitle}
      onOpen={(row) => navigate({ item: rowId(page, row) })}
      menu={page.row.length && !inline ? items : undefined}
      inline={inline ? buttons : undefined}
    />
  );
}

export function ResourcePage({ page, client, scope, actor }: PageProps) {
  const [editing, setEditing] = useState<Editing>();
  const { data, error, loading, refreshing, reload, rows, meta, visible, selected } = usePageRows(page, scope, actor);
  const names = useScopeNames(scope, page.slug === 'reviews' || page.slug === 'costs');
  const actions = (row: Fields) => availableActions(page, row, actor);
  const open = (action: Action, row?: Fields) =>
    setEditing({
      action,
      subject: row && rowTitle(row),
      initial: context(page, { ...(page.scope === 'global' ? {} : scope), ...meta }, row ?? {}),
    });

  return (
    <NamesContext value={names}>
      <PageHeading page={page}>
        {page.actions.map((action, i) => (
          <button key={action[0]} type="button" className={i ? undefined : 'primary'} onClick={() => open(action)}>
            {action[1]}
          </button>
        ))}
      </PageHeading>
      <ListTools
        page={page}
        searchLabel={t('search.for', { name: object(page) })}
        count={data === undefined ? undefined : countText(visible.length, rows.length, page.limit)}
        refreshing={refreshing}
        onReload={reload}
      />
      <section className="panel" aria-busy={loading}>
        <ListError error={error} onRetry={reload} />
        {loading && <SkeletonRows />}
        {data !== undefined && !rows.length && <FirstUse page={page} onAction={open} />}
        {rows.length > 0 && !visible.length && <NoMatch />}
        {visible.length > 0 && <RowTable page={page} rows={visible} actions={actions} onAction={open} />}
      </section>
      {selected && (
        <RowDrawer
          page={page}
          row={selected}
          {...scope}
          actions={actions(selected)}
          onAction={(action, row) => open(action, row ?? selected)}
          onClose={() => navigate({ item: '' })}
        />
      )}
      {editing && (
        <Suspense fallback={null}>
          <Editor {...editing} scope={{ ...scope, actor }} client={client} onClose={() => setEditing(undefined)} />
        </Suspense>
      )}
    </NamesContext>
  );
}
