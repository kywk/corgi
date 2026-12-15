import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { Batch, Decisions, readiness } from './decisions';
import { dependencies, selection } from './reviews';
import type { Item, Review } from './reviews';
import { outcomes } from './workflow';
import type { Workflow } from './workflow';

const agent: Item = { itemId: 'item_a', name: 'reader', kind: 'agent', revision: 7, status: 'testing',
  evidenceId: 'ev_a', dependencies: ['demo.read'], requirement: { name: 'reader', requiredSkills: ['demo.read'] } };
const skill: Item = { itemId: 'item_s', name: 'demo.read', kind: 'skill', revision: 4, status: 'approved' };
const ns: Item = { itemId: 'item_n', name: 'demo', kind: 'namespace', revision: 1, status: 'pending_review' };
const review: Review = { registrationId: 'reg_a', accessClient: 'ac_demo', items: [agent, skill, ns] };
const flow = { can: () => true, runs: {}, notes: {}, checked: ['item_a', 'item_s'] } as unknown as Workflow;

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
