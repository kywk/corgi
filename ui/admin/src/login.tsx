import { useContext, useState } from 'react';
import { loginMessage, type Client, type Session } from './api';
import splashSmall from './assets/brand/login-art-960.webp';
import splash from './assets/brand/logo.webp';
import { NavIcon } from './brand';
import { PreferencesButton } from './preferences';
import { DeploymentContext } from './deployment';

function TokenFields({ demo }: { demo?: boolean }) {
  const demoFill = import.meta.env.VITE_DEMO_MODE === '1' && Boolean(demo);
  return (
    <>
      <label className="field">
        <span className="field-title">管理權杖</span>
        <span className="login-input">
          <NavIcon name="key" />
          <input
            placeholder="請輸入管理權杖"
            name="token"
            type="password"
            defaultValue={import.meta.env.VITE_DEMO_MODE === '1' && demoFill ? 'corgi-demo-token' : undefined}
            required={!demoFill}
            autoFocus={!demoFill}
            autoComplete="off"
          />
        </span>
      </label>
      <label className="field">
        <span className="field-title">
          登入原因<small>選填</small>
        </span>
        <input
          name="reason"
          maxLength={512}
          defaultValue={import.meta.env.VITE_DEMO_MODE === '1' && demoFill ? 'Interactive synthetic demo' : undefined}
        />
      </label>
    </>
  );
}

function AccountFields({ demo, selectedRole }: { demo?: boolean; selectedRole?: string }) {
  const demoFill = import.meta.env.VITE_DEMO_MODE === '1' && Boolean(demo);
  return (
    <>
      <label className="field">
        企業帳號
        <span className="login-input">
          <NavIcon name="user" />
          <input
            placeholder="請輸入企業帳號"
            name="username"
            defaultValue={
              import.meta.env.VITE_DEMO_MODE === '1' && demoFill
                ? `demo.${(selectedRole || 'superadmin').replace(/\s+/g, '.')}`
                : undefined
            }
            required={!demoFill}
            autoFocus={!demoFill}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
          />
        </span>
      </label>
      <label className="field">
        密碼
        <span className="login-input">
          <NavIcon name="lock" />
          <input
            placeholder="請輸入密碼"
            name="password"
            type="password"
            defaultValue={import.meta.env.VITE_DEMO_MODE === '1' && demoFill ? 'corgi-demo-pass' : undefined}
            required={!demoFill}
            autoComplete="current-password"
          />
        </span>
      </label>
    </>
  );
}

function Splash() {
  return (
    <picture>
      <source type="image/webp" srcSet={`${splashSmall} 960w, ${splash} 1672w`} sizes="(max-width: 800px) 100vw, 55vw" />
      <img className="splash" alt="" src="./brand/login-art.png" width={1672} height={941} fetchPriority="high" />
    </picture>
  );
}

export function Login({ client, login, notice }: { client: Client; login: (session: Session) => void; notice: string }) {
  const deployment = useContext(DeploymentContext);
  const { tokenLogin, accountLogin } = deployment;
  const demoIdentities = import.meta.env.VITE_DEMO_MODE === '1' ? deployment.demoIdentities : undefined;
  const hasDemo = import.meta.env.VITE_DEMO_MODE === '1' && Boolean(demoIdentities && demoIdentities.length > 0);
  const [token, setToken] = useState(!accountLogin);
  const [demoIdentity, setDemoIdentity] = useState(() =>
    import.meta.env.VITE_DEMO_MODE === '1' ? (demoIdentities?.[0]?.role ?? '') : '',
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(notice);

  function switchMode() {
    setToken(!token);
    setError('');
  }
  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    const get = (key: string) => String(data.get(key) ?? '');
    setBusy(true);
    setError('');
    try {
      const session =
        import.meta.env.VITE_DEMO_MODE === '1' && hasDemo
          ? await (token
              ? client.call('loginAdminSession', {
                  body: {
                    adminToken: get('token'),
                    reason: get('reason') || undefined,
                    demoRole: get('demoIdentity') || demoIdentity,
                  } as never,
                })
              : client.call('loginAdminLDAP', {
                  body: {
                    username: get('username'),
                    password: get('password'),
                    demoRole: get('demoIdentity') || demoIdentity,
                  } as never,
                }))
          : await (token
              ? client.call('loginAdminSession', {
                  body: { adminToken: get('token'), reason: get('reason') || undefined },
                })
              : client.call('loginAdminLDAP', {
                  body: { username: get('username'), password: get('password') },
                }));
      login(session);
    } catch (err) {
      setError(loginMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="login">
      <PreferencesButton />
      <section className="login-brand ds-art">
        <Splash />
        <strong>Corgi</strong>
        <span>Agent Gateway 管理台</span>
      </section>
      <form key={String(token)} onSubmit={submit}>
        <h1>登入管理台</h1>
        {import.meta.env.VITE_DEMO_MODE === '1' && hasDemo && demoIdentities && (
          <label className="field" htmlFor="demo-identity">
            <span className="field-title">
              示範身分<small>合成資料展示</small>
            </span>
            <select
              id="demo-identity"
              name="demoIdentity"
              value={demoIdentity}
              onChange={(event) => setDemoIdentity(event.target.value)}
              style={{ minHeight: 48, fontSize: 16, width: '100%' }}
            >
              {demoIdentities.map((identity) => (
                <option key={identity.id} value={identity.role}>
                  {identity.label}
                </option>
              ))}
            </select>
          </label>
        )}
        {token ? (
          <TokenFields demo={import.meta.env.VITE_DEMO_MODE === '1' && hasDemo} />
        ) : (
          <AccountFields demo={import.meta.env.VITE_DEMO_MODE === '1' && hasDemo} selectedRole={demoIdentity} />
        )}
        {error && (
          <p role="alert" className="alert">
            {error}
          </p>
        )}
        <button className="primary" disabled={busy}>
          {busy ? '登入中…' : '登入'} <NavIcon name="arrow" />
        </button>
        {tokenLogin && accountLogin && (
          <button type="button" className="quiet" disabled={busy} onClick={switchMode}>
            <NavIcon name={token ? 'user' : 'key'} />
            {token ? '使用企業帳號登入' : '使用管理權杖登入'}
          </button>
        )}
      </form>
    </main>
  );
}
