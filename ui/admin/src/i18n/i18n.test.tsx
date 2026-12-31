import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { rules } from '../action-rules';
import { formatDate, formatRelative, term } from '../format';
import { label } from '../labels';
import { duration, outcomes } from '../monitoring/format';
import { pages } from '../pages';
import { Preferences } from '../preferences';
import { t as api } from './api';
import { t as common } from './common';
import { t as form } from './form';
import { labels } from './labels';
import { t as list } from './list';
import { inline, perLocale, rebuildOnLocale, translator, type Locale } from './locale';
import { t as monitoring } from './monitoring';
import { t as pageText } from './pages';
import { t as rulesText } from './rules';
import { t as shell } from './shell';
import { terms } from './terms';
import { t as upstream } from './upstream';

const dictionaries = { api, common, form, labels, list, monitoring, pages: pageText, rules: rulesText, shell, terms, upstream };
const placeholders = (text: string) => [...new Set([...text.matchAll(/\{(\w+)\}/g)].map(([, name]) => name))].sort();
const han = /[\p{Script=Han}，。、：；「」（）？！]/u;

/** 以最小的 window 模擬語言狀態，不需要 DOM。 */
function inEnglish(check: () => void) {
  const value: Locale = 'en';
  Object.assign(globalThis, { window: { dogstackLocale: { value, set() {} } } });
  try {
    check();
  } finally {
    Reflect.deleteProperty(globalThis, 'window');
  }
}

test('兩份對照表的鍵、參數一致，英文沒有殘留中文', () => {
  for (const [name, { zh, en }] of Object.entries(dictionaries)) {
    assert.deepEqual(Object.keys(en).sort(), Object.keys(zh).sort(), name);
    for (const [key, message] of Object.entries(en as Record<string, string | { one: string; other: string }>)) {
      const texts = typeof message === 'string' ? [message] : [message.one, message.other];
      for (const text of texts) {
        assert.ok(text.trim(), `${name}.${key}`);
        assert.doesNotMatch(text, han, `${name}.${key}`);
        assert.deepEqual(placeholders(text), placeholders((zh as Record<string, string>)[key]), `${name}.${key}`);
      }
    }
  }
});

test('沒有瀏覽器時使用中文，切換後依語言取值與格式化', () => {
  const at = '2026-03-04T05:06:00Z';
  const now = Date.parse(at) + 3 * 3_600_000;
  assert.deepEqual([term('active'), label('name'), outcomes.success, duration(90_000), formatRelative(at, now)], ['啟用中', '名稱', '成功', '1 分 30 秒', '3 小時前']);
  assert.match(formatDate(at), /^2026\/03\/0\d/);
  inEnglish(() => {
    assert.deepEqual([term('active'), label('name'), outcomes.success, duration(90_000), formatRelative(at, now)], ['Active', 'Name', 'Succeeded', '1 min 30 s', '3 hours ago']);
    assert.match(formatDate(at), /^Mar 0\d, 2026/);
    // 沒有收錄的代碼照原文顯示。
    assert.deepEqual([term('new_code'), label('newField')], ['new_code', 'newField']);
    const html = renderToStaticMarkup(<Preferences />);
    assert.match(html, />Theme<.*>System<.*>Language<.*>繁體中文<.*>English</);
  });
});

test('單複數、參數與夾在句中的元件', () => {
  const t = translator({ count: '{n} 筆', by: '由{who}處理' }, { count: { one: '{n} item', other: '{n} items' }, by: 'Handled by {who}' });
  assert.equal(t('count', { n: 1 }), '1 筆');
  assert.equal(renderToStaticMarkup(<p>{t.rich('by', { who: <b>甲</b> })}</p>), '<p>由<b>甲</b>處理</p>');
  // 參數內容含大括號時不再代換。
  assert.equal(t('by', { who: '{n}' }), '由{n}處理');
  inEnglish(() => {
    assert.deepEqual([0, 1, 2].map((n) => t('count', { n })), ['0 items', '1 item', '2 items']);
    assert.deepEqual(['Dual review', 'API Key', 'Access Client', 'Harness'].map(inline), ['dual review', 'API Key', 'Access Client', 'Harness']);
  });
});

test('格式器依語言各建立一次，沒有瀏覽器時登記重建不出錯', () => {
  const made: Locale[] = [];
  const get = perLocale((locale) => made.push(locale));
  get(); get(); inEnglish(() => { get(); get(); });
  assert.deepEqual(made, ['zh-TW', 'en']);
  assert.doesNotThrow(() => rebuildOnLocale(() => {}));
  assert.ok(pages.length && rules.createProject);
});
