import type { components, operations } from './generated/api-types';
import { routes } from './generated/admin-routes';

export type Session = components['schemas']['AdminSession'];
export type ProblemDetail = components['schemas']['ProblemDetail'];
type Key = components['schemas']['WorkspaceKey'];
export type KeyEntry = components['schemas']['WorkspaceKeySummary'] &
  Partial<Pick<Key, 'lineageId' | 'revision' | 'revokeAfter' | 'suspendedReason'>>;
export type Operation = keyof typeof routes;
type Json<T> = T extends { content: { 'application/json': infer V } } ? V : void;
type Success<T> = Json<T[Extract<keyof T, 200 | 201 | 202 | 204>]>;
type Input<K extends Operation> = Pick<operations[K]['parameters'], 'path' | 'query'> &
  (operations[K] extends { requestBody: infer R }
    ? { body: Json<R> }
    : operations[K] extends { requestBody?: never }
      ? { body?: never }
      : operations[K] extends { requestBody?: infer R }
        ? { body?: Json<NonNullable<R>> }
        : { body?: never });
export type Fields = Record<string, unknown>;

export class ApiError extends Error {
  constructor(readonly problem: ProblemDetail) {
    super(problem.detail || problem.title);
  }
}
export function message(error: unknown) {
  return error instanceof ApiError
    ? error.message + '（HTTP ' + error.problem.status + '）'
    : error instanceof Error
      ? error.message
      : '無法連線至管理服務';
}

export function endpoint(id: Operation, values: Fields) {
  const route = routes[id];
  let path: string = route.path;
  const query = new URLSearchParams();
  for (const p of route.parameters) {
    const value = values[p.name];
    if (value == null || value === '') {
      if (p.required) throw Error('請填寫 ' + p.name);
      continue;
    }
    if (p.location === 'path') {
      const segment = String(value);
      if (/^\.{1,2}$|[/\\]/.test(segment)) throw Error('無效的識別碼');
      path = path.replace('{' + p.name + '}', encodeURIComponent(segment));
    } else {
      for (const item of [value].flat()) query.append(p.name, String(item));
    }
  }
  return path + (query.size ? '?' + query : '');
}

export function createClient(expired: () => void) {
  let csrf = '';
  let generation = 0;

  async function execute(id: Operation, values: Fields, body?: unknown, signal?: AbortSignal) {
    const { method } = routes[id];
    const current = generation;
    const headers = new Headers();
    if (id === 'requestSubprojectTransfer')
      headers.set('Idempotency-Key', String(values.idempotencyKey ?? crypto.randomUUID()));
    if (body !== undefined) headers.set('Content-Type', 'application/json');
    if (csrf && method !== 'GET') headers.set('X-CSRF-Token', csrf);
    const response = await fetch(endpoint(id, values), {
      method,
      headers,
      signal,
      body: JSON.stringify(body),
      credentials: 'same-origin',
      cache: 'no-store',
    });
    const text = await response.text();
    if (current !== generation || signal?.aborted) throw new DOMException('請求已取消', 'AbortError');
    if (!response.ok) {
      if (response.status === 401 && !id.startsWith('login')) {
        csrf = '';
        generation++;
        expired();
      }
      let problem: Partial<ProblemDetail> | null = null;
      try {
        problem = JSON.parse(text);
      } catch {
        /* 非 JSON 的代理伺服器錯誤 */
      }
      throw new ApiError({
        type: problem?.type,
        instance: problem?.instance,
        status: response.status,
        title: typeof problem?.title === 'string' ? problem.title : '管理服務請求失敗',
        detail: typeof problem?.detail === 'string' ? problem.detail : undefined,
      });
    }
    if (id === 'logoutAdminSession' || id === 'getAdminSession' || id.startsWith('login')) {
      csrf = response.headers.get('X-CSRF-Token') ?? '';
      generation++;
    }
    if (!text) return;
    try {
      return JSON.parse(text) as unknown;
    } catch {
      throw new ApiError({ status: 502, title: '管理服務回應格式錯誤' });
    }
  }

  function call<K extends Operation>(id: K, input: Input<K>, signal?: AbortSignal) {
    return execute(id, { ...input.query, ...input.path }, input.body, signal) as Promise<
      Success<operations[K]['responses']>
    >;
  }
  return { call, execute };
}
export type Client = ReturnType<typeof createClient>;
