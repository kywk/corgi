import assert from 'node:assert/strict';
import test from 'node:test';
import { AdminError, adminResources } from '../api';
import type { Project, WorkspaceAgentAssignment } from '../api';
import { createWithPlan, planOf, readSetup, setupAPI, templates } from './project-setup-api';
import type { Snapshot } from './project-setup-api';
import { evidence, progress, validReceipt } from './project-setup-progress';
import type { EvaluationDetail } from '../enterprise/evaluation-api';

const scope = { workspace_id: 'team', project_id: 'app' };
const path = '/workspaces/team/projects/app';
const body = { slug: 'app', name: '專案', background: '' };
const { signal } = new AbortController();
const model = { provider_id: 'source', model_id: 'model' };
const agent = { agent_id: 'writer', revision: 2 };
const assignment: WorkspaceAgentAssignment = { ...scope, ...agent, ...model,
  allow_project_customization: false, customization: { domain_instructions: '', skills: null },
  agent: { id: 'writer', name: 'Writer', ...model, harness: '', skills: [],
    pricing: { kind: 'free', amount_minor: '0', currency: '' }, revision: 1, enabled: true, capability: 'write', model_route: 'gateway', model_requests: '2', tools: [] },
};
const project = { id: 'app', ...body, workspace_id: 'team', status: 'active', policy_version: 3,
  policy: { model_ids: ['model'], capabilities: ['write'], max_concurrency: 1, model_request_budget: 5 },
  model_requests_used: 2, model_requests_reserved: 1,
} as Project;
const snapshot: Snapshot = {
  setup: { revision: 4, partial: false, template_key: 'chat', template_version: 1,
    models: [model], agents: [agent], resources: [], updated_by: 'admin' },
  models: [model], assignments: [assignment], resources: [], limited: false, known: true, waiting: undefined, comparable: true,
  release: { revision: 7, change_reason_code: 'publish', settings: {
    agents: { writer: { company_revision: 1, assignment_revision: 2 } }, direct_agent_ids: ['writer'], groups: {},
  } },
};

test('五範本、建立與完整替換只使用指定範圍及契約欄位，空白只建專案', async () => {
  assert.deepEqual(Object.keys(templates), ['chat', 'document', 'code', 'automation', 'blank']);
  const calls: unknown[] = [];
  const client = adminResources(async (url, init) => {
    calls.push([url, init?.method, JSON.parse(String(init?.body))]);
    return JSON.parse(JSON.stringify(project));
  });
  assert.deepEqual(await createWithPlan(client, 'team', body, 'blank', signal), { id: 'app', state: 'created' });
  assert.deepEqual(await createWithPlan(client, 'team', body, 'document', signal), { id: 'app', state: 'created' });
  await setupAPI(client, scope).save(4, planOf(snapshot.setup));
  assert.deepEqual(calls, [
    ['/workspaces/team/projects', 'POST', body], ['/workspaces/team/projects', 'POST', body],
    [path + '/setup', 'PUT', { expected_revision: 0, template_key: 'document', template_version: 1, models: [], agents: [], resources: [] }],
    [path + '/setup', 'PUT', { expected_revision: 4, template_key: 'chat', template_version: 1, models: [model], agents: [agent], resources: [] }],
  ]);
});

test('建立回應遺失停止送件，不認領同名專案或寫入計畫', async () => {
  for (const status of [200, 403, 404]) {
    const calls: string[] = [];
    const client = adminResources(async (url, init) => {
      calls.push(url);
      if (init?.method === 'POST') throw new TypeError();
      if (status !== 200) throw new AdminError(status);
      return JSON.parse(JSON.stringify(project));
    });
    assert.deepEqual(await createWithPlan(client, 'team', body, 'code', signal), 'uncertain');
    assert.deepEqual(calls, ['/workspaces/team/projects']);
  }
});

test('建立成功後計畫衝突只在原專案續作，來源不足不推定已授權', async () => {
  const calls: string[] = [];
  const client = adminResources(async (url, init) => {
    calls.push((init?.method ?? 'GET') + ' ' + url);
    if (init?.method === 'POST') return JSON.parse(JSON.stringify(project));
    if (init?.method === 'PUT') throw new AdminError(409, 'version_conflict');
    if (url === path + '/setup') return JSON.parse(JSON.stringify({ ...snapshot.setup, partial: true, models: [] }));
    if (url === path + '/agents') return JSON.parse(JSON.stringify({ assignments: [assignment, { ...assignment, workspace_id: 'other' }] }));
    if (url.startsWith(path + '/agent-resources')) return JSON.parse(JSON.stringify({ resources: [
      { scope: 'project', project_id: 'app', latest_revision: 1, resource_id: 'local' },
      { scope: 'project', project_id: 'app', workspace_id: 'other', latest_revision: 1, resource_id: 'foreign' },
    ] }));
    throw new AdminError(403);
  });
  assert.deepEqual(await createWithPlan(client, 'team', body, 'chat', signal), { id: 'app', state: 'resume' });
  const restricted = await readSetup(client, scope, signal, false, false);
  assert.equal(restricted.assignments, undefined);
  assert.equal(calls.some(call => call.endsWith('/models') || call.endsWith('/agents')), false);
  const current = await readSetup(client, scope, signal, true, false);
  assert.deepEqual(calls.slice(0, 3), ['POST /workspaces/team/projects', 'PUT ' + path + '/setup', 'GET ' + path + '/setup']);
  assert.equal(calls.filter(call => !call.startsWith('GET')).length, 2);
  assert.ok(calls.includes('GET /workspaces/team/models'));
  assert.deepEqual(current.assignments, [assignment]);
  assert.deepEqual(current.resources.map(r => r.resource_id), ['local']);
  assert.equal(progress(project, current).tests.length, 0);
});

test('撤權、不同 Provider、版本失效、跨團隊、缺技能與額度不足都阻擋試跑', () => {
  assert.ok(progress(project, snapshot).tests.length);
  for (const patch of [
    { models: [] }, { models: [{ ...model, provider_id: 'other' }] },
    { assignments: [{ ...assignment, revision: 3 }] }, { assignments: [{ ...assignment, workspace_id: 'other' }] },
    { setup: { ...snapshot.setup, partial: true } }, { setup: { ...snapshot.setup, template_version: 2 } },
    { setup: { ...snapshot.setup, template_key: 'document' as const } }, { release: undefined },
  ]) assert.equal(progress(project, { ...snapshot, ...patch }).tests.length, 0);
  assert.equal(progress({ ...project, model_requests_reserved: 2 }, snapshot).tests.length, 0);
});

test('收據限相同目標、發布、政策與測試集，須實際呼叫且每案通過', async () => {
  const selected = progress(project, snapshot).tests[0];
  const run = { run_id: 'r', execution_kind: 'evaluation', status: 'completed', content_expired: false,
    target: { ...scope, agent_id: 'writer' }, workbench_target: selected.target, policy_version: 3,
    suite_id: 'suite', suite_revision: 1, candidate: { revision: 7, ...model }, case_count: 1,
    cases: [{ candidate: { outcome: 'passed', accounting: { calls: 1, unknown_calls: 0 } } }],
  } as EvaluationDetail;
  assert.ok(validReceipt(run, project, selected, 7, 1));
  assert.ok(!validReceipt(run, project, selected, 8, 1));
  assert.ok(!validReceipt(run, project, selected, 7, 2));
  for (const patch of [{ content_expired: true }, { policy_version: 1 }, { cases: [] },
    { target: { ...run.target, project_id: 'other' } }, { execution_kind: 'rehearsal' },
    { cases: [{ candidate: { outcome: 'passed', accounting: { calls: 0, unknown_calls: 0 } } }] },
  ]) assert.ok(!validReceipt({ ...run, ...patch } as EvaluationDetail, project, selected, 7, 1));
  const client = adminResources(async (url, init) => {
    assert.equal(init?.method, undefined);
    assert.ok(url.startsWith(path + '/publication/agents/writer/evaluation/'));
    return JSON.parse(JSON.stringify(url.endsWith('/suite') ? { suite_id: 'suite', suite_revision: 1 } : url.endsWith('/r') ? run : { runs: [run] }));
  });
  assert.equal((await evidence(client, scope, project, snapshot, selected, signal)).passed, true);
});

test('待覆核須綁定目前草稿與發布基準，尚未發布不開放試跑', async () => {
  let draftVersion = 2;
  const client = adminResources(async url => {
    if (url === path + '/setup') return JSON.parse(JSON.stringify(snapshot.setup));
    if (url.endsWith('/drafts')) return JSON.parse(JSON.stringify({ drafts: [{
      draft_id: 'pending', draft_version: draftVersion, base_revision: 0, state: 'draft',
      preflight: { draft_version: 2, base_revision: 0, approval_required: true, blocked: false },
    }] }));
    if (url.includes('/revisions')) return JSON.parse('{"revisions":[]}');
    throw new AdminError(403);
  });
  const pending = await readSetup(client, scope, signal, false, true);
  assert.equal(pending.waiting?.draft_id, 'pending');
  assert.equal(progress(project, pending).tests.length, 0);
  draftVersion++;
  assert.equal((await readSetup(client, scope, signal, false, true)).waiting, undefined);
});

test('Group 路徑上的 Skill 必須以計畫指定版本生效，缺少時不啟動評估', async () => {
  const ref = { resource_id: 'document-skill', revision: 3 };
  const current: Snapshot = { ...snapshot,
    setup: { ...snapshot.setup, template_key: 'document', resources: [ref] },
    resources: [{ ...ref, name: '文件', kind: 'skill', source: '平台' }],
    release: { ...snapshot.release!, settings: { ...snapshot.release!.settings!, direct_agent_ids: [],
      groups: { team: { strategy: 'ordered', agent_ids: ['writer'] } } } },
  };
  const selected = progress(project, current).tests[0];
  assert.deepEqual(selected.target, { type: 'group', id: 'team' });
  const client = adminResources(async (url, init) => {
    assert.equal(url, path + '/publication/effective-resources');
    assert.deepEqual(JSON.parse(String(init?.body)), { target: selected.target, agent_id: 'writer' });
    return JSON.parse(JSON.stringify({ target: selected.target, agent_id: 'writer', publication_revision: 7,
      company_revision: 1, assignment_revision: 2, agent_resources: { entries: [{ ref: { ...ref, revision: 2 } }] } }));
  });
  assert.equal((await evidence(client, scope, project, current, selected, signal)).ready, false);
});

import { slugField } from './project-setup-api';

test('AT-34 Slug format and length match the project contract', () => {
  const slug = new RegExp('^' + slugField.pattern + '$', 'v');
  for (const value of ['ab', 'a--b', '-abc', 'abc-', 'aBc', 'a_b', 'a'.repeat(64)]) assert.ok(!slug.test(value));
  for (const value of ['a-b', 'abc', 'a'.repeat(63)]) assert.ok(slug.test(value));
});
