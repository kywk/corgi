import { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ApiError, createClient, message, type Client, type Session } from './api';
import { CorgiMark, NavIcon } from './brand';
import { Overview } from './overview';
import { ResourcePage } from './console';
import { pages } from './pages';
import './styles.css';
import './upstream/upstream.css';

function Login({
  client,
  login,
  notice,
}: {
  client: Client;
  login: (session: Session) => void;
  notice: string;
}) {
  const [token, setToken] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(notice);
  return (
    <div className="login">
      <img className="splash" alt="" src="./login-splash.png" />
      <form
        key={String(token)}
        onSubmit={async (e) => {
          e.preventDefault();
          const value = new FormData(e.currentTarget);
          const get = (key: string) => String(value.get(key) ?? '');
          setBusy(true);
          try {
            login(
              token
                ? await client.call('loginAdminSession', {
                    body: { adminToken: get('token'), reason: get('reason') || undefined },
                  })
                : await client.call('loginAdminLDAP', {
                    body: { username: get('username'), password: get('password') },
                  }),
            );
          } catch (err) {
            setError(message(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="brand">
          <CorgiMark /> Corgi
        </div>
        <h1>登入管理台</h1>
        {token ? (
          <>
            <label>
              管理權杖
              <input name="token" type="password" required autoComplete="off" />
            </label>
            <label>
              緊急登入原因
              <input name="reason" maxLength={512} />
            </label>
          </>
        ) : (
          <>
            <label>
              企業帳號
              <input name="username" required autoComplete="username" />
            </label>
            <label>
              密碼
              <input name="password" type="password" required autoComplete="current-password" />
            </label>
          </>
        )}
        {error && <p role="alert">{error}</p>}
        <button className="primary" disabled={busy}>
          登入
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            setToken(!token);
            setError('');
          }}
        >
          {token ? '使用 LDAP 登入' : '使用管理權杖或緊急登入'}
        </button>
      </form>
    </div>
  );
}

type Option = { id: string; name: string };
function Workspace({ session, client, logout }: { session: Session; client: Client; logout: () => void }) {
  const [route, setRoute] = useState(location.hash);
  const [menu, setMenu] = useState(false);
  const [version, setVersion] = useState(0);
  const [workspaces, setWorkspaces] = useState<Option[]>([]);
  const [projects, setProjects] = useState<Option[]>([]);
  const [workspaceId, setWorkspace] = useState('');
  const [projectId, setProject] = useState('');
  const [error, setError] = useState('');
  const page = pages.find((p) => '#' + encodeURIComponent(p.title) === route);

  useEffect(() => {
    const update = () => setRoute(location.hash);
    window.addEventListener('hashchange', update);
    return () => window.removeEventListener('hashchange', update);
  }, []);
  useEffect(() => {
    const abort = new AbortController();
    client
      .call('listWorkspaces', { query: { view: 'menu' } }, abort.signal)
      .then(({ workspaces }) => {
        if (abort.signal.aborted) return;
        setWorkspaces(workspaces);
        if (!workspaces.some((w) => w.id === workspaceId)) {
          setWorkspace(workspaces[0]?.id ?? '');
          setProject('');
          setProjects([]);
        }
      })
      .catch((err) => {
        if (!abort.signal.aborted) setError(message(err));
      });
    return () => abort.abort();
  }, [client, version, workspaceId]);
  useEffect(() => {
    if (!workspaceId) return;
    const abort = new AbortController();
    client
      .call('listProjects', { path: { workspaceId }, query: { view: 'menu' } }, abort.signal)
      .then(({ projects }) => {
        if (abort.signal.aborted) return;
        setProjects(projects);
        setProject((id) => (projects.some((p) => p.id === id) ? id : (projects[0]?.id ?? '')));
      })
      .catch((err) => {
        if (!abort.signal.aborted) setError(message(err));
      });
    return () => abort.abort();
  }, [client, workspaceId, version]);

  return (
    <div className="shell">
      <aside className={menu ? 'open' : ''}>
        <a className="brand" href="#" onClick={() => setMenu(false)}>
          <CorgiMark /> Corgi
        </a>
        <nav>
          <a href="#" aria-current={!page ? 'page' : undefined} onClick={() => setMenu(false)}>
            <NavIcon name="overview" />總覽
          </a>
          {pages.map((item) => (
            <div key={item.title}>
              {item.section && <small>{item.section}</small>}
              <a
                href={'#' + encodeURIComponent(item.title)}
                aria-current={page === item ? 'page' : undefined}
                onClick={() => setMenu(false)}
              >
                <NavIcon name={item.icon} />
                {item.title}
              </a>
            </div>
          ))}
        </nav>
      </aside>
      <div className="content">
        <header>
          <button className="mobile" aria-expanded={menu} onClick={() => setMenu(!menu)}>
            導覽
          </button>
          <select
            aria-label="工作區"
            value={workspaceId}
            onChange={(e) => {
              setWorkspace(e.target.value);
              setProject('');
              setProjects([]);
              setError('');
            }}
          >
            <option disabled value="">
              工作區
            </option>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
          </select>
          <select aria-label="專案" value={projectId} onChange={(e) => setProject(e.target.value)}>
            <option value="">全部專案</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
          <span>{session.actor.id}</span>
          <button
            onClick={async () => {
              try {
                await client.call('logoutAdminSession', {});
                logout();
              } catch (err) {
                setError(message(err));
              }
            }}
          >
            登出
          </button>
        </header>
        {error && <p role="alert">{error}</p>}
        {page ? (
          <ResourcePage
            key={JSON.stringify([page.title, workspaceId, projectId])}
            page={page}
            scope={{ workspaceId, projectId }}
            actor={session.actor.id}
            client={client}
            refreshMenus={() => setVersion((v) => v + 1)}
          />
        ) : (
          <Overview projectId={projectId} />
        )}
      </div>
    </div>
  );
}

function App() {
  const [session, setSession] = useState<Session | null>();
  const [notice, setNotice] = useState('');
  const [client] = useState(() => createClient(() => setSession(null)));
  useEffect(() => {
    client
      .call('getAdminSession', {})
      .then(setSession)
      .catch((err) => {
        if (!(err instanceof ApiError && err.problem.status === 401)) setNotice(message(err));
        setSession(null);
      });
  }, [client]);
  if (session === undefined) return <main>正在確認登入狀態…</main>;
  return session ? (
    <Workspace session={session} client={client} logout={() => setSession(null)} />
  ) : (
    <Login
      client={client}
      notice={notice}
      login={(value) => {
        setNotice('');
        setSession(value);
      }}
    />
  );
}

createRoot(document.getElementById('root')!).render(<App />);
