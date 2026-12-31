import { useState } from 'react';
import type { Client } from '../api';
import { Time } from '../cells';
import { DataTable, type Column } from '../components/DataTable';
import { Badge, Confirm, CopyButton, CopyLine, ErrorNotice, SkeletonRows, toast } from '../components/feedback';
import { Tabs } from '../components/Tabs';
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

type Snippet = 'mcp' | 'proxy' | 'skill';
const snippetTabs: { id: Snippet; title: string }[] = [
  { id: 'mcp', title: 'corgi-bridge mcp' },
  { id: 'proxy', title: 'corgi-bridge a2a-proxy' },
  { id: 'skill', title: 'SKILL.md' },
];
const columns: Column<UpstreamAgentCredential>[] = [
  { key: 'id', label: '憑證', render: (item) => <code>{item.credentialId}</code> },
  { key: 'state', label: '狀態', render: (item) => <Badge value={credentialState(item)} /> },
  { key: 'created', label: '建立時間', render: (item) => <Time value={item.createdAt} /> },
  { key: 'expires', label: '到期時間', render: (item) => <Time value={item.expiresAt} /> },
];

function Setup({ agent, token }: { agent: UpstreamAgentDetail; token?: string }) {
  const [kind, setKind] = useState<Snippet>('mcp');
  const options = { gatewayUrl: useGatewayUrl(), role: agent.role, name: agent.name, token };
  const text = { mcp: buildMcpConfigSnippet, proxy: buildA2AProxySnippet, skill: () => buildSkillSnippet(agent.role) }[kind](options);
  return (
    <section>
      <h3>接入設定</h3>
      <Tabs variant="switch" label="接入方式" tabs={snippetTabs} value={kind} onChange={setKind}>
        <div className="snippet">
          <CopyButton text={text} label="複製設定" />
          <pre>{text}</pre>
        </div>
      </Tabs>
    </section>
  );
}

function FreshCredential({ token, onStored }: { token: string; onStored: () => void }) {
  return (
    <section className="fresh">
      <h3>新的 Agent 憑證</h3>
      <p>請現在複製並存放到機密管理工具，關閉後無法再次查看。下方接入設定已填入這組憑證。</p>
      <CopyLine label="憑證" value={token} />
      <button type="button" onClick={onStored}>
        我已保存，隱藏憑證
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
        <Labelled title="有效期限" required>
          <select value={days} onChange={(e) => setDays(e.target.value)}>
            <option value="30">30 天</option>
            <option value="90">90 天</option>
            <option value="365">365 天</option>
          </select>
        </Labelled>
        <button type="button" className="primary" disabled={busy || disabled} onClick={issue}>
          {busy ? '核發中…' : '核發新憑證'}
        </button>
      </div>
      {failure !== undefined && <ErrorNotice error={failure} />}
    </>
  );
}

type Change = { kind: 'rotate' | 'revoke'; id: string };
const changeTitles = { rotate: '輪替憑證', revoke: '撤銷憑證' };

function CredentialList({ items, onChange }: { items: UpstreamAgentCredential[]; onChange: (change: Change) => void }) {
  if (!items.length) return <p className="faint">還沒有憑證。核發後，Agent 就能連回 Gateway。</p>;
  const menu = ({ credentialId: id }: UpstreamAgentCredential) => [
    { label: '輪替', onSelect: () => onChange({ kind: 'rotate', id }) },
    { label: '撤銷', danger: true, onSelect: () => onChange({ kind: 'revoke', id }) },
  ];
  return (
    <DataTable
      caption="Agent 憑證"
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
      toast('已撤銷憑證');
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
            「{agent.name}」使用的憑證 <code>{change.id}</code> 會失效，需要改用新憑證才能重新連線。
          </p>
        </Confirm>
      )}
    </div>
  );
}
