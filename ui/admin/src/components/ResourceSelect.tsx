import { useEffect, useState } from 'react';
import type { Client } from '../api';

export type ResourceKind = 'workspaces' | 'projects' | 'upstreamAgents' | 'groups' | 'accessClients';

export interface ResourceOption {
  id: string;
  label: string;
}

export interface ResourceSelectProps {
  kind: ResourceKind;
  name: string;
  client?: Client;
  workspaceId?: string;
  projectId?: string;
  multiple?: boolean;
  required?: boolean;
  readOnly?: boolean;
  disabled?: boolean;
  defaultValue?: string | string[];
  value?: string | string[];
  onValueChange?: (value: string | string[]) => void;
  options?: ResourceOption[];
  placeholder?: string;
  ariaLabel?: string;
}

export function resourceKindForTarget(targetType?: string): ResourceKind | undefined {
  if (targetType === 'upstreamAgent') return 'upstreamAgents';
  if (targetType === 'group') return 'groups';
  if (targetType === 'project') return 'projects';
  return undefined;
}

function normalizeValues(v?: string | string[]): string[] {
  if (v == null) return [];
  return Array.isArray(v) ? v.map(String).filter(Boolean) : v ? [String(v)] : [];
}

async function fetchOptions(
  client: Client,
  kind: ResourceKind,
  workspaceId: string,
  projectId: string,
  signal: AbortSignal,
): Promise<ResourceOption[]> {
  if (kind === 'workspaces') {
    const res = await client.call('listWorkspaces', { query: { view: 'menu' } }, signal);
    return res.workspaces.map((w) => ({ id: w.id, label: `${w.name}（${w.id}）` }));
  }
  if (kind === 'projects') {
    if (!workspaceId) return [];
    const res = await client.call('listProjects', { path: { workspaceId }, query: { view: 'menu' } }, signal);
    return res.projects.map((p) => ({ id: p.id, label: `${p.name}（${p.id}）` }));
  }
  if (kind === 'accessClients') {
    if (!workspaceId) return [];
    const res = await client.call('listAccessClients', { path: { workspaceId } }, signal);
    return res.items.map((c) => ({ id: c.accessClient, label: `${c.name}（${c.accessClient}）` }));
  }
  if (!workspaceId || !projectId) return [];
  if (kind === 'upstreamAgents') {
    const res = await client.call('listUpstreamAgents', { path: { workspaceId, projectId } }, signal);
    return res.items.map((a) => ({
      id: a.id,
      label: `${a.name}（${a.alias} · ${a.connectionMode}/${a.role} · ${a.status}）`,
    }));
  }
  const groups = await client.call('listAgentGroups', { path: { workspaceId, projectId } }, signal);
  return groups.map((g) => ({ id: g.id, label: `${g.name}（${g.alias}）` }));
}

export function ResourceSelect({
  kind,
  name,
  client,
  workspaceId = '',
  projectId = '',
  multiple = false,
  required = false,
  readOnly = false,
  disabled = false,
  defaultValue,
  value,
  onValueChange,
  options: staticOptions,
  placeholder = '請選擇',
  ariaLabel,
}: ResourceSelectProps) {
  const [loaded, setLoaded] = useState<ResourceOption[]>([]);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (staticOptions || !client || readOnly) return;
    const needsWs = kind !== 'workspaces';
    const needsProj = kind === 'upstreamAgents' || kind === 'groups';
    if ((needsWs && !workspaceId) || (needsProj && !projectId)) {
      setLoaded([]);
      return;
    }
    const abort = new AbortController();
    setLoading(true);
    fetchOptions(client, kind, workspaceId, projectId, abort.signal)
      .then((items) => {
        if (!abort.signal.aborted) setLoaded(items);
      })
      .catch(() => {
        if (!abort.signal.aborted) setLoaded([]);
      })
      .finally(() => {
        if (!abort.signal.aborted) setLoading(false);
      });
    return () => abort.abort();
  }, [client, kind, workspaceId, projectId, readOnly, staticOptions]);

  const initialList = normalizeValues(value ?? defaultValue);
  if (readOnly) {
    return (
      <input
        name={name}
        defaultValue={multiple ? initialList.join('\n') : (initialList[0] ?? '')}
        readOnly
        required={required}
        aria-label={ariaLabel}
      />
    );
  }

  const baseOptions = staticOptions ?? loaded;
  const optionIds = new Set(baseOptions.map((o) => o.id));
  const merged = [
    ...baseOptions,
    ...initialList.filter((id) => !optionIds.has(id)).map((id) => ({ id, label: id })),
  ];

  const missingScope =
    !staticOptions &&
    client &&
    ((kind !== 'workspaces' && !workspaceId) ||
      ((kind === 'upstreamAgents' || kind === 'groups') && !projectId));

  const emptyHint = loading
    ? '載入選項中…'
    : missingScope
      ? kind === 'projects' || kind === 'accessClients'
        ? '請先選擇工作區'
        : '請先選擇工作區與專案'
      : placeholder;

  const controlled = value !== undefined;
  return (
    <select
      name={name}
      multiple={multiple}
      required={required}
      disabled={disabled}
      aria-label={ariaLabel}
      {...(controlled
        ? { value: multiple ? initialList : (initialList[0] ?? '') }
        : { defaultValue: multiple ? initialList : (initialList[0] ?? '') })}
      onChange={(e) => {
        if (!onValueChange) return;
        if (multiple) {
          onValueChange(Array.from(e.currentTarget.selectedOptions).map((o) => o.value));
        } else {
          onValueChange(e.currentTarget.value);
        }
      }}
    >
      {!multiple && <option value="">{emptyHint}</option>}
      {merged.map((opt) => (
        <option key={opt.id} value={opt.id}>
          {opt.label}
        </option>
      ))}
    </select>
  );
}
