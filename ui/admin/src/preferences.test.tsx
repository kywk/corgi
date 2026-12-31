import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { Switch } from './components/Switch';
import { Preferences, PreferencesButton } from './preferences';

test('切換鈕以 aria-pressed 標示目前選項', () => {
  const options = [{ id: 'a', title: '甲' }, { id: 'b', title: '乙' }];
  const html = renderToStaticMarkup(<Switch label="格式" options={options} value="b" onChange={() => {}} />);
  assert.match(html, /class="ds-switch" role="group" aria-label="格式"/);
  assert.match(html, /aria-pressed="false">甲<.*aria-pressed="true">乙</);
});

test('主題提供三個選項並跟隨系統，語言列在下方且預設繁體中文', () => {
  const html = renderToStaticMarkup(<Preferences />);
  assert.deepEqual([...html.matchAll(/aria-pressed="(\w+)">([^<]+)/g)].map(([, on, name]) => [name, on]),
    [['系統', 'true'], ['淺色', 'false'], ['深色', 'false'], ['繁體中文', 'true'], ['English', 'false']]);
  const label = html.match(/aria-labelledby="([^"]+)"/)?.[1];
  assert.ok(html.includes(`<span id="${label}">主題</span>`));
});

test('登入頁的按鈕開啟同一組設定', () => {
  const html = renderToStaticMarkup(<PreferencesButton />);
  const target = html.match(/popoverTarget="([^"]+)"/i)?.[1];
  assert.ok(html.includes(`id="${target}" popover="auto"`));
});
