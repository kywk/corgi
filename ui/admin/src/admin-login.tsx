import { useState, type ReactNode } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import type { AdminConnection, AdminSession } from './api';
import { AdminError, describeAdminError } from './api';
import { CorgiMark } from './brand';
import { TextField, useAdminAction } from './components';
import { loginReturn, useRoute } from './routes';

export function LoginScreen({ children }: { children: ReactNode }) {
  return <main className="ag-ui ag-entry admin-entry">
    <figure className="admin-splash">
      <img src={`${import.meta.env.BASE_URL}login-splash.png`} width={1672} height={941}
        alt="Corgi Agent Gateway 將服務請求調度至不同 AI Agent 的示意圖" />
    </figure>
    <div className="admin-login">
      <div className="admin-login-content ag-stack">
        <div className="login-mast"><CorgiMark /><span>Corgi</span></div>
        <h1>登入管理台</h1>
        {children}
      </div>
    </div>
  </main>;
}

export function LoginForm({ client, onAuthenticated }: { client: AdminConnection; onAuthenticated: (session: AdminSession) => void }) {
  const route = useRoute();
  const { busy, error, failure, reset, run } = useAdminAction();
  const [method, setMethod] = useState<'ldap' | 'token'>('ldap');
  const returnTo = loginReturn(route);
  const trackingCode = failure instanceof AdminError ? 'HTTP ' + failure.status : 'NETWORK';

  function finish(session: AdminSession) {
    if (returnTo !== window.location.hash) {
      const url = new URL(window.location.href);
      url.hash = returnTo;
      window.history.replaceState(null, '', url);
    }
    onAuthenticated(session);
  }

  return <div className="ag-stack">
    <form method="post" className="admin-login-ldap" onChange={reset} onSubmit={event => {
      event.preventDefault();
      const form = new FormData(event.currentTarget);
      const username = String(form.get('username') ?? '').trim();
      const password = String(form.get('password') ?? '');
      setMethod('ldap');
      void run(async () => finish(await client.loginLDAP(username, password)));
    }}>
      <p>使用公司 LDAP 帳號登入，依角色查看可管理的工作區和專案。</p>
      <Field label="企業帳號" required>
        {control => <input {...control} name="username" autoComplete="username" autoCapitalize="none" spellCheck={false}
          pattern=".*\S.*" title="請輸入企業帳號" readOnly={busy} />}
      </Field>
      <Field label="密碼" required error={method === 'ldap' && failure ? `${loginIssue(failure)} 追查碼 ${trackingCode}` : undefined}>
        {control => <input {...control} type="password" name="password" autoComplete="current-password" readOnly={busy} />}
      </Field>
      <Button variant="primary" type="submit" disabled={busy}>
        {busy && method === 'ldap' ? '登入中…' : '使用企業帳號登入'}
      </Button>
    </form>
    {import.meta.env.VITE_ADMIN_TOKEN_LOGIN !== '0' ? <details className="login-alternative">
      <summary>使用管理權杖或緊急登入</summary>
      <form method="post" className="ag-stack" onChange={reset} onSubmit={event => {
        event.preventDefault();
        const form = new FormData(event.currentTarget);
        const token = String(form.get('token') ?? '').trim();
        const reason = String(form.get('reason') ?? '').trim();
        if (!token) return;
        setMethod('token');
        void run(async () => finish(await client.login(token, reason || undefined)));
      }}>
        <Field label="管理權杖" required error={method === 'token' && error ? `${error} 請確認後重試。追查碼 ${trackingCode}` : undefined} hint="供初次設定或緊急維護使用。一般登入請選上方的企業帳號。">
          {control => <input {...control} type="password" name="token" autoComplete="off" readOnly={busy} />}
        </Field>
        <TextField label="緊急登入理由（使用緊急權杖時必填）" name="reason" maxLength={512} readOnly={busy}
          hint="僅使用部署設定的緊急憑證時填寫，成功後將寫入稽核紀錄。" />
        <Button disabled={busy} type="submit">{busy && method === 'token' ? '登入中…' : '以管理權杖登入'}</Button>
      </form>
    </details> : null}
  </div>;
}

export { describeAdminError };

function loginIssue(failure: unknown) {
  if (!(failure instanceof AdminError)) return describeAdminError(failure);
  switch (failure.status) {
    case 400: return '請確認企業帳號與密碼的格式。';
    case 401: return '企業帳號或密碼錯誤，請重新輸入。';
    case 403: return '未取得登入授權，請聯絡管理員。';
    case 404: return '尚未啟用 LDAP 登入，請聯絡管理員。';
    case 429: return '登入嘗試次數過多，請稍後再試。';
    default: return '企業登入服務暫時無法使用，請稍後重試。';
  }
}
