import { useState } from 'react';
import { message, type Client } from '../api';
import { ErrorNotice } from '../components/feedback';
import { FormFooter } from '../components/FormFooter';
import { Modal } from '../components/Modal';
import { Labelled } from '../form-controls';
import { leaveAfter, useLeaveGuard } from '../unsaved-changes';
import { AuthFields, authConfig, authValues, type AgentPath, type AuthValues } from './auth-fields';
import { CardProbe } from './CardProbe';
import type { ProbeUpstreamAgentResponse, UpstreamAgentDetail, UpstreamAgentRole, UpstreamConnectionMode } from './helpers';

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
  { id: 'direct', title: '直連', help: 'Gateway 主動連到 Agent 的 A2A 網址。' },
  { id: 'outbound', title: '外連', help: 'Agent 用憑證連回 Gateway，適合在內網或個人電腦執行。' },
];
function ModePicker({ draft, set }: SectionProps) {
  return (
    <fieldset className="plain">
      <legend>連線方式</legend>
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
        <Labelled title="上游憑證" required>
          <input type="password" required autoComplete="new-password" value={draft.credential} onChange={(e) => set({ credential: e.target.value })} />
        </Labelled>
      )}
      <CardProbe {...{ client, path }} auth={draft.auth} credential={draft.credential} cardUrl={draft.cardUrl} onCardUrl={(cardUrl) => set({ cardUrl })} onResult={fill} />
      <Labelled title="A2A 端點網址" required={needsEndpoint} help="有填 Agent Card 網址時可以留白。">
        <input type="url" required={needsEndpoint} value={draft.endpoint} placeholder="https://agent.example/a2a" onChange={(e) => set({ endpoint: e.target.value })} />
      </Labelled>
    </>
  );
}

function IdentitySection({ draft, set }: SectionProps) {
  return (
    <>
      <Labelled title="顯示名稱" required>
        <input required value={draft.name} placeholder="文件摘要專員" onChange={(e) => set({ name: e.target.value })} />
      </Labelled>
      <Labelled title="發布別名" required help="用戶端呼叫時使用的名稱，建立後不能更改。">
        <input required value={draft.alias} placeholder="summary-worker" autoCapitalize="none" spellCheck={false} onChange={(e) => set({ alias: e.target.value })} />
      </Labelled>
      <Labelled title="角色" required help="工頭可以把任務分派給工班。">
        <select value={draft.role} onChange={(e) => set({ role: e.target.value as UpstreamAgentRole })}>
          <option value="worker">工班</option>
          <option value="manager">工頭</option>
        </select>
      </Labelled>
      <Labelled title="同時執行上限" required>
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
  const [error, setError] = useState('');
  const guard = useLeaveGuard(busy, onClose);
  const section: SectionProps = { draft, set: (change) => setDraft((now) => ({ ...now, ...(typeof change === 'function' ? change(now) : change) })) };

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const created = await client.call('createUpstreamAgent', { path, body: requestBody(draft) });
      leaveAfter(() => guard.setDirty(false), () => onCreated(created));
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }

  return (
    <Modal title="新增上游 Agent" onDismiss={guard.dismiss}>
      <form onSubmit={submit} onInput={() => guard.setDirty(true)}>
        <div className="modal-body">
          <ModePicker {...section} />
          {draft.mode === 'direct' && <DirectSection {...section} client={client} path={path} />}
          <IdentitySection {...section} />
          {error && <ErrorNotice error={error} />}
        </div>
        <FormFooter guard={guard} busy={busy} submit="新增上游 Agent" busyText="新增中…" onLeave={onClose} />
      </form>
    </Modal>
  );
}
