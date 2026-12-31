import { useState } from 'react';
import type { Client } from '../api';
import { Time } from '../cells';
import { DataTable, type Column } from '../components/DataTable';
import { Badge, Confirm, CopyButton, CopyLine, ErrorNotice, SkeletonRows, toast } from '../components/feedback';
import { Switch } from '../components/Switch';
import { useGatewayUrl } from '../deployment';
import { Labelled } from '../form-controls';
import { millisecondsPerDay } from '../keys/key-lifecycle';
import { useResource, useResources } from '../resources';
import type { AgentPath } from './auth-fields';
import {
  buildA2AProxySnippet,
  buildMcpConfigSnippet,
  buildSkillSnippet,
  credentialState,
  type IssuedUpstreamAgentCredential,
  type UpstreamAgentCredential,
  type UpstreamAgentDetail,
} from './helpers';
import { scope } from '../i18n';

const t = scope('upstream');

type Snippet = 'mcp' | 'proxy' | 'skill';
const snippets: { id: Snippet; title: string }[] = [
  { id: 'mcp', title: 'corgi-bridge mcp' },
  { id: 'proxy', title: 'corgi-bridge a2a-proxy' },
  { id: 'skill', title: 'SKILL.md' },
];
const columns: Column<UpstreamAgentCredential>[] = [
  { key: 'id', get label() { return t('credential'); }, render: (item) => <code>{item.credentialId}</code> },
  { key: 'state', get label() { return t('status'); }, render: (item) => <Badge value={credentialState(item)} /> },
  { key: 'created', get label() { return t('created'); }, render: (item) => <Time value={item.createdAt} /> },
  { key: 'expires', get label() { return t('expires'); }, render: (item) => <Time value={item.expiresAt} /> },
];

function Setup({ agent, token }: { agent: UpstreamAgentDetail; token?: string }) {
  const [kind, setKind] = useState<Snippet>('mcp');
  const options = { gatewayUrl: useGatewayUrl(), role: agent.role, name: agent.name, token };
  const text = { mcp: buildMcpConfigSnippet, proxy: buildA2AProxySnippet, skill: () => buildSkillSnippet(agent.role) }[kind](options);
  return (
    <section>
      <h3>{t('setup')}</h3>
      <Switch label={t('setup.method')} options={snippets} value={kind} onChange={setKind} />
      <div className="snippet">
        <CopyButton text={text} label={t('setup.copy')} />
        <pre>{text}</pre>
      </div>
    </section>
  );
}

function FreshCredential({ token, onStored }: { token: string; onStored: () => void }) {
  return (
    <section className="fresh">
      <h3>{t('fresh')}</h3>
      <p>{t('fresh.help')}</p>
      <CopyLine label={t('credential')} value={token} />
      <button type="button" onClick={onStored}>
        {t('fresh.hide')}
      </button>
    </section>
  );
}

function IssueForm({ disabled, onIssue }: { disabled: boolean; onIssue: (expiresAt: string) => Promise<void> }) {
  const [days, setDays] = useState('365');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<unknown>();
  async function issue() {
    setBusy(true);
    setFailure(undefined);
    try {
      await onIssue(new Date(Date.now() + Number(days) * millisecondsPerDay).toISOString());
    } catch (err) {
      setFailure(err);
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <div className="issue">
        <Labelled title={t('validFor')} required>
          <select value={days} onChange={(e) => setDays(e.target.value)}>
            <option value="30">{t('days30')}</option>
            <option value="90">{t('days90')}</option>
            <option value="365">{t('days365')}</option>
          </select>
        </Labelled>
        <button type="button" className="primary" disabled={busy || disabled} onClick={issue}>
          {busy ? t('issuing') : t('issue')}
        </button>
      </div>
      {failure !== undefined && <ErrorNotice error={failure} />}
    </>
  );
}

type Change = { kind: 'rotate' | 'revoke'; id: string };
const changeTitles = t.group('change.');

function CredentialList({ items, onChange }: { items: UpstreamAgentCredential[]; onChange: (change: Change) => void }) {
  if (!items.length) return <p className="faint">{t('credentials.empty')}</p>;
  const menu = ({ credentialId: id }: UpstreamAgentCredential) => [
    { label: t('rotate'), onSelect: () => onChange({ kind: 'rotate', id }) },
    { label: t('revoke'), danger: true, onSelect: () => onChange({ kind: 'revoke', id }) },
  ];
  return (
    <DataTable
      caption={t('credentials')}
      columns={columns}
      rows={items}
      rowKey={(item) => item.credentialId}
      rowName={(item) => item.credentialId}
      menu={(item) => (credentialState(item) === 'active' ? menu(item) : [])}
    />
  );
}

export function AgentCredentialsTab({
  client,
  path,
  agent,
  onFresh,
}: {
  client: Client;
  path: AgentPath;
  agent: UpstreamAgentDetail;
  /** 有明文憑證尚未保存時通知外層，避免誤關。 */
  onFresh: (fresh: boolean) => void;
}) {
  const resources = useResources();
  const agentPath = { ...path, agentId: agent.id };
  const { data, error, loading, reload } = useResource<{ items: UpstreamAgentCredential[] }>('listUpstreamAgentCredentials', agentPath);
  const [issued, setIssued] = useState<IssuedUpstreamAgentCredential>();
  const [change, setChange] = useState<Change>();

  function show(result?: IssuedUpstreamAgentCredential) {
    setIssued(result);
    onFresh(!!result);
  }
  async function issue(expiresAt: string) {
    show(await client.call('issueUpstreamAgentCredential', { path: agentPath, body: { expiresAt } }));
    resources.invalidate();
  }
  async function apply({ kind, id }: Change) {
    const target = { ...agentPath, credentialId: id };
    if (kind === 'rotate') show(await client.call('rotateUpstreamAgentCredential', { path: target, body: {} }));
    else {
      await client.call('revokeUpstreamAgentCredential', { path: target });
      toast(t('credentials.revoked'));
    }
    resources.invalidate();
  }

  return (
    <div className="credentials">
      {issued && <FreshCredential token={issued.token} onStored={() => show()} />}
      <IssueForm disabled={!!issued} onIssue={issue} />
      {error !== undefined && <ErrorNotice error={error} retry={reload} />}
      {loading && <SkeletonRows rows={3} />}
      {data && <CredentialList items={data.items} onChange={setChange} />}
      <Setup agent={agent} token={issued?.token} />
      {change && (
        <Confirm title={changeTitles[change.kind]} action={changeTitles[change.kind]} onConfirm={() => apply(change)} onClose={() => setChange(undefined)}>
          <p>
            {t.rich('change.help', { name: agent.name, id: <code>{change.id}</code> })}
          </p>
        </Confirm>
      )}
    </div>
  );
}
