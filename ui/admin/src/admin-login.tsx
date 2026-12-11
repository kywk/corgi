import type { ReactNode } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import type { AdminConnection, AdminSession } from './api';
import { describeAdminError } from './api';
import { CorgiMark } from './brand';
import { TextField, useAdminAction } from './components';
import { useRoute } from './routes';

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
  const { query } = useRoute();
  const { busy, error, reset, run } = useAdminAction();
  const oidcError = query.get('oidc_error');
  const oidc = new URLSearchParams({ return_to: window.location.hash });

  return <div className="ag-stack">
    <div className="admin-login-oidc">
      <a href={`./v1/admin/session/oidc?${oidc}`} className="button primary">使用企業帳號登入</a>
      {oidcError ? <p className="ag-error" role="alert">企業登入未完成（{oidcError}），請重試或改用管理權杖。</p> : null}
    </div>
    <form className="ag-stack" onChange={reset} onSubmit={event => {
      event.preventDefault();
      const form = new FormData(event.currentTarget);
      const token = String(form.get('token') ?? '').trim();
      const reason = String(form.get('reason') ?? '').trim();
      if (!token) return;
      void run(async () => {
        onAuthenticated(await client.login(token, reason || undefined));
      });
    }}>
      <Field label="管理權杖" required error={error} hint="輸入平台 bootstrap 憑證，或搭配原因輸入緊急操作憑證。">
        {control => <input {...control} type="password" name="token" autoComplete="off" readOnly={busy} />}
      </Field>
      <TextField label="緊急登入理由（使用緊急權杖時必填）" name="reason" maxLength={512} readOnly={busy}
        hint="僅使用部署設定的緊急憑證時填寫，成功後將寫入稽核紀錄。" />
      <Button disabled={busy} type="submit">{busy ? '登入中…' : '以管理權杖登入'}</Button>
    </form>
  </div>;
}

export { describeAdminError };
