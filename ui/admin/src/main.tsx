import { useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ApiError, createClient, message, type Session } from './api';
import { SkeletonRows } from './components/feedback';
import { Login } from './login';
import { ResourcesContext, createResources } from './resources';
import { Shell } from './shell';
import './styles/base.css';
import './styles/shell.css';
import './styles/data.css';
import './styles/overlay.css';

function App() {
  const [session, setSession] = useState<Session | null>();
  const [notice, setNotice] = useState('');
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
    client
      .call('getAdminSession', {})
      .then(setSession)
      .catch((err) => {
        if (!(err instanceof ApiError && err.problem.status === 401)) setNotice(message(err));
        setSession(null);
      });
  }, [client]);

  if (session === undefined)
    return (
      <main className="starting">
        <SkeletonRows />
      </main>
    );
  if (session === null)
    return (
      <Login
        client={client}
        notice={notice}
        login={(value) => {
          setNotice('');
          setSession(value);
        }}
      />
    );
  return (
    <ResourcesContext value={resources}>
      <Shell session={session} client={client} logout={end} />
    </ResourcesContext>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
