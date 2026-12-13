import assert from 'node:assert/strict';
import test from 'node:test';
import type { WorkspaceAgentAssignment } from '../api';
import { matchesPin, pinAssignment, publicationAssignments } from './publication-assignments';
import { configureContracts, initialContracts } from './publication-contracts';
import { publicationAPI } from '../workbench/workbench-api';
import type { PublicationSettings } from '../workbench/workbench-api';

const scope = { workspace_id: 'team', project_id: 'work' };
const remote = {
  ...scope, agent_id: 'remote', revision: 3, remote_revision: 7, grant_enabled: true,
  agent: { id: 'remote', kind: 'remote', enabled: true },
} as unknown as WorkspaceAgentAssignment & { remote_revision: number; grant_enabled: boolean };

test('遠端版本不依賴模型，排除跨範圍與撤權的分配', () => {
  const available = publicationAssignments(scope, [remote, { ...remote, grant_enabled: false },
    { ...remote, workspace_id: 'other' }, { ...remote, project_id: 'other' }], []);
  assert.deepEqual(available, [remote]);
  const pin = pinAssignment(remote);
  assert.deepEqual(pin, { remote_revision: 7, assignment_revision: 3 });
  assert(!matchesPin(pin, { ...remote, remote_revision: 8 }));
});

test('同名直呼與停用混合群組分別綁定，儲存時保留契約範例與改派政策', async () => {
  const settings: PublicationSettings = {
    agents: { local: { company_revision: 1, assignment_revision: 2 }, remote: pinAssignment(remote) },
    groups: { local: { strategy: 'ordered', agent_ids: ['remote', 'local'], disabled: true, allow_failover: true } },
    direct_agent_ids: ['local'],
  };
  const contract = JSON.stringify({
    contract_id: 'summary', version: 1, input_schema: { type: 'object', examples: [{ amount_minor: '123' }] },
    output_schema: { type: 'object' }, semantics: { capability: 'summary' },
    capabilities: { streaming: false, multi_turn: false, input_required: false, cancel: true },
    side_effects: 'none', idempotency: 'required', timeout_seconds: 30, retention: { mode: 'metadata_only' },
  });
  const inputs = {
    'member:local': { contract }, 'member:remote': { contract },
    'agent:local': { alias: 'notes', tool_name: 'notes' },
    'group:local': { alias: 'chain', tool_name: 'chain' },
  };
  const draft = configureContracts(settings, inputs, true);
  assert(typeof draft !== 'string');
  assert.deepEqual(draft.aliases?.map(item => item.target.type), ['agent', 'group']);
  assert.deepEqual(configureContracts(draft, initialContracts(draft), true), draft);
  assert.match(String(configureContracts(settings, { ...inputs, 'group:local': inputs['agent:local'] }, true)), /重複/);
  const api = publicationAPI(async (path, options) => {
    assert.equal(path, '/workspaces/team/projects/work/publication/drafts');
    assert.deepEqual(JSON.parse(String(options?.body)), { base_revision: 5, change_reason_code: 'edit', settings: draft });
    return JSON.parse('{}');
  });
  await api.save({ ...scope, agent_id: '' }, { base_revision: 5, change_reason_code: 'edit', settings: draft },
    undefined, new AbortController().signal);
});
