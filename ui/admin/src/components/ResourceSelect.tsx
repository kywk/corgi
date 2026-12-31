import { useState } from 'react';
import type { Client, Fields, Operation } from '../api';
import { term } from '../format';
import { useResource } from '../resources';
import { scope } from '../i18n';

const t = scope('form');

export type ResourceKind = 'workspaces' | 'projects' | 'upstreamAgents' | 'groups' | 'accessClients';

export interface ResourceOption {
  id: string;
  label: string;
  detail?: string;
}

export interface ResourceSelectProps {
  kind: ResourceKind;
  name: string;
  client?: Client;
  workspaceId?: string;
  projectId?: string;
  multiple?: boolean;
  required?: boolean;
  disabled?: boolean;
  defaultValue?: string | string[];
  onValueChange?: (value: string) => void;
  'aria-describedby'?: string;
  options?: ResourceOption[];
}

export function resourceKindForTarget(targetType?: string): ResourceKind | undefined {
  if (targetType === 'upstreamAgent') return 'upstreamAgents';
  return targetType === 'group' ? 'groups' : undefined;
}

interface Source {
  list: Operation;
  collection: string;
  menu?: boolean;
  scope: 'none' | 'workspace' | 'project';
  option: (row: Fields) => ResourceOption;
}
const named = (row: Fields, detail: unknown): ResourceOption => ({
  id: String(row.id),
  label: String(row.name),
  detail: String(detail ?? ''),
});
const sources: Record<ResourceKind, Source> = {
  workspaces: { list: 'listWorkspaces', collection: 'workspaces', menu: true, scope: 'none', option: (row) => named(row, row.id) },
  projects: { list: 'listProjects', collection: 'projects', menu: true, scope: 'workspace', option: (row) => named(row, row.slug) },
  accessClients: {
    list: 'listAccessClients',
    collection: 'items',
    scope: 'workspace',
    option: (row) => ({ id: String(row.accessClient), label: String(row.name), detail: String(row.accessClient) }),
  },
  upstreamAgents: {
    list: 'listUpstreamAgents',
    collection: 'items',
    scope: 'project',
    option: (row) => named(row, `${row.alias} · ${term(row.status)}`),
  },
  groups: { list: 'listAgentGroups', collection: 'items', scope: 'project', option: (row) => named(row, row.alias) },
};

const needs = t.group('needs.');

function useOptions(kind: ResourceKind, workspaceId: string, projectId: string, skip: boolean) {
  const source = sources[kind];
  const ready =
    source.scope === 'none' || (workspaceId !== '' && (source.scope === 'workspace' || projectId !== ''));
  const values = skip || !ready ? null : { workspaceId, projectId, view: source.menu ? 'menu' : undefined };
  const { data, error, loading, reload } = useResource<Fields>(source.list, values);
  const rows = data?.[source.collection] as Fields[] | undefined;
  const hint = error ? t('optionsFailed') : !ready ? needs[source.scope] : loading ? t('optionsLoading') : t('choose');
  return { hint, error, reload, options: rows?.map(source.option) ?? [] };
}

/** 選項多時，原生多選清單難以操作，改成可搜尋的勾選清單。 */
function CheckList({
  name,
  options,
  initial,
  required,
  disabled,
  empty,
}: {
  name: string;
  options: ResourceOption[];
  initial: string[];
  required: boolean;
  disabled: boolean;
  empty: string;
}) {
  const [query, setQuery] = useState('');
  const [picked, setPicked] = useState(() => new Set(initial));
  const needle = query.trim().toLowerCase();
  const shown = options.filter((o) => !needle || `${o.label} ${o.detail ?? ''}`.toLowerCase().includes(needle));
  return (
    <div className="checklist">
      {[...picked].map((id) => (
        <input key={id} type="hidden" name={name} value={id} disabled={disabled} />
      ))}
      <input type="search" aria-label={t('searchOptions')} placeholder={t('search')} value={query} onChange={(e) => setQuery(e.target.value)} />
      <div className="checklist-options">
        {shown.map((option) => (
          <label key={option.id} className="check">
            <input
              type="checkbox"
              checked={picked.has(option.id)}
              disabled={disabled}
              onChange={(e) => {
                const next = new Set(picked);
                if (e.target.checked) next.add(option.id);
                else next.delete(option.id);
                setPicked(next);
              }}
            />
            <span>
              {option.label}
              <small>{option.detail}</small>
            </span>
          </label>
        ))}
        {!shown.length && <p>{options.length ? t('noOptions') : empty}</p>}
      </div>
      <output>
        {t(required && !picked.size ? 'pickedRequired' : 'picked', { count: picked.size })}
      </output>
    </div>
  );
}

export function ResourceSelect({
  kind,
  name,
  workspaceId = '',
  projectId = '',
  multiple = false,
  required = false,
  disabled = false,
  defaultValue,
  onValueChange,
  'aria-describedby': describedBy,
  options: given,
}: ResourceSelectProps) {
  const loaded = useOptions(kind, workspaceId, projectId, !!given);
  const initial = [defaultValue ?? []].flat().filter(Boolean);
  const [value, setValue] = useState(initial[0] ?? '');
  const options = given ?? loaded.options;
  // 目前設定的對象可能已刪除或尚未載入，保留原值才不會在儲存時被改掉。
  const missing: ResourceOption[] = initial.filter((id) => !options.some((o) => o.id === id)).map((id) => ({ id, label: id }));
  const all = [...options, ...missing];
  const hint = given ? t('choose') : loaded.hint;
  const retry = loaded.error ? (
    <button type="button" className="quiet" onClick={loaded.reload}>
      {t('reloadOptions')}
    </button>
  ) : null;
  if (multiple)
    return (
      <>
        <CheckList name={name} options={all} initial={initial} required={required} disabled={disabled} empty={hint} />
        {retry}
      </>
    );
  return (
    <>
      <select
        name={name}
        required={required}
        disabled={disabled}
        aria-describedby={describedBy}
        value={value}
        onChange={(e) => {
          setValue(e.currentTarget.value);
          onValueChange?.(e.currentTarget.value);
        }}
      >
        <option value="">{hint}</option>
        {all.map((option) => (
          <option key={option.id} value={option.id}>
            {option.detail ? t('nameWithDetail', { name: option.label, detail: option.detail }) : option.label}
          </option>
        ))}
      </select>
      {retry}
    </>
  );
}
