import { useState } from 'react';
import type { Client } from '../api';
import { ErrorNotice } from '../components/feedback';
import { FormFooter } from '../components/FormFooter';
import { Modal } from '../components/Modal';
import { Labelled } from '../form-controls';
import { leaveAfter, useLeaveGuard } from '../unsaved-changes';
import { AuthFields, authConfig, authValues, type AgentPath, type AuthValues } from './auth-fields';
import { CardProbe } from './CardProbe';
import type { ProbeUpstreamAgentResponse, UpstreamAgentDetail, UpstreamAgentRole, UpstreamConnectionMode } from './helpers';
import { scope } from '../i18n';

const t = scope('upstream');

interface Draft {
  mode: UpstreamConnectionMode;
  role: UpstreamAgentRole;
  alias: string;
  name: string;
  cardUrl: string;
  endpoint: string;
  auth: AuthValues;
  credential: string;
  capacity: number;
}
const emptyDraft = (): Draft => ({
  mode: 'direct',
  role: 'worker',
  alias: '',
  name: '',
  cardUrl: '',
  endpoint: '',
  auth: authValues(),
  credential: '',
  capacity: 1,
});
interface SectionProps {
  draft: Draft;
  set: (change: Partial<Draft> | ((now: Draft) => Partial<Draft>)) => void;
}

function requestBody({ mode, role, alias, name, cardUrl, endpoint, auth, credential, capacity }: Draft) {
  const base = { alias: alias.trim(), name: name.trim(), connectionMode: mode, role, capacity, enabled: true };
  if (mode === 'outbound') return { ...base, authType: 'none' as const };
  return {
    ...base,
    endpoint: endpoint.trim() || undefined,
    cardUrl: cardUrl.trim() || undefined,
    authType: auth.authType,
    authConfig: authConfig(auth),
    credential: credential.trim() || undefined,
  };
}

const modes: { id: UpstreamConnectionMode; title: string; help: string }[] = [
  { id: 'direct', get title() { return t('direct'); }, get help() { return t('direct.help'); } },
  { id: 'outbound', get title() { return t('outbound'); }, get help() { return t('outbound.help'); } },
];
function ModePicker({ draft, set }: SectionProps) {
  return (
    <fieldset className="plain">
      <legend>{t('connection')}</legend>
      {modes.map(({ id, title, help }) => (
        <label key={id} className="check">
          <input type="radio" name="mode" checked={draft.mode === id} onChange={() => set({ mode: id })} />
          <span>
            {title}
            <small>{help}</small>
          </span>
        </label>
      ))}
    </fieldset>
  );
}

function DirectSection({ draft, set, client, path }: SectionProps & { client: Client; path: AgentPath }) {
  const needsEndpoint = !draft.cardUrl.trim();
  // 只補還沒填的欄位，不覆蓋使用者輸入的內容。
  function fill({ valid, endpoint, agentCard }: ProbeUpstreamAgentResponse) {
    if (!valid) return;
    const cardName = agentCard?.name;
    set((now) => ({ endpoint: now.endpoint || endpoint, name: now.name || (typeof cardName === 'string' ? cardName : '') }));
  }
  return (
    <>
      <AuthFields value={draft.auth} onChange={(auth) => set({ auth })} />
      {draft.auth.authType !== 'none' && (
        <Labelled title={t('upstreamCredential')} required>
          <input type="password" required autoComplete="new-password" value={draft.credential} onChange={(e) => set({ credential: e.target.value })} />
        </Labelled>
      )}
      <CardProbe {...{ client, path }} auth={draft.auth} credential={draft.credential} cardUrl={draft.cardUrl} onCardUrl={(cardUrl) => set({ cardUrl })} onResult={fill} />
      <Labelled title={t('endpoint')} required={needsEndpoint} help={t('endpoint.optional')}>
        <input type="url" required={needsEndpoint} value={draft.endpoint} placeholder="https://agent.example/a2a" onChange={(e) => set({ endpoint: e.target.value })} />
      </Labelled>
    </>
  );
}

function IdentitySection({ draft, set }: SectionProps) {
  return (
    <>
      <Labelled title={t('displayName')} required>
        <input required value={draft.name} placeholder={t('displayName.example')} onChange={(e) => set({ name: e.target.value })} />
      </Labelled>
      <Labelled title={t('publishedAlias')} required help={t('alias.help')}>
        <input required value={draft.alias} placeholder="summary-worker" autoCapitalize="none" spellCheck={false} onChange={(e) => set({ alias: e.target.value })} />
      </Labelled>
      <Labelled title={t('role')} required help={t('role.help')}>
        <select value={draft.role} onChange={(e) => set({ role: e.target.value as UpstreamAgentRole })}>
          <option value="worker">{t('worker')}</option>
          <option value="manager">{t('manager')}</option>
        </select>
      </Labelled>
      <Labelled title={t('maxConcurrency')} required>
        <input type="number" min={1} required value={draft.capacity} onChange={(e) => set({ capacity: e.target.valueAsNumber || 1 })} />
      </Labelled>
    </>
  );
}

export function CreateUpstreamModal({
  client,
  path,
  onClose,
  onCreated,
}: {
  client: Client;
  path: AgentPath;
  onClose: () => void;
  onCreated: (created: UpstreamAgentDetail) => void;
}) {
  const [draft, setDraft] = useState(emptyDraft);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const guard = useLeaveGuard(busy, onClose);
  const section: SectionProps = { draft, set: (change) => setDraft((now) => ({ ...now, ...(typeof change === 'function' ? change(now) : change) })) };

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const created = await client.call('createUpstreamAgent', { path, body: requestBody(draft) });
      leaveAfter(() => guard.setDirty(false), () => onCreated(created));
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  }

  return (
    <Modal title={t('create')} onDismiss={guard.dismiss}>
      <form onSubmit={submit} onInput={() => guard.setDirty(true)}>
        <div className="modal-body">
          <ModePicker {...section} />
          {draft.mode === 'direct' && <DirectSection {...section} client={client} path={path} />}
          <IdentitySection {...section} />
          {error !== undefined && <ErrorNotice error={error} />}
        </div>
        <FormFooter guard={guard} busy={busy} submit={t('create')} busyText={t('creating')} onLeave={onClose} />
      </form>
    </Modal>
  );
}
