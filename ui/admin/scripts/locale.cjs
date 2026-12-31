const assert = require('node:assert/strict');

/** 英文畫面不得殘留中文，按鈕、分頁與欄名不得被截斷。known 是資料本身的中文，不屬於介面文字。 */
async function checkEnglish(page, scene, known) {
  const found = await page.evaluate((known) => {
    const han = /[\p{Script=Han}，。、：；「」（）？！]/u;
    const strip = (text) => known.reduce((rest, word) => rest.replaceAll(word, ''), text);
    const issues = new Set();
    const check = (where, text) => {
      if (text && han.test(strip(text))) issues.add(`${where}: ${text.trim().slice(0, 80)}`);
    };
    check('document.title', document.title);
    for (const el of document.querySelectorAll('body *')) {
      if (el.closest('script, style')) continue;
      for (const name of ['aria-label', 'title', 'placeholder', 'alt', 'data-label']) check(name, el.getAttribute(name));
      for (const node of el.matches('textarea') ? [] : el.childNodes) if (node.nodeType === Node.TEXT_NODE) check(el.tagName, node.data);
      if (el.matches('select') && el.checkVisibility()) {
        // 原生選單的 scrollWidth 不反映文字寬度，改用複本量測目前選項需要的寬度，箭頭左側有 10px 餘裕。
        const probe = document.createElement('span');
        probe.textContent = el.selectedOptions[0]?.textContent ?? '';
        probe.style.cssText = `position:fixed;white-space:nowrap;font:${getComputedStyle(el).font}`;
        document.body.append(probe);
        const { paddingLeft, paddingRight } = getComputedStyle(el);
        if (probe.offsetWidth > el.clientWidth - parseFloat(paddingLeft) - parseFloat(paddingRight) + 10) issues.add(`選單截斷: ${probe.textContent}`);
        probe.remove();
      }
      if (!el.matches('button, .ds-tab, .ds-status, th, legend, label, nav a span') || !el.checkVisibility() || el.closest('.compact nav, .sr-only')) continue;
      const { overflowX, textOverflow } = getComputedStyle(el);
      if ((overflowX !== 'visible' || textOverflow === 'ellipsis') && el.scrollWidth > el.clientWidth + 1) issues.add(`截斷: ${el.textContent.trim().slice(0, 60)}`);
    }
    return [...issues];
  }, known);
  assert.deepEqual(found, [], scene + ' 英文介面');
}

const pages = ['', 'workspaces', 'projects', 'subprojects', 'clients', 'keys', 'agents', 'groups', 'resources', 'reviews', 'budgets', 'costs',
  'monitor-live', 'agent-performance', 'project-usage', 'task-history', 'events', 'members', 'users', 'audit'];

/** 切換、記住選擇、保留輸入，並逐頁核對英文介面。 */
async function checkLocale(browser, width, height, { mock, capture, known }) {
  const page = await browser.newPage({ viewport: { width, height }, reducedMotion: 'reduce' });
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.setDefaultTimeout(4000);
  const button = (name) => page.getByRole('button', { name, exact: true });
  const language = () => page.evaluate(() => document.documentElement.lang);
  // 語言包下載完成後才切換。
  const ready = (tag) => page.waitForFunction((tag) => document.documentElement.lang === tag, tag);
  const shot = async (scene) => {
    await checkEnglish(page, scene, [...known, '繁體中文']);
    await capture(page, 'en-' + scene);
  };
  await mock(page);
  await page.goto('https://corgi.example/');
  await page.locator('[name=username]').fill('demo');
  assert.equal(await language(), 'zh-TW');
  assert.equal(await page.title(), 'Corgi 管理台');
  // 立即套用、選單不關閉、已輸入的內容保留，重新載入後沿用。
  await button('顯示設定').click();
  await button('English').click();
  await ready('en');
  assert.equal(await page.title(), 'Corgi console');
  assert.equal(await button('English').getAttribute('aria-pressed'), 'true');
  assert.equal(await page.locator('[name=username]').inputValue(), 'demo');
  await shot('settings');
  await page.reload();
  await page.locator('[name=username]').fill('demo');
  assert.equal(await language(), 'en', '記住選擇');
  await shot('login');
  // 畫面上的錯誤隨語言改變。
  await page.locator('[name=password]').fill('invalid');
  await button('Sign in').click();
  await page.getByRole('alert').filter({ hasText: 'Incorrect account' }).waitFor();
  await shot('error');
  await button('Display').click();
  await button('繁體中文').click();
  await page.getByRole('alert').filter({ hasText: '帳號、密碼或管理權杖不正確' }).waitFor();
  assert.equal(await page.locator('[name=password]').inputValue(), 'invalid');
  await button('English').click();
  await ready('en');
  await page.keyboard.press('Escape');
  await page.locator('[name=password]').fill('demo');
  await button('Sign in').click();
  await page.locator('.task li').first().waitFor();
  for (const slug of pages) {
    await page.goto(`https://corgi.example/#${slug}?ws=lab&project=demo`);
    await page.reload();
    await page.locator('main h1').waitFor();
    await page.waitForFunction(() => !document.querySelector('main [aria-busy=true]'));
    await shot(slug || 'home');
    const create = page.locator('main .ds-actions .primary');
    if (!(await create.count()) || slug.includes('-')) continue;
    await create.first().click();
    await page.locator('dialog[open] form').waitFor();
    await shot(slug + '-form');
    await page.keyboard.press('Escape');
  }
  await page.goto('https://corgi.example/#agent-performance?ws=lab&project=demo');
  for (const name of ['Trend', 'Results and breakdown', 'Alerts', 'Compare']) {
    await page.getByRole('tab', { name, exact: true }).click();
    await page.locator('[role=tabpanel]:visible h3').first().waitFor();
    await shot('monitor-' + name.split(' ')[0].toLowerCase());
  }
  // 未送出的條件在切換語言後保留，選單維持開啟。
  await page.locator('main [name=granularity]').selectOption('day');
  if (width <= 960) await button('Open navigation').click();
  await button('More').click();
  await shot('menu');
  await button('繁體中文').click();
  await ready('zh-TW');
  assert.ok(await page.locator('.utilities').isVisible(), '切換後選單保持開啟');
  assert.equal(await page.title(), 'Agent 效能 · Corgi 管理台');
  assert.equal(await page.locator('main [name=granularity]').inputValue(), 'day');
  await page.getByRole('tab', { name: '異常提示', exact: true, includeHidden: true }).waitFor({ state: 'attached' });
  // 內嵌展示以網址固定語言，不改動已儲存的選擇。
  await page.goto('https://corgi.example/?lang=en#projects?ws=lab&project=demo');
  await page.getByRole('heading', { name: 'Projects' }).waitFor();
  await page.goto('https://corgi.example/#projects?ws=lab&project=demo');
  await page.getByRole('heading', { name: '專案' }).waitFor();
  // 語言包下載失敗時維持目前語言，重試成功後切換。
  await page.reload();
  const pack = '**/locale-en-*.js';
  await page.route(pack, (route) => route.abort());
  if (width <= 960) await button('開啟導覽').click();
  await button('更多功能').click();
  await button('English').click();
  const notice = page.getByRole('alert').filter({ hasText: '無法載入這個語言' });
  await notice.waitFor();
  assert.equal(await language(), 'zh-TW');
  await capture(page, 'locale-failed');
  await page.unroute(pack);
  await notice.getByRole('button', { name: '重試' }).click();
  await ready('en');
  assert.equal(await notice.count(), 0);
  assert.deepEqual(errors, []);
  await page.close();
  console.log(width, height, 'EN PASS');
}

module.exports = { checkLocale, checkEnglish };
