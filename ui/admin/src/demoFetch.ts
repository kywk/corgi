import type { DemoIdentity } from './deployment';
import { answer, DemoProblem, sessionFor, type DemoRole } from './demo/routes';

const storageKey = 'corgi.demo.role';
const identities: readonly DemoIdentity[] = [
  { id: 'alice.super', label: 'Super Admin (superadmin)', role: 'superadmin' },
  { id: 'bob.wsadmin', label: 'Workspace Admin (workspace admin)', role: 'workspace admin' },
  { id: 'carol.auditor', label: 'Auditor (Read-Only · audit)', role: 'audit' },
];
const roleOf = (value: unknown): DemoRole | undefined => identities.find(({ role }) => role === value)?.role;

const json = (data: unknown, status = 200, headers?: Record<string, string>) =>
  new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json', ...headers } });
const session = (role: DemoRole) => json(sessionFor(role), 200, { 'X-CSRF-Token': 'demo-csrf' });

function login(body: unknown) {
  const { demoRole } = JSON.parse(typeof body === 'string' ? body : '{}') as { demoRole?: string };
  const role = roleOf(demoRole) ?? 'superadmin';
  sessionStorage.setItem(storageKey, role);
  return session(role);
}

function respond(method: string, url: URL, body: unknown): Response {
  const onSession = /^\/v1\/admin\/session(\/ldap)?$/.test(url.pathname);
  if (onSession && method === 'POST') return login(body);
  if (onSession && method === 'DELETE') {
    sessionStorage.removeItem(storageKey);
    return new Response(null, { status: 204 });
  }
  const role = roleOf(sessionStorage.getItem(storageKey));
  if (!role) throw new DemoProblem(401, 'Unauthorized', 'sign_in_required');
  if (onSession) return session(role);
  const reading = method === 'GET' || url.pathname === '/v1/admin/monitoring/exports';
  if (!reading && role === 'audit') throw new DemoProblem(403, 'Forbidden', 'read_only_role');
  return json(answer(method, url, role));
}

/** 攔截管理 API，全部以合成資料回應。其餘請求維持原樣。 */
function installDemoFetch() {
  const original = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const request = input instanceof Request ? input : undefined;
    const url = new URL(request?.url ?? String(input), window.location.href);
    if (url.pathname.endsWith('/config.json')) {
      return json({ publicUrl: 'https://gateway.example.com', tokenLogin: true, accountLogin: true, demoIdentities: identities });
    }
    if (!url.pathname.startsWith('/v1/admin/')) return original(input, init);
    try {
      return respond((init?.method ?? request?.method ?? 'GET').toUpperCase(), url, init?.body);
    } catch (error) {
      if (!(error instanceof DemoProblem)) throw error;
      const { status, title, message, code } = error;
      return json({ status, title, detail: message, code }, status);
    }
  };
}

installDemoFetch();
