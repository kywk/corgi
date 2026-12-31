// 建置後以 Playwright 攔截所有請求，只讀 dist 與合成資料。
const assert = require('node:assert/strict');
const { join } = require('node:path');
const { chromium } = require('playwright');

const { checkRail, checkMenu } = require('./rail.cjs');
const { checkTheme } = require('./theme.cjs');
const { checkLocale } = require('./locale.cjs');
const sizes = [[1440, 900], [390, 844], [1920, 1080], [1280, 800], [1024, 768], [720, 450], [320, 568]];
const date = (hours) => new Date(Date.now() + hours * 3600000).toISOString();
const project = { id: 'demo', name: '文件分析', slug: 'demo', status: 'active', createdAt: date(-500) };
const data = {
  workspaces: { workspaces: [{ id: 'lab', name: '示範工作區' }] },
  projects: { projects: [project, { ...project, id: 'qa', slug: 'qa', name: '品質檢查' }] },
  reviews: { items: [{ reviewId: 'r1', requestedBy: 'reviewer', requestedAt: date(-2), status: 'pending',
    request: { targetType: 'upstreamAgent', action: 'publish', targetId: 'reader' } }] },
  'api-keys': { items: [{ lineageId: 'k1', name: '文件索引', owner: 'demo', expiresAt: date(96) }] },
  costs: { items: [], budgets: [] },
  'upstream-agents': { items: [{ id: 'reader', name: '文件摘要', published: true,
    alias: 'reader', role: 'worker', availableSlots: 0, capacity: 4, modelProfile: 'demo', connectionMode: 'outbound', status: 'offline', lastSeenAt: date(-1) }] },
};
// 監控回應：24 個上游、160 筆異常任務，容量觀測不完整。
const rate = (numerator, denominator) => ({ numerator, denominator, value: denominator ? numerator / denominator : null });
const spread = { coverage: rate(90, 100), totalMs: 4417628, averageMs: 44176.28, p50Ms: 390, p95Ms: 89813, p99Ms: 94601 };
const results = { success: rate(90, 100), failure: rate(10, 100), coverage: rate(100, 100), outcomes: { success: 90, failure: 10 } };
const capacity = { missingReason: 'incomplete_capacity', busyRate: null, slotSeconds: 0, occupiedSlotSeconds: 0, peakConcurrency: 0,
  averageIdleSeconds: null, saturatedSeconds: 0, saturationPeriods: 0, longestHighLoadSeconds: 0 };
const stats = (from, to) => ({ window: { start: date(from), end: date(to) }, externalCalls: 100, delegations: 0, attempts: 100, completed: 100,
  completedPerHour: 4, service: results, target: results, agent: results, retryRate: rate(1, 100), reassignmentRate: rate(1, 100),
  firstSuccessRate: rate(80, 100), response: spread, queue: spread, attemptDuration: spread, failureReasons: { failure: 10 },
  consecutiveFailures: 0, capacity, updatedAt: date(0) });
const meta = { scope: { workspaceId: 'lab', projectId: 'demo' }, timezone: 'Asia/Taipei', window: { start: date(-24), end: date(0) },
  unit: 'mixed', timeBasis: 'mixed', updatedAt: date(0), missingReason: 'incomplete_capacity' };
const agents = Array.from({ length: 24 }, (_, i) => ({ key: 'a' + i, name: '上游 ' + (i + 1), workspaceId: 'lab', sourceProjectId: 'demo', agentId: 'a' + i }));
const agentKey = (id) => ({ workspaceId: 'lab', sourceProjectId: 'demo', agentId: id });
const monitoring = {
  live: { meta, live: { at: date(0), agents: [], queued: 0, longestWaitSeconds: 0, timeoutRisk: [], dispatched: [], running: [], activeTasks: [], recent: [] } },
  summary: { meta, current: stats(-24, 0), previous: stats(-48, -24), rows: agents.map((a) => ({ ...a, current: stats(-24, 0), previous: stats(-48, -24) })),
    breakdowns: agents.map((a) => ({ agent: agentKey(a.agentId), projectId: 'demo', target: 'reader', versions: { agent: '1', skill: 'unknown', harness: 'unknown' }, current: stats(-24, 0), previous: stats(-48, -24) })) },
  series: { meta, daily: [], weekly: [], rows: agents.flatMap((a) => [-2, -1].map((h) => ({ ...a, current: stats(h, h + 1), previous: stats(h - 24, h - 23) }))) },
  insights: { meta, items: [{ code: 'low_success', severity: 'warning', metric: 'agentSuccess', window: meta.window, samples: 100, value: 0.9, threshold: 0.95,
    tasks: Array.from({ length: 160 }, (_, i) => ({ workspaceId: 'lab', projectId: 'demo', taskId: 'task-' + i })) }] },
};
/** 資料本身的中文，不屬於介面文字。 */
const known = ['示範工作區', '文件分析', '品質檢查', '文件摘要', '文件索引', '上游'];
async function mock(page) {
  let signedIn = false;
  let assignments = [{ role: 'superadmin' }];
  await page.route('**/*', (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path === '/config.json') return route.fulfill({ json: { publicUrl: 'https://gateway.example' } });
    if (!path.startsWith('/v1/')) {
      return route.fulfill({ path: join(__dirname, '../dist', path === '/' ? 'index.html' : path) });
    }
    if (path.startsWith('/v1/admin/session')) {
      if (request.method() === 'DELETE') signedIn = false;
      if (request.method() === 'POST') {
        const body = request.postDataJSON();
        signedIn = body.password === 'demo' || body.adminToken === 'demo';
        if (body.adminToken) assignments = [];
      }
      if (!signedIn && request.method() !== 'DELETE') return route.fulfill({ status: 401, json: { status: 401 } });
      return route.fulfill({ json: { actor: { id: 'demo' }, assignments } });
    }
    const report = path.match(/\/monitoring\/(\w+)$/)?.[1];
    if (monitoring[report]) return route.fulfill({ json: monitoring[report] });
    return route.fulfill({ json: data[path.split('/').at(-1)] ?? { items: [] } });
  });
}

const button = (page, name) => page.getByRole('button', { name, exact: true });
async function capture(page, scene) {
  const { width } = page.viewportSize();
  await page.evaluate(() => Promise.all([...document.images].map((img) => img.decode())));
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, scene + ' ' + width);
  if (process.env.SCREENS && width >= 390 && width !== 720) {
    await page.screenshot({ path: join(process.env.SCREENS, 'corgi-' + scene + '-' + width + '.png'), animations: 'disabled' });
  }
}

async function login(page) {
  await page.goto('https://corgi.example/');
  await page.locator('[name=username]').waitFor();
  await capture(page, 'login');
  assert.equal(await page.locator('.splash').evaluate((el) => getComputedStyle(el).objectFit), 'contain');
  await button(page, '使用管理權杖登入').click();
  await page.locator('[name=token]').waitFor();
  await button(page, '使用企業帳號登入').click();
  await page.locator('[name=username]').fill('demo');
  await page.locator('[name=password]').fill('invalid');
  await button(page, '登入').click();
  await page.getByRole('alert').waitFor();
  await capture(page, 'error');
  await page.locator('[name=password]').fill('demo');
  await button(page, '登入').click();
  await page.locator('.task li').first().waitFor();
  await capture(page, 'home');
  const duration = await page.locator('#sidebar').evaluate((el) => getComputedStyle(el).transitionDuration);
  assert.equal(duration, page.viewportSize().width === 1920 ? '0.18s' : '0s');
}

async function checkTouchTargets(page) {
  for (const name of ['開啟導覽', '搜尋']) {
    const { width, height } = await button(page, name).boundingBox();
    assert.ok(width >= 44 && height >= 44, `${name} ${width}×${height}`);
  }
}

async function navigation(page, width) {
  const sidebar = page.locator('#sidebar');
  const mobile = width <= 960;
  if (width === 390) await checkTouchTargets(page);
  if (mobile) {
    await button(page, '開啟導覽').click();
    await capture(page, 'drawer');
    await page.mouse.click(width - 5, 80);
    await sidebar.waitFor({ state: 'hidden' });
    await button(page, '開啟導覽').click();
  } else {
    await checkRail(page, width >= 1280);
    if (width >= 1280) await button(page, '收合側欄').click();
    await page.reload();
    await page.locator('.task li').first().waitFor();
    await checkRail(page, false);
    await sidebar.getByLabel('專案', { exact: true }).hover();
    await sidebar.locator('nav a:hover span').waitFor();
    await sidebar.getByLabel('專案', { exact: true }).focus();
    await sidebar.locator('nav a:focus span').waitFor();
    await capture(page, 'rail');
    if (width >= 1280) {
      await button(page, '展開側欄').click();
      await page.waitForFunction(() => document.querySelector('#sidebar').offsetWidth === 248);
    }
  }
  const more = button(page, '更多功能');
  await more.click();
  await checkMenu(page);
  await capture(page, 'menu');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Escape');
  assert.equal(await more.evaluate((el) => el === document.activeElement), true);
  await more.click();
  await sidebar.locator('.brand-row').click({ position: { x: 3, y: 3 } });
  assert.equal(await more.getAttribute('aria-expanded'), 'false');
  if (mobile) {
    await page.keyboard.press('Escape');
    await sidebar.waitFor({ state: 'hidden' });
    assert.equal(await button(page, '開啟導覽').evaluate((el) => el === document.activeElement), true);
    await button(page, '開啟導覽').click();
  }
  await sidebar.getByLabel('專案', { exact: true }).click();
}

async function failedLogout(page) {
  const release = Promise.withResolvers();
  const session = '**/v1/admin/session';
  await page.route(session, async (route) => {
    await release.promise;
    await route.fulfill({ status: 503, json: { status: 503 } });
  }, { times: 1 });
  const request = page.waitForRequest(session);
  await button(page, '登出').click();
  assert.equal((await request).method(), 'DELETE');
  assert.ok(await button(page, '登出中…').isDisabled());
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await page.locator('#sidebar').waitFor({ state: 'hidden' });
  release.resolve();
  await button(page, '開啟導覽').click();
  await button(page, '更多功能').click();
  await page.getByRole('alert').filter({ hasText: 'HTTP 503' }).waitFor();
}

/** 下拉選單有清楚的箭頭，並可只用鍵盤選取。 */
async function checkSelect(page, select) {
  const style = await select.evaluate((el) => {
    const { backgroundImage, paddingRight } = getComputedStyle(el);
    return [backgroundImage.includes('linear-gradient'), paddingRight];
  });
  assert.deepEqual(style, [true, '34px']);
  // 觸控裝置使用系統選單，無法由頁面檢查。
  if (await select.evaluate((el) => getComputedStyle(el).appearance !== 'base-select')) return;
  const before = await select.inputValue();
  await select.focus();
  await page.keyboard.press('Space');
  await select.locator('option').first().waitFor();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  assert.notEqual(await select.inputValue(), before);
  await select.selectOption(before);
}

async function business(page, width) {
  const open = async () => {
    if (width <= 960) await button(page, '開啟導覽').click();
  };
  await page.keyboard.press('Control+k');
  await page.locator('.palette input').fill('上游 Agent');
  await page.keyboard.press('Enter');
  await page.locator('tbody').getByText('文件摘要').first().waitFor();
  const search = page.getByRole('searchbox', { name: '搜尋上游 Agent' });
  await search.fill('不存在');
  await page.getByText('沒有符合條件的上游 Agent').waitFor();
  for (const query of [' READER ', '離線', 'demo']) {
    await search.fill(query);
    await page.locator('tbody').getByText('文件摘要').first().waitFor();
  }
  await search.clear();
  await checkSelect(page, page.getByRole('combobox', { name: '狀態', exact: true }));
  await capture(page, 'agents');
  await open();
  await page.getByLabel('Corgi 首頁').click();
  await page.getByRole('heading', { name: '總覽' }).waitFor();
  assert.match(page.url(), /ws=lab&project=demo/);
  await page.getByRole('combobox', { name: '專案' }).selectOption('qa');
  await page.waitForURL(/project=qa/);
  await open();
  await button(page, '更多功能').click();
  if (width === 390) await failedLogout(page);
  await button(page, '登出').click();
  await button(page, '使用管理權杖登入').click();
  await page.locator('[name=token]').fill('demo');
  await button(page, '登入').click();
  await page.locator('.task li').first().waitFor();
  await open();
  await button(page, '更多功能').click();
  assert.equal(await page.getByRole('link', { name: /成員|管理者帳號/ }).count(), 0);
  await capture(page, 'rbac');
}

async function projectSort(page, width) {
  const table = page.getByRole('region', { name: '專案清單' });
  const first = table.locator('tbody tr').first().getByRole('rowheader');
  const cardSort = table.getByRole('combobox', { name: '專案清單排序' });
  const header = table.getByRole('button', { name: '名稱', exact: true });
  const narrow = await table.evaluate(el => el.clientWidth < 640);
  assert.equal(await cardSort.isVisible(), narrow);
  assert.equal(await header.isVisible(), !narrow);
  const names = data.projects.projects.map(p => p.name).sort(new Intl.Collator('zh-TW', { numeric: true }).compare);
  for (const [order, expected] of [['升冪', names[0]], ['降冪', names[1]], ['', project.name]]) {
    if (narrow) await cardSort.selectOption({ label: order ? '名稱（' + order + '）' : '原始順序' });
    else await header.click();
    assert.equal((await first.innerText()).trim(), expected, String(width));
  }
}

/** 直接開啟監控頁：資料量大時仍可讀，且導覽停在目前頁面。 */
async function monitor(page) {
  await page.goto('https://corgi.example/#agent-performance?ws=lab&project=demo');
  await page.reload(); // 關閉前一段留下的手機導覽。
  const main = page.locator('main');
  await main.getByText('44.18 秒').first().waitFor();
  const tab = (name) => main.getByRole('tab', { name, exact: true });
  const shown = main.locator('[role=tabpanel]:visible');
  await tab('比較').focus();
  for (const [key, name] of [['End', '異常提示'], ['ArrowRight', '比較'], ['ArrowLeft', '異常提示'], ['Home', '比較'], ['ArrowRight', '趨勢']]) {
    await page.keyboard.press(key);
    assert.equal(await main.locator('[role=tab][aria-selected=true]:focus').innerText(), name);
    assert.equal(await shown.count(), 1);
  }
  await shown.locator('.mon-chart svg').first().waitFor();
  assert.match(page.url(), /tab%3Dtrend/);
  // 未送出的條件在切換分頁後保留。
  await main.locator('[name=granularity]').selectOption('day');
  await capture(page, 'monitor-trend');
  await tab('異常提示').click();
  assert.equal(await main.locator('[name=granularity]').inputValue(), 'day');
  const tasks = shown.locator('.mon-tasks');
  assert.equal(await tasks.locator('.link').count(), 5);
  await tasks.getByRole('button', { name: '顯示全部' }).click();
  assert.equal(await tasks.locator('.link').count(), 160);
  await tasks.getByRole('button', { name: '收合' }).click();
  assert.equal(await main.locator('.mon-chart svg').count(), 24);
  await capture(page, 'monitor-alerts');
  await tab('比較').click();
  assert.doesNotMatch(await main.innerText(), /incomplete_capacity|unknown/);
  const current = page.locator('#sidebar nav [aria-current]');
  if (await current.isVisible()) {
    const [item, nav] = [await current.boundingBox(), await page.locator('#sidebar nav').boundingBox()];
    assert.ok(item.y >= nav.y - 1 && item.y + item.height <= nav.y + nav.height + 1, '目前頁面不在導覽可視範圍');
  }
  await capture(page, 'monitor');
}

async function run(browser, [width, height]) {
  const page = await browser.newPage({ viewport: { width, height }, reducedMotion: width === 1920 ? 'no-preference' : 'reduce', hasTouch: width === 390 });
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.setDefaultTimeout(4000);
  try {
    await mock(page);
    await login(page);
    await navigation(page, width);
    const link = page.locator('main').getByText(project.name, { exact: true }).first();
    await link.waitFor();
    await projectSort(page, width);
    await capture(page, 'projects');
    await link.click();
    await page.locator('dialog[open]').waitFor();
    await capture(page, 'detail');
    await page.keyboard.press('Escape');
    if (width === 390) {
      await button(page, '搜尋').tap();
      await page.locator('.palette input').waitFor();
      await page.keyboard.press('Escape');
      await page.locator('.palette input').waitFor({ state: 'hidden' });
    }
    await business(page, width);
    await monitor(page);
    assert.deepEqual(errors, []);
    console.log(width, height, 'PASS');
  } catch (err) {
    console.error(width, errors, (await page.locator('body').innerText()).slice(0, 800));
    throw err;
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME, args: ['--disable-gpu', '--disable-background-networking'] });
  try {
    // 各尺寸互不相依，分三組並行以縮短時間。
    const queue = [...sizes];
    await Promise.all([1, 2, 3].map(async () => {
      for (let size; (size = queue.shift());) await run(browser, size);
    }));
    await Promise.all([[1440, 900], [390, 844]].map((size) => checkTheme(browser, ...size, { mock, capture })));
    await Promise.all([[1440, 900], [390, 844]].map((size) => checkLocale(browser, ...size, { mock, capture, known })));
  } finally {
    await browser.close();
  }
})();
