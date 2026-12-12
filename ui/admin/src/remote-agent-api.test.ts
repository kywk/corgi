import assert from 'node:assert/strict';
import test from 'node:test';
import { contractTemplate, remoteAPI, reviewProblem, type RemoteAgent } from './remote-agent-api';

const agent: RemoteAgent = {
  id: 'summary', kind: 'remote', capability: 'summary', name: '摘要', enabled: true, revision: 8,
  remote: {
    card_url: 'https://service.example.invalid/card', connection_mode: 'direct', cost_policy_id: 'fixed',
    timeout_seconds: 60, credential_configured: false, health: 'healthy', sync_status: 'succeeded',
    incompatible: true, last_success_at: null, discovered_revision: 5, approved_revision: 2, approved_by: 'reviewer',
    candidate: { endpoint: 'https://service.example.invalid/a2a', protocol_version: '1.0', digest: 'a'.repeat(64),
      diff: { changes: ['capabilities'], submitted_by: 'operator' }, card: { capabilities: { streaming: false } } },
  },
};

test('核准契約受名片串流能力、逾時與公司能力限制', () => {
  const template = contractTemplate(agent);
  assert.equal(reviewProblem(template, agent), '');
  const contract = JSON.parse(template);
  assert.match(reviewProblem(JSON.stringify({ ...contract, timeout_seconds: 61 }), agent), /逾時/);
  assert.match(reviewProblem(JSON.stringify({ ...contract, semantics: { capability: 'other' } }), agent), /能力/);
  contract.capabilities.streaming = true;
  assert.match(reviewProblem(JSON.stringify(contract), agent), /串流/);
});

test('覆核、撤權與分配分別固定候選摘要、授權版號與遠端核准版，分配不含受管設定', async () => {
  const calls: unknown[] = [];
  const api = remoteAPI(async <T>(path: string, options?: RequestInit) => {
    calls.push([options?.method ?? 'GET', path, options?.body && JSON.parse(String(options.body))]);
    return {} as T;
  });
  const contract = JSON.parse(contractTemplate(agent));
  await api.approve(agent, '核對名片', contract);
  await api.readGrant('team', agent.id);
  await api.grant('team', agent.id, false, 3, '結案');
  await api.assign({ workspace_id: 'team', project_id: 'notes' }, agent.id, 2);
  assert.deepEqual(calls, [
    ['POST', '/company-agents/summary/approve', { expected_revision: 5, digest: 'a'.repeat(64), reason: '核對名片', contract }],
    ['GET', '/workspaces/team/agent-grants/summary', undefined],
    ['PUT', '/workspaces/team/agent-grants/summary', { enabled: false, expected_revision: 3, reason: '結案' }],
    ['PUT', '/workspaces/team/projects/notes/agents/summary', { remote_revision: 2 }],
  ]);
});
