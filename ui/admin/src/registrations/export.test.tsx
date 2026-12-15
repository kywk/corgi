import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { choices, ExportPanel, validateExport } from './export';
import type { Item, Review } from './reviews';

const client = 'ac_demo';
const pin = { name: 'reader', bindingId: 'bind_read', bindingRevision: 7 };
const item: Item = { itemId: 'item_a', kind: 'agent', revision: 11, status: 'enabled', ...pin };
const review: Review = { registrationId: 'reg_a', accessClient: client, items: [item] };
const data = { manifestVersion: '1.0', project: { id: 'demo' }, accessClient: client, agents: [pin] };

test('匯出只列所選消費端的已啟用配給，跨單重複版去重', () => {
  const list = choices(client, [review, review, { ...review, items: [{ ...item, bindingRevision: 8, status: 'disabled' }] },
    { ...review, accessClient: 'ac_other', items: [{ ...item, bindingRevision: 10 }] }]);
  assert.deepEqual(list.map(i => i.bindingRevision), [7]);
  const html = renderToStaticMarkup(<ExportPanel client={client} scope={{ workspace_id: 'sample', project_id: 'demo' }}
    request={async () => assert.fail()} development={false} />);
  assert.match(html, /載入可選版本/);
  assert.doesNotMatch(html, /確認下載/);
});

test('跨專案、跨消費端、換版與消費端夾帶正文均拒絕下載', () => {
  const check = (response: typeof data) => validateExport(response, 'demo', client, [pin], 'consumer');
  assert.deepEqual(check(data).agents, [pin]);
  assert.throws(() => check({ ...data, project: { id: 'other' } }));
  assert.throws(() => check({ ...data, accessClient: 'ac_other' }));
  assert.throws(() => check({ ...data, agents: [{ ...pin, bindingRevision: 8 }] }));
  const dev = { ...data, namespace: 'sample', skills: [{ name: 'read', content: '<script>example</script>' }] };
  assert.throws(() => check(dev));
  const safe = validateExport(dev, 'demo', client, [pin], 'development');
  assert.deepEqual(safe.bodies, ['sample.read']);
  assert.doesNotMatch(JSON.stringify(safe), /script/);
});
