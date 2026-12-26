import { createContext, useContext, useEffect, useSyncExternalStore } from 'react';
import { ApiError, endpoint, type Client, type Fields, type Operation } from './api';

export interface Snapshot {
  data?: unknown;
  error?: unknown;
  loading: boolean;
  updatedAt: number;
}
interface Entry {
  snapshot: Snapshot;
  listeners: Set<() => void>;
  subscribe: (notify: () => void) => () => void;
  /** force 用於寫入之後：進行中的讀取可能早於這次寫入，不能沿用。 */
  reload: (force?: boolean) => Promise<void>;
}

const empty: Snapshot = { loading: true, updatedAt: 0 };
const freshFor = 5_000;

const denied = (error: unknown) =>
  error instanceof ApiError && [401, 403, 404].includes(error.problem.status);

/**
 * 管理資料只留在記憶體。換頁先顯示上次結果，再於背景更新。
 * 登出、失去權限或寫入成功後，不沿用舊內容。
 */
export function createResources(client: Client) {
  const entries = new Map<string, Entry>();
  let generation = 0;

  function entry(id: Operation, values: Fields): Entry {
    const key = endpoint(id, values);
    const known = entries.get(key);
    if (known) return known;
    let pending: Promise<void> | undefined;
    let latest = 0;
    const listeners = new Set<() => void>();
    const created: Entry = {
      snapshot: empty,
      listeners,
      subscribe(notify) {
        listeners.add(notify);
        return () => listeners.delete(notify);
      },
      reload: (force) => (pending && !force ? pending : (pending = load())),
    };
    const publish = (snapshot: Snapshot) => {
      created.snapshot = snapshot;
      created.listeners.forEach((notify) => notify());
    };
    async function load() {
      const started = generation;
      const turn = ++latest;
      const current = () => started === generation && turn === latest;
      publish({ ...created.snapshot, loading: true });
      try {
        const data = await client.execute(id, values);
        if (current()) publish({ data, loading: false, updatedAt: Date.now() });
      } catch (error) {
        if (!current()) return;
        const data = denied(error) ? undefined : created.snapshot.data;
        publish({ data, error, loading: false, updatedAt: created.snapshot.updatedAt });
      } finally {
        if (turn === latest) pending = undefined;
      }
    }
    entries.set(key, created);
    return created;
  }

  return {
    monitoring: client.monitoring,
    entry,
    /** 寫入後讓畫面上的清單立即重讀，其餘等下次開啟。 */
    invalidate() {
      for (const [key, item] of entries) {
        if (item.listeners.size) void item.reload(true);
        else entries.delete(key);
      }
    },
    clear() {
      generation++;
      entries.clear();
    },
  };
}
export type Resources = ReturnType<typeof createResources>;

export const ResourcesContext = createContext<Resources | null>(null);

export function useResources(): Resources {
  const resources = useContext(ResourcesContext);
  if (!resources) throw Error('缺少 ResourcesContext');
  return resources;
}

const idle: Pick<Entry, 'subscribe' | 'snapshot'> = {
  subscribe: () => () => {},
  snapshot: { loading: false, updatedAt: 0 },
};

export function useResource<T>(id: Operation, values: Fields | null, pollMs = 0) {
  const resources = useContext(ResourcesContext);
  const item = values && resources?.entry(id, values);
  const source = item || idle;
  const read = () => source.snapshot;
  const snapshot = useSyncExternalStore(source.subscribe, read, read);
  useEffect(() => {
    if (item && Date.now() - item.snapshot.updatedAt > freshFor) void item.reload();
  }, [item]);
  useEffect(() => {
    if (!item || !pollMs) return;
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') void item.reload();
    }, pollMs);
    return () => clearInterval(timer);
  }, [item, pollMs]);
  return {
    data: snapshot.data as T | undefined,
    error: snapshot.error,
    loading: snapshot.loading && snapshot.data === undefined,
    refreshing: snapshot.loading && snapshot.data !== undefined,
    updatedAt: snapshot.updatedAt,
    reload: () => void (item && item.reload()),
  };
}
