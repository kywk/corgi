import { useState } from 'react';
import type { Client } from '../api';
import { ErrorNotice, toast } from '../components/feedback';
import { Labelled } from '../form-controls';
import { AuthFields, authConfig, authValues, type AgentPath, type AuthValues } from './auth-fields';
import { CardProbe } from './CardProbe';
import type { ProbeUpstreamAgentResponse, UpstreamAgentDetail } from './helpers';
import { scope } from '../i18n';

const t = scope('upstream');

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
      <Labelled title={t('upstreamCredential')} help={configured ? t('credential.keep') : t('credential.notSet')}>
        <input type="password" autoComplete="new-password" disabled={draft.clear} value={draft.credential} onChange={(e) => set({ credential: e.target.value })} />
      </Labelled>
      {configured && (
        <label className="check minor">
          <input type="checkbox" checked={draft.clear} onChange={(e) => set({ clear: e.target.checked })} />
          {t('credential.delete')}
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
      <Labelled title={t('endpoint')} required help={moved ? t('endpoint.moved') : undefined}>
        <input type="url" required value={draft.endpoint} placeholder="https://agent.example/a2a" onChange={(e) => set({ endpoint: e.target.value })} />
      </Labelled>
      <AuthFields value={draft.auth} onChange={(auth) => set({ auth })} />
      {draft.auth.authType !== 'none' && <CredentialField {...{ draft, set, configured }} />}
      <CardProbe {...{ client, path }} auth={draft.auth} credential={draft.credential} cardUrl={draft.cardUrl} onCardUrl={(cardUrl) => set({ cardUrl, reread: !!cardUrl.trim() })} onResult={onProbe} />
      <label className="check">
        <input type="checkbox" disabled={!draft.cardUrl.trim()} checked={draft.reread} onChange={(e) => set({ reread: e.target.checked })} />
        <span>
          {t('reread')}
          <small>{t('reread.help')}{draft.auth.authType !== 'none' && t('reread.auth')}</small>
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
  const [error, setError] = useState<unknown>();
  const set = (change: Partial<Draft>) => setDraft((now) => ({ ...now, ...change }));
  function mark(value: boolean) {
    setDirty(value);
    onDirty(value);
  }
  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(undefined);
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
      toast(t('settings.saved', { count: updated.revision }));
      onSaved(updated);
    } catch (err) {
      setError(err);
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
      <Labelled title={t('displayName')} required>
        <input required value={draft.name} onChange={(e) => set({ name: e.target.value })} />
      </Labelled>
      <Labelled title={t('maxConcurrency')} required>
        <input type="number" min={1} required value={draft.capacity} onChange={(e) => set({ capacity: e.target.valueAsNumber || 1 })} />
      </Labelled>
      <label className="check">
        <input type="checkbox" checked={draft.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
        <span>
          {t('dispatch')}
          <small>{t('dispatch.help')}</small>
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
      {error !== undefined && <ErrorNotice error={error} />}
      <button className="primary" disabled={busy || !dirty}>
        {busy ? t('saving') : t('settings.save')}
      </button>
    </form>
  );
}
