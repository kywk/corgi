// 對外常駐連線（node-sessions-v1）的欄位型別與容錯讀取。
// 舊 Gateway 不會回傳這些欄位，所有欄位皆為選用，讀取時一律降級為「未提供」。

export type ConnectionState = 'connected' | 'disconnected';
export type SessionTransport = 'websocket' | 'long_poll';

export interface WorkerPool {
  pool_id: string;
  model?: string;
  host_type?: string;
  capacity: number;
  busy?: number;
}

export interface ConnectionFields {
  connection_state?: string | null;
  transport?: string | null;
  last_seen_at?: string | null;
  epoch?: number | null;
  session_epoch?: number | null;
  session?: { epoch?: number | null; transport?: string | null; last_seen_at?: string | null } | null;
}

export interface AttemptTrace {
  worker_pool?: string | null;
  worker_slot?: number | null;
  worker_model?: string | null;
}

export interface ConnectionView {
  supported: boolean;
  state?: ConnectionState;
  transport?: string;
  lastSeenAt?: string;
  epoch?: number;
}

export const transportLabels: Record<string, string> = { websocket: 'WebSocket', long_poll: '長輪詢' };
export const connectionLabels: Record<ConnectionState, string> = { connected: '已連線', disconnected: '未連線' };

const text = (value: unknown) => typeof value === 'string' && value ? value : undefined;
const count = (value: unknown) => typeof value === 'number' && Number.isFinite(value) ? value : undefined;

/** 節點與 Provider 回應都走這個入口；欄位缺席時 supported 為 false。 */
export function readConnection(source: ConnectionFields): ConnectionView {
  const state = source.connection_state === 'connected' || source.connection_state === 'disconnected'
    ? source.connection_state : undefined;
  const transport = text(source.transport) ?? text(source.session?.transport);
  const lastSeenAt = text(source.last_seen_at) ?? text(source.session?.last_seen_at);
  const epoch = count(source.epoch) ?? count(source.session_epoch) ?? count(source.session?.epoch);
  return { supported: Boolean(state || transport || lastSeenAt || epoch !== undefined), state, transport, lastSeenAt, epoch };
}

export interface PoolUsage extends WorkerPool {
  busyKnown: boolean;
  used: number;
  full: boolean;
}

/** 整理群組使用中／上限；busy 缺席時不假造 0。 */
export function readPools(pools: WorkerPool[] | null | undefined): PoolUsage[] {
  if (!Array.isArray(pools)) return [];
  return pools.filter(pool => pool && typeof pool.pool_id === 'string').map(pool => {
    const busyKnown = typeof pool.busy === 'number';
    const used = busyKnown ? pool.busy! : 0;
    return { ...pool, busyKnown, used, full: busyKnown && pool.capacity > 0 && used >= pool.capacity };
  });
}

export function readAttemptTrace(source: AttemptTrace | null | undefined) {
  const pool = text(source?.worker_pool);
  const slot = count(source?.worker_slot);
  const model = text(source?.worker_model);
  return pool || slot !== undefined || model ? { pool, slot, model } : undefined;
}

/** external_models：每行或逗號分隔，去重、去空白；空陣列代表不限模型。 */
export function parseExternalModels(value: string): string[] {
  return [...new Set(value.split(/[\n,]/).map(item => item.trim()).filter(Boolean))];
}

export interface IssuedCredential {
  credential_id: string;
  credential_type: string;
  token: string;
  created_at?: string;
  expires_at?: string | null;
  previous_expires_at?: string | null;
}
