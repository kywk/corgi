import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { Tabs } from './Tabs';

const tabs = [
  { id: 'rows', title: '比較', icon: 'overview' as const },
  { id: 'trend', title: '趨勢', count: 2 },
];
const props = { label: '分析', tabs, value: 'rows', onChange: () => {} };

test('分頁輸出共用結構，只有目前分頁可用 Tab 鍵進入', () => {
  const html = renderToStaticMarkup(<Tabs {...props}>內容</Tabs>);
  assert.match(html, /class="ds-tabs" role="tablist" aria-label="分析"/);
  assert.equal(html.match(/class="ds-tab"/g)?.length, 2);
  assert.match(html, /aria-selected="true"[^>]*tabindex="0"[^>]*><svg/);
  assert.match(html, /aria-selected="false"[^>]*tabindex="-1"[^>]*>趨勢<span class="ds-tab-count">2</);
  assert.equal(html.match(/role="tabpanel"/g)?.length, 1);
});

test('以函式提供內容時，未選取的面板仍掛載但隱藏', () => {
  const html = renderToStaticMarkup(<Tabs {...props} toolbar={<form />}>{(id) => <input name={id} />}</Tabs>);
  assert.match(html, /<form><\/form><div role="tabpanel"/);
  assert.match(html, /hidden=""><input name="trend"/);
  assert.doesNotMatch(html, /hidden=""><input name="rows"/);
  for (const [, id] of html.matchAll(/aria-controls="([^"]+)"/g)) assert.ok(html.includes(`role="tabpanel" id="${id}"`));
});

test('格式切換使用切換鈕外觀，保留分頁語意', () => {
  const html = renderToStaticMarkup(<Tabs {...props} variant="switch">內容</Tabs>);
  assert.match(html, /class="ds-switch" role="tablist"/);
  assert.match(html, /role="tab" class="ds-option"/);
});
