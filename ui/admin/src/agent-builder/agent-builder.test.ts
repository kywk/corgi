import assert from 'node:assert/strict';
import test from 'node:test';
import type { WorkspaceAgentAssignment } from '../api';
import type { EffectiveResource } from '../agent-resource-policy/api';
import type { PublicationSettings } from '../workbench/workbench-api';
import { availableAssignments, matchesPin, normalizeSettings, platformResources, publicationIssue, restriction } from './agent-builder';

const scope = { workspace_id: 'w', project_id: 'p' };
const model = { provider_id: 'source', model_id: 'summary' };
const item: WorkspaceAgentAssignment = {
  ...scope, ...model, agent_id: 'a', revision: 3, allow_project_customization: false,
  customization: { domain_instructions: '', skills: [] },
  agent: { ...model, id: 'a', name: '摘要', revision: 2, enabled: true, capability: 'chat', model_route: 'gateway',
    model_requests: '1', tools: [], harness: '', skills: [], pricing: { kind: 'free', amount_minor: '0', currency: 'USD' } },
};
const pin = { company_revision: 2, assignment_revision: 3 };
const policy: EffectiveResource = { resource_id: 's', kind: 'skill', name: '摘要格式', state: 'optional',
  effective_state: 'conditional', agent_ids: ['a'], capabilities: ['chat'], resource_revision: 4, allowed_actions: [] };

test('綁定限同 Workspace、同 Project、模型配對與兩個已發布版本', () => {
  const assignments = [item, { ...item, project_id: 'other' }, { ...item, workspace_id: 'other' },
    { ...item, revision: 0 }, { ...item, agent: { ...item.agent, enabled: false } },
    { ...item, agent: { ...item.agent, model_id: 'other' } }];
  assert.deepEqual(availableAssignments(scope, assignments, [model]), [item]);
  assert.deepEqual(availableAssignments(scope, assignments, [{ ...model, provider_id: 'other' }]), []);
  assert(matchesPin(pin, item));
  assert(!matchesPin(pin, { ...item, revision: 4 }));
  assert(!matchesPin(pin, { ...item, agent: { ...item.agent, revision: 4 } }));
});

test('平台政策逐頁讀取，拒絕跨專案的清單', async () => {
  const pages = [{ ...scope, resources: [policy], next_cursor: 'next' }, { ...scope, resources: [] }];
  const signal = new AbortController().signal;
  const read = async <T>(path: string) => {
    if (pages.length === 1) assert.match(path, /cursor=next/);
    return pages.shift() as T;
  };
  assert.deepEqual(await platformResources(read, scope, signal), [policy]);
  await assert.rejects(platformResources(async <T>() => ({ project_id: 'other', resources: [policy] }) as T, scope, signal));
});

test('封鎖、整案停用、強制套用及不符合成員範圍時不能手動掛載', () => {
  assert.equal(restriction(policy, [item]), undefined);
  assert(restriction({ ...policy, effective_state: 'blocked' }, [item]));
  assert(restriction({ ...policy, selection: 'off' }, [item]));
  assert(restriction({ ...policy, state: 'required' }, [item]));
  assert(restriction(policy, [item, { ...item, agent_id: 'b' }]));
  assert(restriction({ ...policy, capabilities: ['other'] }, [item]));
});

test('Group 修改後重驗固定版本、資源識別與成員，保留策略與次序', () => {
  const mount = { ref: { resource_id: 's', revision: 4 } };
  const group = { strategy: 'round_robin' as const, disabled: true, agent_ids: ['a'], resources: { skills: [mount] } };
  const draft: PublicationSettings = { agents: { a: pin }, direct_agent_ids: [], groups: { chain: group } };
  assert.equal(publicationIssue(draft, [policy], [item]), undefined);
  assert(publicationIssue(draft, [{ ...policy, resource_revision: 5 }], [item]));
  assert(publicationIssue(draft, [{ ...policy, effective_state: 'blocked' }], [item]));
  group.resources.skills.push(mount);
  assert(publicationIssue(draft, [], [item]));
  group.resources.skills.pop();
  group.agent_ids.push('a');
  assert(publicationIssue(draft, [], [item]));
  group.agent_ids[1] = 'b';
  assert(publicationIssue(draft, [], [item]));
  draft.agents.b = pin;
  assert(publicationIssue(draft, [policy], [item, { ...item, agent_id: 'b' }]));
  assert.deepEqual(normalizeSettings(draft), draft);
});

test('專屬資源只在提交時整理工具清單，復原來源不受影響', () => {
  const content = { manual_id: 'instructions', name: '格式', text_body: '條列', required_tools: ['a b', ' c', ''] };
  const result = normalizeSettings({ direct_agent_ids: ['a'], groups: {},
    agents: { a: { ...pin, resources: { harness: { private: content } } } } });
  assert.deepEqual(result.agents.a.resources?.harness?.private?.required_tools, ['a', 'b', 'c']);
  assert.deepEqual(content.required_tools, ['a b', ' c', '']);
});
