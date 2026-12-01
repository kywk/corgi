import { lazy, StrictMode, Suspense, useCallback, useEffect, useId, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Button, Field, Loading, Notice } from '@agent-gateway/ui';
import { AdminError, createAdminClient, describeAdminError } from './api';
import type { AdminConnection, AdminSession, LoginRole } from './api';
import { AgentResourcesPage } from './agent-resource-route';
import { CompanyAgentsPage } from './company-agents';
import { field, isIdentifier, TextField, useAdminAction } from './components';
import { NodesPage } from './nodes';
import { AuditPage, TasksPage } from './operations';
import { ProjectPage, ProjectsPage } from './projects';
import { adminHref, useRoute } from './routes';
import { GatewayConsole } from './enterprise/console';
import { WorkbenchShell } from './workbench-shell';
import type { NavigationPage } from './workbench-shell';
import '@agent-gateway/ui/styles.css';
import { CorgiMark } from './brand';
import './styles.css';

type Session = 'checking' | 'anonymous' | AdminSession | { error: string };

function legacyConsoleRole({ role, actor, grants }: AdminSession): LoginRole | undefined {
  if (role !== 'platform_admin' && role !== 'project_admin') return;
  if (grants === undefined) return role;

  // E1 also returns grants for V1 credentials. Match their original role and scope.
  if (grants.length !== 1) return;
  const [grant] = grants;
  if (grant.role !== role || grant.scope.workspace_id || grant.permissions?.length) return;
  if (role === 'platform_admin' && actor?.kind === 'system' && !grant.scope.project_id) return role;
  if (role === 'project_admin' && actor?.kind === 'consumer' && grant.scope.project_id) return role;
}

function GatewayAdmin() {
  const [session, setSession] = useState<Session>('checking');
  const [probe, setProbe] = useState(0);
  const [revoked, setRevoked] = useState(false);
  const revoke = useCallback(() => {
    setRevoked(true);
    setSession('anonymous');
    window.location.replace('#scope');
  }, []);
  const [client] = useState(() => createAdminClient(revoke));
  const denied = useCallback(() => { client.clearSession(); revoke(); }, [client, revoke]);
  const logout = useCallback(() => { setSession('anonymous'); setRevoked(false); }, []);
  useEffect(() => {
    const controller = new AbortController();
    void client.session(controller.signal).then(result => {
      if (!controller.signal.aborted) setSession(result);
    }).catch(error => {
      if (controller.signal.aborted) return;
      setSession(error instanceof AdminError && [401, 403].includes(error.status) ? 'anonymous' : { error: describeAdminError(error) });
    });
    return () => controller.abort();
  }, [client, probe]);

  if (typeof session === 'object' && 'role' in session) {
    const legacyRole = legacyConsoleRole(session);
    if (legacyRole) return <AdminPages client={client} session={session} role={legacyRole} onLogout={logout} />;
    if (session.grants) return <GatewayConsole connection={client} session={{ ...session, grants: session.grants }}
      onSession={setSession} onDenied={denied} onLogout={logout} />;
  }
  return <main className="ag-ui ag-entry">
    <div className="ag-panel admin-login">
      <div className="ag-panel-body ag-stack">
        <div className="login-mast"><CorgiMark /><span>Corgi</span></div>
        <h1>登入 Corgi</h1>
        {revoked ? <Notice message="登入已失效或授權已撤回，請重新登入。" /> : null}
        {session === 'checking' ? <Loading text="正在確認管理登入…" /> :
          typeof session === 'object' && 'error' in session
            ? <Notice message={session.error} retry={() => { setSession('checking'); setProbe(value => value + 1); }} />
            : <Login client={client} onAuthenticated={next => { setRevoked(false); setSession(next); }} />}
      </div>
    </div>
  </main>;
}

function Login({ client, onAuthenticated }: { client: AdminConnection; onAuthenticated: (session: AdminSession) => void }) {
  const { busy, error, run } = useAdminAction();
  const formId = useId();
  const [visible, setVisible] = useState(false);
  const [role, setRole] = useState<LoginRole>('platform_admin');
  useRoute();
  const oidc = new URLSearchParams({ return_to: window.location.hash });
  return <>
    <a href={`./v1/admin/session/oidc?${oidc}`}>使用企業帳號登入</a>
    <form action="./v1/admin/session" method="post" className="ag-stack" aria-describedby={formId}
    onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const token = field(new FormData(form), 'admin_token');
      form.querySelector<HTMLInputElement>('input[name="admin_token"]')!.value = '';
      setVisible(false);
      void run(async () => { onAuthenticated(await client.login(token, role)); });
    }}>
    <Field label="登入身分">{control => <select {...control} name="role" value={role} disabled={busy} onChange={event => {
      setRole(event.currentTarget.value === 'project_admin' ? 'project_admin' : 'platform_admin');
      setVisible(false);
    }}>
      <option value="platform_admin">平台管理者</option>
      <option value="project_admin">Project 管理者</option>
    </select>}</Field>
    <p id={formId} className="ag-hint">{role === 'platform_admin' ? '使用部署時設定的平台管理權杖。'
      : '使用核發給此 Project 的管理 Key。重新載入頁面時需再次登入。'}</p>
    <div className="login-secret">
      <TextField key={role} label={role === 'platform_admin' ? '管理權杖' : 'Project 管理 Key'} name="admin_token"
        type={visible ? 'text' : 'password'} autoComplete="off" autoCapitalize="none" spellCheck={false} required disabled={busy} />
      <button type="button" aria-label="顯示管理權杖" aria-pressed={visible} disabled={busy}
        onClick={() => setVisible(value => !value)}>{visible ? '隱藏' : '顯示'}</button>
    </div>
    <Button variant="primary" type="submit" disabled={busy}>{busy ? '登入中…' : '登入管理台'}</Button>
    {error ? <Notice message={error} /> : null}
    </form>
  </>;
}

function AdminPages({ client, session, role, onLogout }: {
  client: AdminConnection; session: AdminSession; role: LoginRole; onLogout: () => void;
}) {
  const route = useRoute();
  const platformAdmin = role === 'platform_admin';
  const projectId = session.grants?.[0]?.scope.project_id;
  const canNavigate = (page: NavigationPage) => page === 'projects' || page === 'tasks' || page === 'audit' ||
    (platformAdmin && (page === 'company-agents' || page === 'nodes' || page === 'agent-resources'));
  const wrongProject = Boolean(projectId && route.page === 'projects' && route.id && route.id !== projectId);
  const wrongLibraryScope = (route.page === 'agent-resources' && Boolean(route.scope.project_id || route.scope.workspace_id)) ||
    (route.page === 'projects' && route.detail === 'agent-resources' &&
      Boolean(!isIdentifier(route.id) || route.scope.workspace_id || route.scope.project_id && route.scope.project_id !== route.id));
  const denied = wrongProject || wrongLibraryScope || (route.page !== 'scope' && !canNavigate(route.page));
  const page = denied || route.page === 'scope' ? 'projects' : route.page;
  const selectedProject = !denied && route.page === 'projects' ? route.id : '';
  useEffect(() => {
    if (denied) window.location.replace(adminHref('projects'));
  }, [denied]);
  return <WorkbenchShell page={page} home={adminHref('projects')} canNavigate={canNavigate} href={adminHref}
    scope={selectedProject ? null : <div className="admin-scope-label"><span>目前範圍</span>
      <strong>{projectId || (platformAdmin ? '公司' : '授權 Project')}</strong></div>}
    roles={platformAdmin ? '平台管理者' : 'Project 管理者'} onLogout={async () => { await client.logout(); onLogout(); }}>
    {page === 'projects' ? selectedProject
      ? <ProjectPage key={selectedProject} client={client} id={selectedProject} detail={route.detail} platformAdmin={platformAdmin}
        resourceLibrary={{ request: client.request, access: 'manage', actor: session.actor }} />
      : <ProjectsPage client={client} platformAdmin={platformAdmin} /> : null}
    {page === 'company-agents' ? <CompanyAgentsPage client={client} selectedId={route.agentId} /> : null}
    {page === 'agent-resources' ? <AgentResourcesPage request={client.request} access="manage" actor={session.actor} /> : null}
    {page === 'nodes' ? <NodesPage client={client} /> : null}
    {page === 'tasks' ? <TasksPage client={client} id={route.id} /> : null}
    {page === 'audit' ? <AuditPage client={client} /> : null}
  </WorkbenchShell>;
}

const FixtureEntry = import.meta.env.DEV && import.meta.env.VITE_ENTERPRISE_FIXTURES === '1'
  ? lazy(() => import('./enterprise/fixtures')) : undefined;

createRoot(document.getElementById('root')!).render(<StrictMode>
  {FixtureEntry ? <Suspense fallback={<Loading text="正在載入 E0 預覽…" />}><FixtureEntry /></Suspense> : <GatewayAdmin />}
</StrictMode>);
