import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Field } from '@agent-gateway/ui';
import type { AdminConnection, AdminSession, LoginRole } from './api';
import { CorgiMark } from './brand';
import { field, useAdminAction } from './components';
import { useRoute } from './routes';

export function LoginScreen({ children }: { children: ReactNode }) {
  useEffect(() => { document.title = '登入 · Corgi'; }, []);
  return <main className="ag-ui ag-entry admin-entry">
    <figure className="admin-splash">
      <img src={`${import.meta.env.BASE_URL}login-splash.png`} width={1672} height={941}
        alt="Corgi Agent Gateway 將服務請求調度至不同 AI Agent 的示意圖" />
    </figure>
    <div className="admin-login">
      <div className="admin-login-content ag-stack">
        <div className="login-mast"><CorgiMark /><span>Corgi</span></div>
        <h1>登入 Corgi</h1>
        {children}
      </div>
    </div>
  </main>;
}

export function LoginForm({ client, onAuthenticated }: { client: AdminConnection; onAuthenticated: (session: AdminSession) => void }) {
  const { busy, error, reset, run } = useAdminAction();
  const [visible, setVisible] = useState(false);
  const [role, setRole] = useState<LoginRole>('platform_admin');
  useRoute();
  const oidc = new URLSearchParams({ return_to: window.location.hash });
  const projectKey = role === 'project_admin';
  const label = projectKey ? 'Project 管理 Key' : '管理權杖';
  return <>
    <a href={`./v1/admin/session/oidc?${oidc}`} className="button primary">使用企業帳號登入</a>
    <form action="./v1/admin/session" method="post" className="ag-stack admin-credential-form" aria-label="使用管理憑證登入"
      onSubmit={event => {
        event.preventDefault();
        const form = event.currentTarget;
        const token = field(new FormData(form), 'admin_token');
        form.reset();
        setVisible(false);
        void run(async () => { onAuthenticated(await client.login(token, role)); });
      }}>
      <Field label="登入身分">{control => <select {...control} name="role" value={role} disabled={busy} onChange={event => {
        setRole(event.currentTarget.value === 'project_admin' ? 'project_admin' : 'platform_admin');
        setVisible(false);
        reset();
      }}>
        <option value="platform_admin">平台管理者</option>
        <option value="project_admin">Project 管理者</option>
      </select>}</Field>
      <Field label={label} required error={error} hint={projectKey
        ? '使用核發給此 Project 的管理 Key。重新載入頁面時需再次登入。' : '使用部署時設定的平台管理權杖。'}>
        {control => <div className="login-secret">
          <input {...control} key={role} name="admin_token" type={visible ? 'text' : 'password'}
            autoComplete="off" autoCapitalize="none" spellCheck={false} disabled={busy} />
          <button type="button" aria-label={`顯示${label}`} aria-pressed={visible} disabled={busy}
            onClick={() => setVisible(value => !value)}>{visible ? '隱藏' : '顯示'}</button>
        </div>}
      </Field>
      <Button disabled={busy} type="submit">{busy ? '登入中…' : '登入管理台'}</Button>
    </form>
  </>;
}
