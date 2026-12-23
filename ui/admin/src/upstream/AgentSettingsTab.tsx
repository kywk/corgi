import { useState } from 'react';
import { message, type Client } from '../api';
import { ErrorNotice, toast } from '../components/feedback';
import { Labelled } from '../form-controls';
import { AuthFields, authConfig, authValues, type AgentPath, type AuthValues } from './auth-fields';
import { CardProbe } from './CardProbe';
import type { ProbeUpstreamAgentResponse, UpstreamAgentDetail } from './helpers';

const defaultCard = (endpoint: string) => (endpoint ? `${endpoint.replace(/\/+$/, '')}/.well-known/agent-card.json` : '');

interface Draft {
  name: string;
  endpoint: string;
  auth: AuthValues;
  credential: string;
  clear: boolean;
  enabled: boolean;
  capacity: number;
  cardUrl: string;
  reread: boolean;
}
const draftOf = (detail: UpstreamAgentDetail): Draft => ({
  name: detail.name,
  endpoint: detail.endpoint,
  auth: authValues(detail.authType, detail.authConfig),
  credential: '',
  clear: false,
  enabled: detail.enabled,
  capacity: detail.capacity,
  cardUrl: detail.cardUrl ?? defaultCard(detail.endpoint),
  reread: false,
});
interface SectionProps {
  draft: Draft;
  set: (change: Partial<Draft>) => void;
}

function CredentialField({ draft, set, configured }: SectionProps & { configured: boolean }) {
  return (
    <div className="field-group">
      <Labelled title="上游憑證" help={configured ? '已設定。留白會沿用目前的憑證。' : '尚未設定。'}>
        <input type="password" autoComplete="new-password" disabled={draft.clear} value={draft.credential} onChange={(e) => set({ credential: e.target.value })} />
      </Labelled>
      {configured && (
        <label className="check minor">
          <input type="checkbox" checked={draft.clear} onChange={(e) => set({ clear: e.target.checked })} />
          刪除已儲存的憑證
        </label>
      )}
    </div>
  );
}

function DirectSection({
  draft,
  set,
  configured,
  moved,
  client,
  path,
  onProbe,
}: SectionProps & { configured: boolean; moved: boolean; client: Client; path: AgentPath; onProbe: (result: ProbeUpstreamAgentResponse) => void }) {
  return (
    <>
      <Labelled title="A2A 端點網址" required help={moved ? '儲存後，用戶端要等新網址通過覆核才能再呼叫這個 Agent。' : undefined}>
        <input type="url" required value={draft.endpoint} placeholder="https://agent.example/a2a" onChange={(e) => set({ endpoint: e.target.value })} />
      </Labelled>
      <AuthFields value={draft.auth} onChange={(auth) => set({ auth })} />
      {draft.auth.authType !== 'none' && <CredentialField {...{ draft, set, configured }} />}
      <CardProbe {...{ client, path }} auth={draft.auth} credential={draft.credential} cardUrl={draft.cardUrl} onCardUrl={(cardUrl) => set({ cardUrl, reread: !!cardUrl.trim() })} onResult={onProbe} />
      <label className="check">
        <input type="checkbox" disabled={!draft.cardUrl.trim()} checked={draft.reread} onChange={(e) => set({ reread: e.target.checked })} />
        <span>
          儲存時重新讀取 Agent Card
          <small>讀到的內容會存成新版本，通過覆核後才提供給用戶端。{draft.auth.authType !== 'none' && 'Card 需要認證時，請重新輸入上游憑證。'}</small>
        </span>
      </label>
    </>
  );
}

interface TabProps {
  client: Client;
  path: AgentPath;
  detail: UpstreamAgentDetail;
  onSaved: (detail: UpstreamAgentDetail) => void;
  onDirty: (dirty: boolean) => void;
}

function useSettings({ client, path, detail, onSaved, onDirty }: TabProps) {
  const [draft, setDraft] = useState(() => draftOf(detail));
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState('');
  const set = (change: Partial<Draft>) => setDraft((now) => ({ ...now, ...change }));
  function mark(value: boolean) {
    setDirty(value);
    onDirty(value);
  }
  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    const { name, endpoint, auth, capacity, enabled, clear, credential, cardUrl, reread } = draft;
    const body = {
      name: name.trim(),
      endpoint: endpoint.trim(),
      cardUrl: reread ? cardUrl.trim() : undefined,
      authType: auth.authType,
      authConfig: authConfig(auth),
      capacity,
      enabled,
      expectedRevision: detail.revision,
      credential: clear ? null : credential.trim() || undefined,
    };
    try {
      const updated = await client.call('updateUpstreamAgent', { path: { ...path, agentId: detail.id }, body });
      set({ credential: '', clear: false, reread: false });
      mark(false);
      toast(`已儲存設定，目前是第 ${updated.revision} 版`);
      onSaved(updated);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return { draft, set, mark, busy, dirty, error, save };
}

export function AgentSettingsTab(props: TabProps) {
  const { client, path, detail } = props;
  const { draft, set, mark, busy, dirty, error, save } = useSettings(props);
  function applyProbe({ valid, endpoint }: ProbeUpstreamAgentResponse) {
    if (!valid || !endpoint || endpoint === draft.endpoint) return;
    set({ endpoint });
    mark(true);
  }
  return (
    <form className="settings" onSubmit={save} onInput={() => mark(true)}>
      <Labelled title="顯示名稱" required>
        <input required value={draft.name} onChange={(e) => set({ name: e.target.value })} />
      </Labelled>
      <Labelled title="同時執行上限" required>
        <input type="number" min={1} required value={draft.capacity} onChange={(e) => set({ capacity: e.target.valueAsNumber || 1 })} />
      </Labelled>
      <label className="check">
        <input type="checkbox" checked={draft.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
        <span>
          接受派工
          <small>關閉後不再分派新任務，發布狀態不變。</small>
        </span>
      </label>
      {detail.connectionMode === 'direct' && (
        <DirectSection
          {...{ draft, set, client, path }}
          configured={detail.credentialConfigured}
          moved={detail.published && draft.endpoint.trim() !== detail.endpoint}
          onProbe={applyProbe}
        />
      )}
      {error && <ErrorNotice error={error} />}
      <button className="primary" disabled={busy || !dirty}>
        {busy ? '儲存中…' : '儲存設定'}
      </button>
    </form>
  );
}
