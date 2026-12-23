import test from 'node:test';
import assert from 'node:assert/strict';
import { renderToStaticMarkup } from 'react-dom/server';
import { createClient } from '../api';
import { AgentCredentialsTab } from './AgentCredentialsTab';
import { AgentMountsTab, moved } from './AgentMountsTab';
import { AgentRuntimeTab } from './AgentRuntimeTab';
import { CardBadge } from './CardCheck';
import { UpstreamAgentDetail } from './UpstreamAgentDetail';
import UpstreamAgentsPage from './UpstreamAgentsPage';
import { pages } from '../pages';
import { ResourcesContext, createResources } from '../resources';
import {
  buildA2AProxySnippet,
  buildMcpConfigSnippet,
  buildSkillSnippet,
  credentialState,
  type AgentMount,
  type UpstreamAgentDetail as DetailType,
} from './helpers';

test('helpers format credential states and corgi-bridge snippets', () => {
  const now = Date.parse('2026-12-21T06:00:00Z');
  assert.equal(
    credentialState({ credentialId: 'c1', createdAt: '2026-12-01T00:00:00Z', expiresAt: '2027-01-01T00:00:00Z', revokedAt: null }, now),
    'active',
  );
  assert.equal(
    credentialState({ credentialId: 'c2', createdAt: '2026-12-01T00:00:00Z', expiresAt: '2027-01-01T00:00:00Z', revokedAt: '2026-12-20T00:00:00Z' }, now),
    'revoked',
  );
  assert.equal(
    credentialState({ credentialId: 'c3', createdAt: '2026-12-01T00:00:00Z', expiresAt: '2026-12-20T00:00:00Z', revokedAt: null }, now),
    'expired',
  );

  const mcp = JSON.parse(
    buildMcpConfigSnippet({
      gatewayUrl: 'https://gw.example',
      role: 'manager',
      name: '工頭一號',
      token: 'corgi_agt_secret',
    }),
  );
  assert.equal(mcp.mcpServers.corgi.command, 'corgi-bridge');
  assert.deepEqual(mcp.mcpServers.corgi.args, [
    'mcp',
    '--gateway-url',
    'https://gw.example',
    '--role',
    'manager',
    '--name',
    '工頭一號',
  ]);
  assert.equal(mcp.mcpServers.corgi.env.CORGI_AGENT_TOKEN, 'corgi_agt_secret');

  const proxy = buildA2AProxySnippet({
    gatewayUrl: 'https://gw.example',
    role: 'worker',
    name: 'worker-1',
  });
  assert.match(proxy, /corgi-bridge a2a-proxy/);
  assert.match(proxy, /--target-url "http:\/\/127\.0\.0\.1:8080"/);

  const skill = buildSkillSnippet('manager');
  assert.match(skill, /skills\/corgi-agent\/SKILL\.md/);
  assert.match(skill, /corgi_delegate_task/);
});

const mount = (slug: string, change: Partial<AgentMount>): AgentMount => ({
  resourceId: `res_${slug}`,
  kind: 'skill',
  slug,
  name: slug,
  revision: 2,
  sha256: 'a'.repeat(64),
  latestRevision: 2,
  status: 'published',
  archived: false,
  lastAssignedAt: '2026-12-21T05:00:00Z',
  lastConfirmedAt: '2026-12-21T05:01:00Z',
  ...change,
});

const sampleAgent: DetailType = {
  id: 'agt_1',
  alias: 'foreman',
  name: 'Foreman',
  connectionMode: 'outbound',
  role: 'manager',
  status: 'online',
  capacity: 4,
  availableSlots: 3,
  modelProfile: 'claude-sonnet-4',
  lastSeenAt: '2026-12-21T05:59:00Z',
  enabled: true,
  published: true,
  publicationRevision: 1,
  publishableRevision: 2,
  revision: 2,
  endpoint: '',
  authType: 'none',
  authConfig: {},
  credentialConfigured: false,
  agentCard: {},
  runtimeMeta: { role: 'manager', skills: ['plan', 'review'], maxSlots: 4, availableSlots: 3 },
  resources: [
    mount('style', { kind: 'harness', latestRevision: 3 }),
    mount('summary', { status: 'revoked', lastConfirmedAt: null }),
  ],
};

test('upstream pages render from cached data without exposing stored credentials', async () => {
  const client = createClient(() => {});
  client.execute = async (id) => (id === 'getUpstreamAgent' ? sampleAgent : { items: [sampleAgent] });
  const resources = createResources(client);
  const path = { workspaceId: 'ws', projectId: 'prj' };
  await Promise.all([
    resources.entry('listUpstreamAgents', path).reload(),
    resources.entry('getUpstreamAgent', { ...path, agentId: 'agt_1' }).reload(),
  ]);
  const render = (node: React.ReactNode) =>
    renderToStaticMarkup(<ResourcesContext value={resources}>{node}</ResourcesContext>);

  const page = pages.find((item) => item.slug === 'agents')!;
  const list = render(<UpstreamAgentsPage page={page} client={client} scope={path} actor="me" />);
  assert.match(list, /新增上游 Agent/);
  assert.match(list, /Foreman/);
  assert.match(list, /3 \/ 4/);
  assert.match(list, /已發布，新版本待核准/);

  const detail = render(
    <UpstreamAgentDetail client={client} path={path} agentId="agt_1" onClose={() => {}} onRequestReview={() => {}} />,
  );
  assert.match(detail, /掛載了已撤銷的版本/);
  for (const tab of ['執行狀態', '技能與 Harness', '設定', '憑證與接入']) assert.ok(detail.includes(tab), tab);
  assert.match(detail, /agents\/foreman\/\.well-known\/agent-card\.json/);

  const credentials = render(
    <AgentCredentialsTab client={client} path={path} agent={sampleAgent} onFresh={() => {}} />,
  );
  assert.match(credentials, /核發新憑證/);
  for (const way of [/corgi-bridge mcp/, /corgi-bridge a2a-proxy/, /SKILL\.md/]) assert.match(credentials, way);
  assert.match(credentials, /&lt;|YOUR|corgi_agt/);
});

test('a changed Agent Card is reported with the fields that differ', () => {
  const direct: DetailType = {
    ...sampleAgent,
    connectionMode: 'direct',
    cardUrl: 'https://agent.example/card',
    cardCheck: { status: 'drifted', revision: 1, checkedAt: '2026-12-21T05:59:00Z', changes: ['skills', 'url'], error: 'unreachable' },
  };
  const drifted = renderToStaticMarkup(<AgentRuntimeTab detail={direct} />);
  assert.match(drifted, /與核准的第 1 版不同/);
  assert.match(drifted, /skills、url/);
  assert.match(drifted, /連不上上游/);
  assert.match(renderToStaticMarkup(<CardBadge agent={direct} />), /Card 與核准版本不同/);

  const failed: DetailType = { ...direct, cardCheck: { ...direct.cardCheck!, status: 'failed', changes: [] } };
  assert.equal(renderToStaticMarkup(<CardBadge agent={failed} />), '');
  assert.match(renderToStaticMarkup(<AgentRuntimeTab detail={{ ...direct, cardCheck: undefined }} />), /尚未比對/);
  assert.doesNotMatch(renderToStaticMarkup(<AgentRuntimeTab detail={sampleAgent} />), /尚未比對/);
});

test('mounts are listed in the order they are sent, with their load status', () => {
  const client = createClient(() => {});
  const html = renderToStaticMarkup(
    <ResourcesContext value={createResources(client)}>
      <AgentMountsTab client={client} path={{ workspaceId: 'ws', projectId: 'prj' }} detail={sampleAgent} onSaved={() => {}} onDirty={() => {}} />
    </ResourcesContext>,
  );
  assert.ok(html.indexOf('style的版本') < html.indexOf('summary的版本'));
  assert.match(html, /已撤銷/);
  assert.match(html, /最近確認載入/);
  assert.match(html, /<option value="2" selected="">第 2 版（最新）/);
  assert.match(html, /<button type="button" class="primary" disabled="">儲存掛載/);
  assert.deepEqual(moved(['a', 'b', 'c'], 2, 0), ['c', 'a', 'b']);
  assert.deepEqual(moved(['a', 'b', 'c'], 0, 1), ['b', 'a', 'c']);
});
