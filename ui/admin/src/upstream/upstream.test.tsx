import test from 'node:test';
import assert from 'node:assert/strict';
import { renderToStaticMarkup } from 'react-dom/server';
import { createClient } from '../api';
import { AgentCredentialsTab } from './AgentCredentialsTab';
import { UpstreamAgentDetail } from './UpstreamAgentDetail';
import { UpstreamAgentsPage } from './UpstreamAgentsPage';
import {
  buildA2AProxySnippet,
  buildMcpConfigSnippet,
  buildSkillSnippet,
  credentialState,
  formatFreshness,
  type UpstreamAgentDetail as DetailType,
} from './helpers';

test('helpers format heartbeat freshness, credential states and corgi-bridge snippets', () => {
  const now = Date.parse('2026-12-21T06:00:00Z');
  assert.equal(formatFreshness(null, now), '尚無心跳');
  assert.equal(formatFreshness('2026-12-21T05:59:45Z', now), '剛剛（15 秒前）');
  assert.equal(formatFreshness('2026-12-21T05:55:00Z', now), '5 分鐘前');
  assert.equal(formatFreshness('2026-12-21T04:00:00Z', now), '2 小時前');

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

test('UpstreamAgentsPage, UpstreamAgentDetail, and AgentCredentialsTab render cleanly', () => {
  const client = createClient(() => {});
  const pageHtml = renderToStaticMarkup(
    <UpstreamAgentsPage client={client} workspaceId="ws" projectId="prj" onRequestReview={() => {}} />,
  );
  assert.match(pageHtml, /上游 Agent/);
  assert.match(pageHtml, /新增上游 Agent/);

  const detailHtml = renderToStaticMarkup(
    <UpstreamAgentDetail
      client={client}
      workspaceId="ws"
      projectId="prj"
      agentId="agt_1"
      onClose={() => {}}
      onUpdated={() => {}}
      onRequestReview={() => {}}
    />,
  );
  assert.match(detailHtml, /基本設定與探測/);
  assert.match(detailHtml, /即時工班與槽位/);
  assert.match(detailHtml, /憑證管理/);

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
    revision: 2,
    endpoint: '',
    authType: 'none',
    authConfig: {},
    credentialConfigured: false,
    agentCard: {},
    runtimeMeta: { role: 'manager', skills: ['plan', 'review'], maxSlots: 4, availableSlots: 3 },
  };
  const credHtml = renderToStaticMarkup(
    <AgentCredentialsTab client={client} workspaceId="ws" projectId="prj" agent={sampleAgent} />,
  );
  assert.match(credHtml, /核發新憑證/);
  assert.match(credHtml, /corgi-bridge mcp/);
  assert.match(credHtml, /corgi-bridge a2a-proxy/);
  assert.match(credHtml, /SKILL\.md/);
});
