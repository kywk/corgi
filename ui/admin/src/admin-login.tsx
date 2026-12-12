import type { ReactNode } from 'react';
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
  const oidcError = route.query.get('oidc_error') ?? new URLSearchParams(window.location.search).get('oidc_error');
  const returnTo = loginReturn(route);
  const oidc = new URLSearchParams({ return_to: returnTo });
  const tokenError = failure instanceof AdminError ? 'HTTP ' + failure.status : 'NETWORK';
  const [code, reason] = loginIssue(oidcError);

  return <div className="ag-stack">
    <div className="admin-login-oidc">
      <p>使用公司帳號登入，依角色查看可管理的工作區和專案。</p>
      {oidcError !== null ? <div role="alert">
        <p className="ag-error">{reason}</p>
        <small>追查碼 <code>{code}</code>。若仍無法登入，請將代碼與發生時間提供給管理員。</small>
      </div> : null}
      <a href={`./v1/admin/session/oidc?${oidc}`} className="button primary">
        {oidcError !== null ? '重新使用企業帳號登入' : '使用企業帳號登入'}
      </a>
    </div>
    {import.meta.env.VITE_ADMIN_TOKEN_LOGIN !== '0' ? <details className="login-alternative">
      <summary>使用管理權杖或緊急登入</summary>
      <form className="ag-stack" onChange={reset} onSubmit={event => {
        event.preventDefault();
        const form = new FormData(event.currentTarget);
        const token = String(form.get('token') ?? '').trim();
        const reason = String(form.get('reason') ?? '').trim();
        if (!token) return;
        void run(async () => {
          const session = await client.login(token, reason || undefined);
          if (oidcError !== null || returnTo !== window.location.hash) {
            const url = new URL(window.location.href);
            url.searchParams.delete('oidc_error');
            url.hash = returnTo;
            window.history.replaceState(null, '', url);
          }
          onAuthenticated(session);
        });
      }}>
        <Field label="管理權杖" required error={error && `${error} 請確認後重試。追查碼 ${tokenError}`} hint="供初次設定或緊急維護使用。一般登入請選上方的企業帳號。">
          {control => <input {...control} type="password" name="token" autoComplete="off" readOnly={busy} />}
        </Field>
        <TextField label="緊急登入理由（使用緊急權杖時必填）" name="reason" maxLength={512} readOnly={busy}
          hint="僅使用部署設定的緊急憑證時填寫，成功後將寫入稽核紀錄。" />
        <Button disabled={busy} type="submit">{busy ? '登入中…' : '以管理權杖登入'}</Button>
      </form>
    </details> : null}
  </div>;
}

export { describeAdminError };

export function loginIssue(value: string | null) {
  switch (value) {
    case 'expired':
    case 'timeout':
    case 'login_timeout':
    case 'unauthenticated':
      return ['OIDC_TIMEOUT', '登入逾時或驗證已失效，請重新登入。'];
    case 'access_denied':
    case 'forbidden':
      return ['OIDC_DENIED', '未取得登入授權，請確認公司帳號或聯絡管理員。'];
    case 'temporarily_unavailable':
    case 'server_error':
      return ['OIDC_SERVICE', '企業登入服務暫時無法使用，請稍後重試。'];
    default:
      return ['OIDC_FAILED', '企業登入未完成，請重新登入。'];
  }
}
