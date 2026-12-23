import { useContext, useState } from 'react';
import { loginMessage, type Client, type Session } from './api';
import splashSmall from './assets/login-splash-960.webp';
import splash from './assets/login-splash.webp';
import { CorgiMark } from './brand';
import { DeploymentContext } from './deployment';

function TokenFields() {
  return (
    <>
      <label className="field">
        <span className="field-title">管理權杖</span>
        <input name="token" type="password" required autoFocus autoComplete="off" />
      </label>
      <label className="field">
        <span className="field-title">
          登入原因<small>選填</small>
        </span>
        <input name="reason" maxLength={512} />
      </label>
    </>
  );
}

function AccountFields() {
  return (
    <>
      <label className="field">
        企業帳號
        <input name="username" required autoFocus autoComplete="username" autoCapitalize="none" spellCheck={false} />
      </label>
      <label className="field">
        密碼
        <input name="password" type="password" required autoComplete="current-password" />
      </label>
    </>
  );
}

function Splash() {
  return (
    <picture>
      <source type="image/webp" srcSet={`${splashSmall} 960w, ${splash} 1672w`} sizes="(max-width: 760px) 100vw, 55vw" />
      <img className="splash" alt="" src="./login-splash.png" width={1672} height={941} fetchPriority="high" />
    </picture>
  );
}

export function Login({ client, login, notice }: { client: Client; login: (session: Session) => void; notice: string }) {
  const { tokenLogin, accountLogin } = useContext(DeploymentContext);
  const [token, setToken] = useState(!accountLogin);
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
      const session = token
        ? await client.call('loginAdminSession', { body: { adminToken: get('token'), reason: get('reason') || undefined } })
        : await client.call('loginAdminLDAP', { body: { username: get('username'), password: get('password') } });
      login(session);
    } catch (err) {
      setError(loginMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="login">
      <Splash />
      <form key={String(token)} onSubmit={submit}>
        <div className="brand">
          <CorgiMark /> Corgi
        </div>
        <h1>登入管理台</h1>
        {token ? <TokenFields /> : <AccountFields />}
        {error && (
          <p role="alert" className="alert">
            {error}
          </p>
        )}
        <button className="primary" disabled={busy}>
          {busy ? '登入中…' : '登入'}
        </button>
        {tokenLogin && accountLogin && (
          <button type="button" className="quiet" disabled={busy} onClick={switchMode}>
            {token ? '使用企業帳號登入' : '使用管理權杖登入'}
          </button>
        )}
      </form>
    </main>
  );
}
