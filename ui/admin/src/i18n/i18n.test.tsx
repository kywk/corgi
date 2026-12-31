import assert from 'node:assert/strict';
import test, { afterEach } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import manifest from '../../locales/manifest.json';
import { changeLocale, i18n, inline, join, perLocale, scope, spaced } from '.';
import { rules } from '../action-rules';
import { ApiError, message } from '../api';
import { formatDate, formatRelative, term } from '../format';
import { label } from '../labels';
import { duration, outcomes } from '../monitoring/format';
import { pages } from '../pages';
import { LocaleNotice, Preferences } from '../preferences';
import { files, initial } from './packs';

const han = /[\p{Script=Han}，。、：；「」（）？！]/u;
const options = () => [...renderToStaticMarkup(<Preferences />).matchAll(/aria-pressed="(\w+)">([^<]+)/g)].slice(3).map(([, on, name]) => [name, on]);
const problem = (code?: string, params?: Record<string, string | number | string[]>, detail = '後端原文。') =>
  message(new ApiError({ status: 400, title: 'Bad Request', detail, code, params }));
await i18n.start();
afterEach(() => i18n.set(manifest.default));

test('英文語言包沒有殘留中文', async () => {
  for (const [path, read] of Object.entries(files)) assert.doesNotMatch(JSON.stringify(await read()), han, path);
});

test('切換後依語言取值與格式化，載入時建立的資料一併更新', async () => {
  const at = '2026-03-04T05:06:00Z';
  const now = Date.parse(at) + 3 * 3_600_000;
  const values = () => [term('active'), label('name'), outcomes.success, duration(90_000), formatRelative(at, now)];
  assert.deepEqual(values(), ['啟用中', '名稱', '成功', '1 分 30 秒', '3 小時前']);
  assert.match(formatDate(at), /^2026\/03\/0\d/);
  assert.ok(pages.some(({ title }) => title === '專案') && rules.createProject);
  await i18n.set('en');
  assert.deepEqual(values(), ['Active', 'Name', 'Succeeded', '1 min 30 s', '3 hours ago']);
  assert.match(formatDate(at), /^Mar 0\d, 2026/);
  assert.ok(pages.some(({ title }) => title === 'Projects'));
  // 沒有收錄的代碼照原文顯示。
  assert.deepEqual([term('new_code'), label('newField')], ['new_code', 'newField']);
});

test('單複數、共用詞、夾在句中的元件與名稱', async () => {
  const t = scope('list');
  const sentence = () => renderToStaticMarkup(<p>{scope('shell').rich('byWhen', { who: <b>甲</b>, time: '{who}' })}</p>);
  assert.equal(t('count', { count: 1234 }), '1234 筆');
  // 參數內容含大括號時不再代換。
  assert.equal(sentence(), '<p><b>甲</b>，{who}</p>');
  assert.deepEqual([join(['a', 'b']), inline('Dual review'), spaced('搜尋Access Client')], ['a、b', 'Dual review', '搜尋 Access Client']);
  await i18n.set('en');
  assert.deepEqual([0, 1, 2].map((count) => t('count', { count })), ['0 items', '1 item', '2 items']);
  assert.match(sentence(), /<b>甲<\/b>/);
  assert.deepEqual(['Dual review', 'API Key', 'Access Client', 'Harness'].map(inline), ['dual review', 'API Key', 'Access Client', 'Harness']);
  assert.equal(join(['a', 'b']), 'a, b');
});

test('Gateway 的說明在原文語言照原文，其他語言依代碼顯示', async () => {
  const params = { parent: 'projects.0', fields: ['role', 'projectId'] };
  assert.match(problem('nested_fields_missing', params), /後端原文。/);
  await i18n.set('en');
  assert.match(problem('nested_fields_missing', params), /projects\.0 is missing role, projectId\./);
  assert.match(problem('future_code'), /後端原文。/);
  assert.match(problem(), /後端原文。/);
});

test('格式器依語言各建立一次', async () => {
  const made: string[] = [];
  const get = perLocale((locale) => made.push(locale));
  get(); get(); await i18n.set('en'); get(); get();
  assert.deepEqual(made, ['zh-TW', 'en']);
});

// en-XA 是測試用的假語言，由英文語言包加上記號產生，不在正式清單內。
test('加入語言資料後即可選用，不需修改程式', async () => {
  const mark = (value: unknown): unknown => typeof value === 'string' ? `[${value}]` :
    Object.fromEntries(Object.entries(value as object).map(([key, text]) => [key, key.startsWith('format.') ? text : mark(text)]));
  for (const path of Object.keys(files)) files[path.replace('/en/', '/en-XA/')] = async () => mark(await files[path]()) as typeof initial.pack.common;
  manifest.locales.push({ tag: 'en-XA', name: 'Pseudo' });
  try {
    assert.deepEqual(options(), [['繁體中文', 'true'], ['English', 'false'], ['Pseudo', 'false']]);
    await changeLocale('en-XA');
    assert.deepEqual(options(), [['繁體中文', 'false'], ['English', 'false'], ['Pseudo', 'true']]);
    assert.deepEqual([term('active'), scope('list')('count', { count: 1 })], ['[Active]', '[1 item]']);
    assert.match(problem('invalid_json'), /\[The request body is not valid JSON\.\]/);
    manifest.locales.push({ tag: 'en-XB', name: 'Fourth' });
    assert.match(renderToStaticMarkup(<Preferences />), /<select aria-labelledby="[^"]+-language">.*Fourth/);
  } finally {
    manifest.locales.splice(2);
  }
});

test('下載失敗時留在目前語言並提示重試', async () => {
  const path = '../../locales/en-XC/shell.json';
  files[path] = () => Promise.reject(new Error('offline'));
  manifest.locales.push({ tag: 'en-XC', name: 'Broken' });
  try {
    await changeLocale('en-XC');
    assert.equal(i18n.locale, 'zh-TW');
    assert.match(renderToStaticMarkup(<Preferences />), /role="alert".*無法載入這個語言.*重試/);
    await changeLocale('en');
    assert.doesNotMatch(renderToStaticMarkup(<Preferences />), /role="alert"/);
    // 開啟頁面時失敗，提示顯示在頁面上。
    i18n.onError?.(new Error('offline'));
    assert.match(renderToStaticMarkup(<LocaleNotice />), /role="alert".*Could not load that language/);
    assert.doesNotMatch(renderToStaticMarkup(<Preferences />), /role="alert"/);
  } finally {
    delete files[path];
    manifest.locales.splice(2);
  }
});
