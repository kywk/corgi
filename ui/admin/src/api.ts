import type { components, operations } from './generated/api-types';
import { routes } from './generated/admin-routes';
import { i18n, join, scope } from './i18n';

const t = scope('api');

export type Session = components['schemas']['AdminSession'];
export type ProblemDetail = components['schemas']['ProblemDetail'];
export type KeyEntry = components['schemas']['WorkspaceKey'];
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
const statusMessages = t.group('status.');

/** Gateway 的說明。依代碼顯示目前語言，沒有代碼或譯文時照原文。 */
function explanation({ code, params, detail }: ProblemDetail) {
  if (!detail) return undefined;
  // 展示站的模擬 API 使用自己的代碼，不在 Gateway 清單內。
  if (import.meta.env.VITE_DEMO_MODE === '1' && code?.startsWith('demo.')) return i18n.t(code);
  const values = Object.entries(params ?? {}).map(([name, value]) => [name, Array.isArray(value) ? join(value) : value]);
  return i18n.server(code, Object.fromEntries(values), detail);
}

export function message(error: unknown) {
  if (error instanceof ApiError) {
    const { status } = error.problem;
    const detail = explanation(error.problem);
    const text = statusMessages[status] ?? t('serverError');
    return t('withStatus', { text, detail: detail ? ` ${detail}` : '', status });
  }
  // fetch 連線失敗時各瀏覽器都丟 TypeError，原文是英文技術訊息。
  if (error instanceof TypeError) return t('offline');
  return error instanceof Error ? error.message : t('offline');
}

export function loginMessage(error: unknown) {
  if (!(error instanceof ApiError)) return message(error);
  const { status } = error.problem;
  if (status === 401 || status === 403) return t('login.invalid');
  if (status === 429) return explanation(error.problem) ?? t('login.tooMany');
  if (status === 503) return t('login.disabled');
  return message(error);
}

export function endpoint(id: Operation, values: Fields) {
  const route = routes[id];
  let path: string = route.path;
  const query = new URLSearchParams();
  for (const p of route.parameters) {
    const value = values[p.name];
    if (value == null || value === '') {
      if (p.required) throw Error(t('paramRequired', { name: p.name }));
      continue;
    }
    if (p.location === 'path') {
      const segment = String(value);
      if (/^\.{1,2}$|[/\\]/.test(segment)) throw Error(t('invalidId'));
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
    return request(id, routes[id].method, endpoint(id, values), body, signal);
  }

  async function request(id: string, method: string, url: string, body?: unknown, signal?: AbortSignal) {
    const current = generation;
    const headers = new Headers();
    if (body !== undefined) headers.set('Content-Type', 'application/json');
    if (csrf && method !== 'GET') headers.set('X-CSRF-Token', csrf);
    const response = await fetch(url, {
      method,
      headers,
      signal,
      body: JSON.stringify(body),
      credentials: 'same-origin',
      cache: 'no-store',
    });
    const text = await response.text();
    if (current !== generation || signal?.aborted) throw new DOMException(t('aborted'), 'AbortError');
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
        title: typeof problem?.title === 'string' ? problem.title : t('requestFailed'),
        detail: typeof problem?.detail === 'string' ? problem.detail : undefined,
        code: typeof problem?.code === 'string' ? problem.code : undefined,
        params: problem?.params,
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
      throw new ApiError({ status: 502, title: t('badResponse') });
    }
  }

  function call<K extends Operation>(id: K, input: Input<K>, signal?: AbortSignal) {
    return execute(id, { ...input.query, ...input.path }, input.body, signal) as Promise<
      Success<operations[K]['responses']>
    >;
  }
  function monitoring(path: string, signal: AbortSignal, body?: unknown) {
    return request('monitoring', body ? 'POST' : 'GET', '/v1/admin/monitoring/' + path, body, signal);
  }
  return { call, execute, monitoring };
}
export type Client = ReturnType<typeof createClient>;
