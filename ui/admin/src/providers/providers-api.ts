import { json } from '../api';
import type { AdminRequest, AdminSession } from '../api';
import type { Provider, ProviderSettings } from '../workbench/workbench-api';

export interface Target {
  model_id: string;
  enabled: boolean;
}

interface Dependency {
  kind: 'agent' | 'assignment' | 'user' | 'grant' | 'rudy';
  workspace_id?: string;
  project_id?: string;
  agent_id?: string;
  user_id?: string;
}

export interface Observation extends Target {
  current_enabled: boolean;
  present: boolean;
  observed_version: number;
  impact_complete: boolean;
  can_apply: boolean;
  dependencies: Dependency[] | null;
}

export interface Preview {
  preview_id: string;
  expires_at: string;
  items: Observation[];
}

export interface Result {
  model_id: string;
  status: 'succeeded' | 'failed' | 'conflict' | 'not_executed';
  version?: number;
  replayed: boolean;
  reason_code?: string;
}

export function newIdentifier() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, '0')).join('');
}

export function prepareApply(preview: Preview) {
  return {
    preview_id: preview.preview_id,
    items: preview.items.map(({ model_id, enabled, observed_version }) =>
      ({ model_id, enabled, observed_version, idempotency_key: newIdentifier() })),
  };
}

export type Apply = ReturnType<typeof prepareApply>;

export function canApply(preview: Preview, now: number) {
  return Date.parse(preview.expires_at) > now && preview.items.length > 0 &&
    preview.items.every(item => item.impact_complete && item.can_apply && Number.isSafeInteger(item.observed_version));
}

export function unfinished(items: Target[], results: Result[]): Target[] {
  const done = new Set(results.filter(result => result.status === 'succeeded').map(result => result.model_id));
  return items.filter(item => !done.has(item.model_id)).map(({ model_id, enabled }) => ({ model_id, enabled }));
}

export function providerOperations(request: AdminRequest) {
  const path = (id: string) => '/providers/' + encodeURIComponent(id);
  return {
    session: (signal: AbortSignal) => request<AdminSession>('/session', { signal }),
    save(id: string, settings: Omit<ProviderSettings, 'endpoint'> & { endpoint?: string }) {
      const { endpoint, credential, ...base } = settings;
      return request<Provider>(path(id), json('PUT', settings.connection_mode === 'outbound' ? base : settings));
    },
    async preview(id: string, items: Target[]) {
      if (!items.length || items.length > 100 || new Set(items.map(i => i.model_id)).size !== items.length)
        throw new Error('Invalid batch');
      const preview = await request<Preview>(path(id) + '/model-changes/preview', json('POST', { items }));
      if (!preview.preview_id || preview.items.length !== items.length ||
        preview.items.some((item, i) => item.model_id !== items[i].model_id || item.enabled !== items[i].enabled))
        throw new Error('Unexpected preview');
      return preview;
    },
    async apply(id: string, body: Apply) {
      const response = await request<{ items: Result[] }>(path(id) + '/model-changes/apply', json('POST', body));
      if (response.items.length !== body.items.length ||
        response.items.some((item, i) => item.model_id !== body.items[i].model_id))
        throw new Error('Unexpected results');
      return response.items;
    },
  };
}

export type Operations = ReturnType<typeof providerOperations>;
