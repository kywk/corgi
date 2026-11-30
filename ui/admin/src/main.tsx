import { StrictMode, useEffect, useId, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Button, ConsoleShell, Field, Loading, Notice } from '@agent-gateway/ui';
import { AdminError, createAdminClient, describeAdminError } from './api';
import type { AdminClient, AdminRole } from './api';
import { CompanyAgentsPage } from './company-agents';
import { field, TextField, useAdminAction } from './components';
import { NodesPage } from './nodes';
import { AuditPage, TasksPage } from './operations';
import { ProjectPage, ProjectsPage } from './projects';
import { useRoute } from './routes';
import '@agent-gateway/ui/styles.css';
import { CorgiMark, NavIcon } from './brand';
import './styles.css';

type Session = 'checking' | 'anonymous' | { role: AdminRole } | { error: string };

function GatewayAdmin() {
  const [session, setSession] = useState<Session>('checking');
  const [probe, setProbe] = useState(0);
  const [client] = useState(() => createAdminClient(() => setSession('anonymous')));
  useEffect(() => {
    const controller = new AbortController();
    void client.session(controller.signal).then(result => {
      if (!controller.signal.aborted) setSession(result);
    }).catch(error => {
      if (controller.signal.aborted) return;
      setSession(error instanceof AdminError && error.status === 401 ? 'anonymous' : { error: describeAdminError(error) });
    });
    return () => controller.abort();
  }, [client, probe]);

  if (typeof session === 'object' && 'role' in session) return <AdminPages client={client} role={session.role} onLogout={() => setSession('anonymous')} />;
  return <main className="ag-ui ag-entry">
    <div className="ag-panel admin-login">
      <div className="ag-panel-body ag-stack">
        <div className="login-mast"><CorgiMark /><span>Corgi</span></div>
        <h1>登入 Corgi</h1>
        {session === 'checking' ? <Loading text="正在確認管理登入…" /> :
          session === 'anonymous' ? <Login client={client} onAuthenticated={setSession} /> :
            <Notice message={session.error} retry={() => { setSession('checking'); setProbe(value => value + 1); }} />}
      </div>
    </div>
  </main>;
}

function Login({ client, onAuthenticated }: { client: AdminClient; onAuthenticated: (session: { role: AdminRole }) => void }) {
  const { busy, error, run } = useAdminAction();
  const formId = useId();
  const [visible, setVisible] = useState(false);
  const [role, setRole] = useState<AdminRole>('platform_admin');
  return <form action="./v1/admin/session" method="post" className="ag-stack" aria-describedby={formId}
    onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const token = field(new FormData(form), 'admin_token');
      form.querySelector<HTMLInputElement>('input[name="admin_token"]')!.value = '';
      setVisible(false);
      void run(async () => { onAuthenticated(await client.login(token, role)); });
    }}>
    <Field label="登入身分">{control => <select {...control} value={role} disabled={busy} onChange={event => {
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
  </form>;
}

const menu = [
  ['projects', 'Projects', false], ['company-agents', '公司 Agent', true], ['nodes', '執行節點', true],
  ['tasks', 'Agent 任務', false], ['audit', '稽核紀錄', false],
] as const;

function AdminPages({ client, role, onLogout }: { client: AdminClient; role: AdminRole; onLogout: () => void }) {
  const route = useRoute();
  const { busy, error, run } = useAdminAction();
  const platformAdmin = role === 'platform_admin';
  const pages = menu.filter(([, , platformOnly]) => platformAdmin || !platformOnly);
  const page = pages.some(([id]) => id === route.page) ? route.page : 'projects';
  useEffect(() => {
    const section = menu.find(([id]) => id === page)?.[1] ?? 'Projects';
    document.title = `${section} · Corgi 管理台`;
    return () => { document.title = 'Corgi 管理台'; };
  }, [page]);
  return <ConsoleShell brand={<a href="#projects" className="corgi-brand"><CorgiMark /><span>Corgi<small>Agent Gateway</small></span></a>}
    navigation={pages.map(([id, label]) =>
      <a href={`#${id}`} key={id} aria-current={page === id ? 'page' : undefined}><NavIcon name={id} />{label}</a>)}
    identity={<div className="admin-identity"><span>{platformAdmin ? '平台管理者' : 'Project 管理者'}</span><button type="button" disabled={busy} onClick={() => {
      void run(async () => {
        await client.logout();
        onLogout();
      });
    }}>{busy ? '登出中…' : '登出'}</button></div>}>
    {error ? <Notice message={error} /> : null}
    {page === 'projects' ? route.page === 'projects' && route.id
      ? <ProjectPage key={route.id} client={client} id={route.id} detail={route.detail} platformAdmin={platformAdmin} />
      : <ProjectsPage client={client} platformAdmin={platformAdmin} /> : null}
    {page === 'company-agents' ? <CompanyAgentsPage client={client} /> : null}
    {page === 'nodes' ? <NodesPage client={client} /> : null}
    {page === 'tasks' ? <TasksPage client={client} id={route.id} /> : null}
    {page === 'audit' ? <AuditPage client={client} /> : null}
  </ConsoleShell>;
}

createRoot(document.getElementById('root')!).render(<StrictMode><GatewayAdmin /></StrictMode>);
