import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { allowedActions, History, managedVersion, Management } from './management';
import type { Item, Preview } from './reviews';
import type { Workflow } from './workflow';

const agent: Item = { itemId: 'item_a', name: 'reader', kind: 'agent', revision: 9, status: 'enabled',
  bindingId: 'binding_reader', bindingRevision: 2, isDefault: false };
const skill: Item = { itemId: 'item_s', name: 'demo.read', kind: 'skill', revision: 4, status: 'disabled', suggestion: 'res_read' };
const preview: Preview = { policyRevision: 6, candidates: [{ itemId: 'item_s', candidateId: 'res_read', candidateRevision: 3, missing: [], permissions: [] }],
  impact: { bindings: [] } };
const flow = { can: () => true, scope: { workspace_id: 'demo', project_id: 'test' }, entries: [], notes: {}, runs: {} } as unknown as Workflow;

test('資源取預覽核准版、配給取固定版，不使用申請項目版', () => {
  assert.deepEqual(managedVersion(skill, preview), { collection: 'resources', id: 'res_read', revision: 3 });
  assert.equal(managedVersion({ ...skill, suggestion: 'res_other' }, preview), undefined);
  assert.deepEqual(managedVersion(agent, preview), { collection: 'bindings', id: 'binding_reader', revision: 2 });
  assert.equal(managedVersion({ ...agent, bindingRevision: undefined }, preview), undefined);
});

test('只有啟用配給可設定與清除預設，撤銷後無動作，管理權獨立檢查', () => {
  assert.deepEqual(allowedActions({ ...agent, status: 'revoked' }), []);
  assert.deepEqual(allowedActions({ ...agent, status: 'retired' }), ['revoke']);
  assert.deepEqual(allowedActions({ ...skill, status: 'enabled' }), ['disable', 'retire', 'revoke']);
  const render = (can: Workflow['can']) => renderToStaticMarkup(<Management flow={{ ...flow, can }}
    item={agent} preview={preview} client="ac_demo" />);
  assert.equal(render(a => a === 'resource.manage'), '');
  const html = render(a => a === 'binding.manage');
  assert.match(html, /指定標準協定預設配給/);
  assert.doesNotMatch(html, /清除標準協定預設配給/);
  assert.deepEqual(allowedActions({ ...agent, isDefault: true }), ['disable', 'retire', 'revoke', 'clear_default']);
  assert.deepEqual(allowedActions({ ...agent, defaultBinding: { bindingId: 'binding_reader', bindingRevision: 1 } }),
    ['disable', 'retire', 'revoke']);
  assert.match(html, /緊急撤銷/);
  assert.doesNotMatch(html, /確認緊急撤銷/);
});

test('歷程保留範圍且稽核入口獨立驗權', () => {
  const review = { registrationId: 'reg_test', items: [agent], accessClient: 'ac_demo' };
  assert.match(renderToStaticMarkup(<History flow={flow} review={review} />), /#audit\?workspace_id=demo&amp;project_id=test/);
  assert.doesNotMatch(renderToStaticMarkup(<History flow={{ ...flow, can: () => false }} review={review} />), /href/);
});
