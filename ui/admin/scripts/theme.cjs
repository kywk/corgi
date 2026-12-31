const assert = require('node:assert/strict');

/** 逐一核對可見文字與實際底色的對比。停用中的控制項與隱藏文字除外。 */
async function checkContrast(page, scene) {
  const failures = await page.evaluate(() => {
    const context = new OffscreenCanvas(1, 1).getContext('2d', { willReadFrequently: true });
    const rgba = (color) => {
      context.clearRect(0, 0, 1, 1);
      context.fillStyle = color;
      context.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = context.getImageData(0, 0, 1, 1).data;
      return [r, g, b, a / 255];
    };
    const over = ([r, g, b, a], under) => [r, g, b].map((v, i) => v * a + under[i] * (1 - a));
    const luminance = (rgb) => rgb.map((v) => v / 255)
      .map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
      .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
    function ground(el) {
      const layers = [];
      for (let node = el; node; node = node.parentElement) {
        const color = rgba(getComputedStyle(node).backgroundColor);
        layers.push(color);
        if (color[3] === 1) break;
      }
      return layers.reduceRight((under, layer) => over(layer, under), rgba(getComputedStyle(document.documentElement).backgroundColor));
    }
    const check = (el, color, text) => {
      const under = ground(el);
      const [a, b] = [luminance(over(rgba(color), under)), luminance(under)].sort((x, y) => y - x);
      const ratio = (a + 0.05) / (b + 0.05);
      if (ratio < 4.5) found.add(`${ratio.toFixed(2)} ${el.tagName}.${el.className} ${text.slice(0, 24)}`);
    };
    const top = [...document.querySelectorAll('dialog:modal')].at(-1) ?? document.body;
    const found = new Set();
    for (const el of top.querySelectorAll('[placeholder]:not(:disabled)')) check(el, getComputedStyle(el, '::placeholder').color, el.placeholder);
    const walker = document.createTreeWalker(top, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const el = walker.currentNode.parentElement;
      const text = walker.currentNode.data.trim();
      if (!text || el.closest('.sr-only, .skip, option, script, style, :disabled, [aria-disabled=true]') || !el.checkVisibility()) continue;
      check(el, getComputedStyle(el).color, text);
    }
    return [...found];
  });
  assert.deepEqual(failures, [], scene + ' 文字對比不足');
}

const ground = (page) => page.evaluate(() => getComputedStyle(document.documentElement).backgroundColor);
const LIGHT = 'rgb(245, 247, 250)';
const DARK = 'rgb(17, 22, 27)';

/** 跟隨系統、切換、記住選擇，並在深色下逐頁核對對比。 */
async function checkTheme(browser, width, height, { mock, capture }) {
  const page = await browser.newPage({ viewport: { width, height }, reducedMotion: 'reduce', colorScheme: 'dark' });
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.setDefaultTimeout(4000);
  const button = (name) => page.getByRole('button', { name, exact: true });
  const shot = async (scene) => {
    await checkContrast(page, scene);
    await capture(page, 'dark-' + scene);
  };
  await mock(page);
  await page.goto('https://corgi.example/');
  await page.locator('[name=username]').fill('demo');
  assert.equal(await ground(page), DARK, '預設跟隨系統');
  await shot('login');
  // 立即套用、選單不關閉、已輸入的內容保留，重新載入後沿用。
  await button('顯示設定').click();
  await button('淺色').click();
  assert.equal(await ground(page), LIGHT);
  assert.equal(await button('淺色').getAttribute('aria-pressed'), 'true');
  assert.equal(await page.locator('[name=username]').inputValue(), 'demo');
  await page.reload();
  await button('顯示設定').click();
  assert.equal(await ground(page), LIGHT, '記住選擇');
  await button('系統').click();
  await page.emulateMedia({ colorScheme: 'light' });
  assert.equal(await ground(page), LIGHT, '系統改為淺色');
  await page.emulateMedia({ colorScheme: 'dark' });
  assert.equal(await ground(page), DARK, '系統改為深色');
  await shot('settings');
  await page.keyboard.press('Escape');
  await page.locator('[name=username]').fill('demo');
  await page.locator('[name=password]').fill('invalid');
  await button('登入').click();
  await page.getByRole('alert').waitFor();
  await shot('error');
  await page.locator('[name=password]').fill('demo');
  await button('登入').click();
  await page.locator('.task li').first().waitFor();
  await page.locator('.mon-chart svg').first().waitFor();
  await shot('home');
  if (width <= 960) await button('開啟導覽').click();
  await button('更多功能').click();
  await button('淺色').click();
  assert.equal(await ground(page), LIGHT);
  await button('深色').click();
  assert.equal(await ground(page), DARK);
  assert.ok(await page.locator('.utilities').isVisible(), '切換後選單保持開啟');
  await shot('menu');
  for (const hash of ['agents', 'projects', 'reviews', 'keys', 'monitor-live', 'task-history', 'agent-performance']) {
    await page.goto(`https://corgi.example/#${hash}?ws=lab&project=demo`);
    await page.reload();
    await page.locator('main h1').waitFor();
    await page.waitForFunction(() => !document.querySelector('main [aria-busy=true]'));
    await shot(hash);
  }
  for (const name of ['趨勢', '結果與分布', '異常提示']) {
    await page.getByRole('tab', { name, exact: true }).click();
    await shot('monitor-' + name);
  }
  await page.goto('https://corgi.example/#projects?ws=lab&project=demo&item=demo');
  await page.locator('dialog.drawer').waitFor();
  await shot('drawer');
  assert.deepEqual(errors, []);
  await page.close();
  console.log(width, height, 'DARK PASS');
}

module.exports = { checkTheme, checkContrast };
