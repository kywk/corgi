import { lazy, StrictMode, Suspense, useCallback, useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Loading, Notice } from '@agent-gateway/ui';
import { AdminError, createAdminClient, describeAdminError } from './api';
import type { AdminSession } from './api';
import { LoginForm, LoginScreen } from './admin-login';
import { useAdminRead } from './components';
import { clearAgentWorkbench } from './enterprise/agent-workbench';
import { GatewayConsole } from './enterprise/console';
import { legacyConsoleRole } from './workbench-access';
import '@agent-gateway/ui/styles.css';
import './styles.css';

type Session = 'checking' | 'anonymous' | AdminSession | { error: string };

function isAuthenticated(session: Session): session is AdminSession {
  return typeof session === 'object' && 'role' in session;
}

function sessionDenied(error: unknown) {
  return error instanceof AdminError && (error.status === 401 || error.status === 403);
}

function GatewayAdmin() {
  const [session, setSession] = useState<Session>('checking');
  const [probe, setProbe] = useState(0);
  const [checkAccess, setCheckAccess] = useState(0);
  const [revoked, setRevoked] = useState(false);
  const expire = useCallback(() => {
    clearAgentWorkbench();
    setRevoked(true);
    setSession('anonymous');
  }, []);
  const [client] = useState(() => createAdminClient(expire, () => setCheckAccess(value => value + 1)));
  const retry = useCallback(() => {
    setSession('checking');
    setProbe(value => value + 1);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void client.session(controller.signal).then(result => {
      if (!controller.signal.aborted) setSession(result);
    }).catch(error => {
      if (controller.signal.aborted) return;
      if (sessionDenied(error)) {
        client.clearSession();
        clearAgentWorkbench();
        if (error instanceof AdminError && error.status === 403) setRevoked(true);
      }
      setSession(sessionDenied(error) ? 'anonymous' : { error: describeAdminError(error) });
    });
    return () => controller.abort();
  }, [client, probe]);

  useEffect(() => {
    const onPageShow = (event: PageTransitionEvent) => { if (event.persisted) retry(); };
    window.addEventListener('pageshow', onPageShow);
    return () => window.removeEventListener('pageshow', onPageShow);
  }, [retry]);

  const refresh = useCallback(async (signal: AbortSignal) => {
    try {
      const next = await client.session(signal);
      if (!signal.aborted) setSession(current => isAuthenticated(current) ? next : current);
    } catch (cause) {
      if (!signal.aborted && sessionDenied(cause)) {
        client.clearSession();
        expire();
      }
      throw cause;
    }
  }, [client, expire]);
  useAdminRead(refresh, 5000, isAuthenticated(session));
  useEffect(() => {
    if (!checkAccess) return;
    const controller = new AbortController();
    void refresh(controller.signal).catch(() => undefined);
    return () => controller.abort();
  }, [checkAccess, refresh]);

  if (isAuthenticated(session)) {
    const legacyRole = legacyConsoleRole(session);
    const grants = session.grants ?? (legacyRole ? [{ role: legacyRole, scope: {} }] : []);
    return <GatewayConsole connection={client} session={{ ...session, grants }} legacyRole={legacyRole}
      onLogout={async () => {
        await client.logout();
        clearAgentWorkbench();
        window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search);
        setRevoked(false);
        setSession('anonymous');
      }} />;
  }
  return <LoginScreen>
    {revoked ? <Notice message="登入已失效或授權已撤回，請重新登入。" /> : null}
    {session === 'checking' ? <Loading text="正在確認管理登入…" /> :
      typeof session === 'object'
        ? <Notice message={session.error} retry={retry} />
        : <LoginForm client={client} onAuthenticated={next => { setRevoked(false); setSession(next); }} />}
  </LoginScreen>;
}

const FixtureEntry = import.meta.env.DEV && import.meta.env.VITE_ENTERPRISE_FIXTURES === '1'
  ? lazy(() => import('./enterprise/fixtures')) : undefined;

createRoot(document.getElementById('root')!).render(<StrictMode>
  {FixtureEntry ? <Suspense fallback={<Loading text="正在載入 E0 預覽…" />}><FixtureEntry /></Suspense> : <GatewayAdmin />}
</StrictMode>);
