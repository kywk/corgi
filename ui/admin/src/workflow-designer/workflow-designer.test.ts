import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminRequest } from '../api';
import { designerAPI } from './workflow-designer-api';
import { differences, draftProblem, gaps, initialGraph, insert, ordered, releaseProblem, remove, sequence } from './workflow-designer-model';
import type { Catalog, Definition } from './workflow-designer-model';

const catalog: Catalog = { publication_revision: 1, targets: [{ type: 'agent', id: 'summary' }, { type: 'group', id: 'draft' }] };
const first = insert(initialGraph, 1, catalog.targets[0], 1);
const both = insert(first, 2, catalog.targets[1], 1);
const graph = insert(both, 2);
graph.nodes[2].approver_id = 'manager';
const scope = { workspace_id: 'team:a', project_id: 'demo' };
const path = '/workspaces/team%3Aa/projects/demo/workflow-definitions/handoff';
const check = { valid: true, order: graph.nodes.map(n => n.id), model_requests: 2 };
const def: Definition = { ...scope, definition_id: 'handoff', updated_by: 'author', graph, revision: 1, published_version: 0 };

test('插入與重排共用映射，保留節點 ID，執行順序只看邊', () => {
  assert.equal(draftProblem('handoff', graph), undefined);
  assert.equal(releaseProblem(graph, catalog, check), undefined);
  assert.deepEqual(graph.nodes.map(n => n.input), [undefined, 'json', 'result_ref', 'result_ref', 'result_ref']);
  assert.deepEqual(ordered({ ...graph, nodes: [...graph.nodes].reverse() }), graph.nodes);
  const [start, a, approval, b, end] = graph.nodes;
  const moved = sequence(graph, [start, b, approval, a, end], gaps(graph));
  assert.equal(moved.nodes[1].input, 'json');
  assert.equal(moved.nodes[3].input, 'result_ref');
  assert.equal(moved.nodes[3].id, a.id);
  assert.deepEqual(remove(graph, 2), both);
  assert.equal(differences(graph, moved).length > 0, true);
  assert.deepEqual(graph.nodes.map(n => n.id), check.order);
});

test('斷線可存不可發布，重新接通後可驗證，拒絕分支與循環', () => {
  const draft = sequence(graph, graph.nodes, [true, false, true, true]);
  assert.equal(draftProblem('handoff', draft), undefined);
  assert.ok(releaseProblem(draft, catalog));
  assert.deepEqual(ordered({ ...draft, nodes: [...draft.nodes].reverse() }), graph.nodes);
  assert.deepEqual(sequence(draft, draft.nodes, [true, true, true, true]), graph);
  for (const edge of [{ from: 'end', to: 'start' }, { from: 'start', to: 'end' }])
    assert.ok(releaseProblem({ ...graph, edges: [...graph.edges, edge] }, catalog));
});

test('阻擋跨清冊、舊版、型別錯誤、超額、無效逾時及未指定覆核人員', () => {
  assert.ok(releaseProblem(graph, { ...catalog, targets: [] }));
  assert.ok(releaseProblem(graph, { ...catalog, publication_revision: 2 }));
  assert.ok(releaseProblem(graph, catalog, { ...check, model_requests: 11 }));
  const invalid = structuredClone(graph);
  invalid.nodes[1].output = 'json';
  assert.ok(releaseProblem(invalid, catalog));
  invalid.nodes[1].timeout_seconds = 86401;
  assert.ok(draftProblem('handoff', invalid));
  assert.ok(draftProblem('handoff', insert(both, 2)));
  assert.ok(draftProblem('../demo', graph));
});

test('完整定義使用 PUT，驗證與試跑、核准、發布只帶 revision，逐次讀回並查固定版', async () => {
  const calls: unknown[] = [];
  const request: AdminRequest = async <T,>(url: string, options?: RequestInit) => {
    calls.push([url, options?.method ?? 'GET', options?.body && JSON.parse(String(options.body))]);
    return (url.endsWith('/validate') ? check : { ...def, trial: check, approved_by: 'reviewer', published_version: 1 }) as T;
  };
  const api = designerAPI(request, scope);
  await api.write('save', 'handoff', 0, graph);
  await api.validate('handoff', 1);
  for (const action of ['trial', 'approve', 'publish'] as const) await api.write(action, 'handoff', 1, graph);
  await api.read('handoff', 1);
  const get = [path, 'GET', undefined];
  assert.deepEqual(calls, [
    [path, 'PUT', { expected_revision: 0, graph }], get,
    [path + '/validate', 'POST', { revision: 1 }],
    [path + '/trial', 'POST', { revision: 1 }], get,
    [path + '/approve', 'POST', { revision: 1 }], get,
    [path + '/publish', 'POST', { revision: 1 }], get,
    [path + '/versions/1', 'GET', undefined],
  ]);
});

test('拒絕跨專案、錯版快照和寫入後讀到的其他版本', async () => {
  const api = designerAPI(async <T,>() => def as T, scope);
  await assert.rejects(designerAPI(async <T,>() => def as T, { ...scope, project_id: 'other' }).read('handoff'), /not_found/);
  await assert.rejects(api.read('handoff', 2), /version_conflict/);
  await assert.rejects(api.write('save', 'handoff', 1, graph), /version_conflict/);
});
