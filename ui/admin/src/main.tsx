import { useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ApiError, createClient, type Session } from './api';
import { DeploymentContext, loadDeployment, unknownDeployment } from './deployment';
import { SkeletonRows } from './components/feedback';
import { Login } from './login';
import { LocaleNotice } from './preferences';
import { ResourcesContext, createResources } from './resources';
import { Shell } from './shell';
import './styles/base.css';
import './styles/shell.css';
import './styles/login.css';
import './styles/navigation.css';
import './styles/data.css';
import './styles/overlay.css';
import './styles/dogstack.css';
import { i18n, scope, useLocale } from './i18n';

const t = scope('shell');

function App() {
  const [session, setSession] = useState<Session | null>();
  const [deployment, setDeployment] = useState(unknownDeployment);
  const [notice, setNotice] = useState<unknown>();
  const language = useLocale();
  const signedOut = session === null;
  useEffect(() => {
    if (signedOut) document.title = t(import.meta.env.VITE_DEMO_MODE === '1' ? 'demoTitle' : 'appTitle');
  }, [signedOut, language]);
  const { client, resources, end } = useMemo(() => {
    const end = () => {
      resources.clear();
      setSession(null);
    };
    const client = createClient(end);
    const resources = createResources(client);
    return { client, resources, end };
  }, []);
  useEffect(() => {
    const settings = loadDeployment().then(setDeployment);
    client
      .call('getAdminSession', {})
      .catch((err) => {
        if (!(err instanceof ApiError && err.problem.status === 401)) setNotice(err);
        return null;
      })
      .then((found) => settings.then(() => setSession(found)));
  }, [client]);

  if (session === undefined)
    return (
      <main className="starting">
        <SkeletonRows />
      </main>
    );
  if (session === null)
    return (
      <DeploymentContext value={deployment}>
        <Login
          client={client}
          notice={notice}
          login={(value) => {
            setNotice(undefined);
            setSession(value);
          }}
        />
      </DeploymentContext>
    );
  return (
    <DeploymentContext value={deployment}>
      <ResourcesContext value={resources}>
        <Shell session={session} client={client} logout={end} />
      </ResourcesContext>
    </DeploymentContext>
  );
}

// 語言包就緒後才顯示，避免閃過其他語言。
void i18n.start().then(() => createRoot(document.getElementById('root')!).render(<><App /><LocaleNotice /></>));
