import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { approvalFields, Batch, Decisions, readiness } from './decisions';
import { dependencies, selection, trialBody } from './reviews';
import type { Item, Review } from './reviews';
import { outcomes } from './workflow';
import type { Workflow } from './workflow';

const agent: Item = { itemId: 'item_a', name: 'reader', kind: 'agent', revision: 7, status: 'testing',
  evidenceId: 'ev_a', dependencies: ['demo.read'], requirement: { name: 'reader', requiredSkills: ['demo.read'] } };
const skill: Item = { itemId: 'item_s', name: 'demo.read', kind: 'skill', revision: 4, status: 'approved' };
const ns: Item = { itemId: 'item_n', name: 'demo', kind: 'namespace', revision: 1, status: 'pending_review' };
const review: Review = { registrationId: 'reg_a', accessClient: 'ac_demo', items: [agent, skill, ns] };
const flow = { can: () => true, runs: {}, notes: {}, policies: {}, checked: ['item_a', 'item_s'] } as unknown as Workflow;

test('以資源全名和類別反查，Namespace 是資源的上游', () => {
  assert.deepEqual(dependencies(agent, [...review.items, { ...skill, kind: 'harness', itemId: 'item_h' }]), ['item_s']);
  assert.deepEqual(dependencies(skill, review.items), ['item_n']);
  assert.deepEqual(selection(agent), { itemId: 'item_a', expectedRevision: 7 });
  assert.equal(readiness(agent, review.items, false, flow), '');
  assert.match(readiness(agent, review.items, true, flow), /相依阻擋/);
});

test('未授權隱藏操作，缺證據與缺候選不放行，Namespace 另驗管理權', () => {
  const render = (item: Item, can = flow.can) => renderToStaticMarkup(<Decisions item={item} review={review} flow={{ ...flow, can }} />);
  assert.equal(render(agent, () => false), '');
  assert.match(render(ns), /指派 Namespace/);
  assert.doesNotMatch(render(ns, a => a === 'registration.decide'), /指派 Namespace/);
  assert.match(render({ ...agent, evidenceId: undefined }), /需重新試跑/);
  assert.match(render(agent), /請先預覽並選取候選/);
  assert.match(render({ ...skill, status: 'reviewing' }), /要求修改/);
  assert.match(render({ ...skill, status: 'rejected' }), /重新開案/);
});

test('批次跳過無證據項目，首審不誤報啟用，部分失敗只保留失敗項目', () => {
  const html = renderToStaticMarkup(<Batch flow={flow} review={review} />);
  assert.match(html, /可執行 1 · 跳過 1/);
  const result = outcomes([{ ...agent, suggestion: 'second_review_required' }, { ...skill,
    error: { code: 'permission_denied', message: '權限不足', traceId: 'demo', actionRequired: 'admin', retryable: false } }]);
  assert.deepEqual(result.failed, ['item_s']);
  assert.match(result.messages[0], /另一位/);
  assert.equal(result.conflict, false);
});

test('試跑只使用預覽頂層政策版，缺版、非正整數、混版或缺件均不得送出', () => {
  const candidate = { itemId: agent.itemId, candidateId: 'group:team', candidateRevision: 5, missing: [], permissions: [] };
  const choice = { item: agent, candidate, policyRevision: 12 };
  const next = { item: skill, candidate: { ...candidate, itemId: skill.itemId, candidateId: 'res_read' }, policyRevision: 12 };
  assert.deepEqual(trialBody([choice, next]), { policyRevision: 12, items: [
    { itemId: agent.itemId, expectedRevision: 7, candidateId: 'group:team', candidateRevision: 5 },
    { itemId: skill.itemId, expectedRevision: 4, candidateId: 'res_read', candidateRevision: 5 },
  ] });
  for (const policyRevision of [0, -1, 1.2, NaN]) assert.equal(trialBody([{ ...choice, policyRevision }]), undefined);
  assert.equal(trialBody([choice, { ...next, policyRevision: 13 }]), undefined);
  assert.equal(trialBody([{ ...choice, candidate: { ...candidate, missing: ['grant'] } }]), undefined);
  const render = (policyRevision?: number) => renderToStaticMarkup(<Decisions flow={flow} review={review}
    item={agent} candidate={candidate} policyRevision={policyRevision} />);
  assert.match(render(), /預覽未回傳有效政策版號/);
  assert.match(render(12), /預覽政策 v12/);
});

test('批次僅可納入已勾選且有證據的上游，同批可依相依順序啟用', () => {
  const resource: Item = { ...skill, status: 'testing', evidenceId: 'ev_skill' };
  const items = [agent, resource, { ...ns, status: 'enabled' as const }];
  assert.match(readiness(agent, items, true, flow, [agent]), /相依阻擋/);
  assert.equal(readiness(agent, items, true, flow, [agent, resource]), '');
  const expired = { ...flow, runs: { item_s: { candidate: 'res_read', policy: 1,
    trial: { trialId: 'trial_1', status: 'passed', expiresAt: '2000-01-01T00:00:00Z', evidenceId: 'ev_skill' } } } };
  assert.match(readiness(agent, items, true, expired, [agent, resource]), /相依阻擋/);
});

test('單項與批次按 Agent 版本選派工政策，覆核固定首審選擇', () => {
  const chosen = { ...flow, policies: { 'item_a:7': 'allow-queue' as const } };
  const render = (data: Review, state: Workflow) => renderToStaticMarkup(<>
    <Decisions item={agent} review={data} flow={state} /><Batch review={data} flow={state} />
  </>);
  assert.equal(render(review, flow).match(/value="require-online" selected/g)?.length, 2);
  assert.equal(render(review, chosen).match(/value="allow-queue" selected/g)?.length, 2);
  assert.deepEqual(approvalFields(agent, review, chosen), { evidenceId: 'ev_a', dispatchPolicy: 'allow-queue' });
  assert.equal(approvalFields({ ...agent, revision: 8 }, review, chosen).dispatchPolicy, 'require-online');
  assert.ok(!('dispatchPolicy' in approvalFields(skill, review, chosen)));
  const second: Review = { ...review, history: [{ itemId: agent.itemId, revision: 6, target: 'item',
    action: 'approve', actorId: 'first', evidenceId: 'ev_a', createdAt: '2026-01-01T00:00:00Z',
    dispatchPolicy: 'require-online' }] };
  assert.equal(render(second, chosen).match(/<select[^>]*disabled/g)?.length, 2);
  assert.equal(approvalFields(agent, second, chosen).dispatchPolicy, 'require-online');
});
