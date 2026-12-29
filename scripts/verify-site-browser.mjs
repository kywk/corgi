// Serve the built site locally, then pass its URL. Requires Playwright and Chrome.
import assert from 'node:assert/strict';
import { chromium } from 'playwright';

const url = new URL(process.argv[2]);
assert(['localhost', '127.0.0.1'].includes(url.hostname));
const browser = await chromium.launch({ channel: 'chrome' });
try {
  for (const width of [1440, 961, 390, 320]) {
    const page = await browser.newPage({ viewport: { width, height: 844 }, reducedMotion: 'reduce', hasTouch: width < 500 });
    const errors = [];
    page.on('pageerror', (error) => errors.push(error.message));
    page.on('request', (request) => {
      if (new URL(request.url()).pathname.startsWith('/v1/')) errors.push(request.url());
    });
    page.setDefaultTimeout(5000);
    await page.goto(url.href);
    const frame = page.frameLocator('#preview iframe');
    const heading = (name) => frame.getByRole('heading', { name, exact: true, level: 1 }).waitFor();
    await heading('總覽');
    for (const locale of ['en', 'zh-TW']) {
      if (width <= 960) await page.click('#nav-toggle');
      await page.click(`[data-locale="${locale}"]`);
      if (width <= 960) await page.keyboard.press('Escape');
      const styles = await page.evaluate(() => {
        const css = (selector) => getComputedStyle(document.querySelector(selector));
        const box = (selector) => document.querySelector(selector).getBoundingClientRect();
        const type = (selector) => [parseFloat(css(selector).fontSize), Number(css(selector).fontWeight)];
        return {
          width: document.documentElement.scrollWidth, header: box('.bar').height,
          content: box('.hero-grid').width, mark: box('.brand img').width,
          types: ['body', '.brand', 'h1', '.hero-lead', 'h2', 'h3', '.nav-links a', '.locale-btn',
            '.button-lg', '.copy', '.code-card-head', 'code', '[role=tab]'].map(type),
          underline: css('[aria-selected=true]').borderBottomWidth,
        };
      });
      assert.deepEqual(styles, {
        width, header: 64, content: Math.min(width - 48, 1280), mark: 34,
        types: [[14, 400], [20, 750], [Number(Math.min(42.4, Math.max(28, 19.2 + width * .02)).toFixed(2)), 700],
          [15.68, 400], [Number(Math.min(27.2, Math.max(20.8, 16.8 + width * .009)).toFixed(3)), 700],
          [16, 700], [14, 600], [12, 600], [14, 600], [14, 600], [12, 400], [13, 400], [14.4, 600]],
        underline: '3px',
      });
    }
    await frame.locator('select[aria-label="專案"]').selectOption('prj_qa');
    await page.focus('#tab-overview');
    for (const [key, name] of [['ArrowRight', '上游 Agent'], ['End', '任務歷程'], ['ArrowLeft', '即時監控'],
      ['Home', '總覽'], ['ArrowRight', '上游 Agent'], ['ArrowRight', '雙人覆核']]) {
      await page.keyboard.press(key);
      await heading(name);
      assert.equal(await page.locator('[role=tab][aria-selected=true]:focus').innerText(), name);
      assert.equal(await frame.locator('select[aria-label="專案"]').inputValue(), 'prj_qa');
      assert(await frame.locator('html').evaluate((el) => el.scrollWidth <= el.clientWidth));
    }
    const approve = frame.getByRole('button', { name: '核准', exact: true });
    await approve.first().click();
    const dialog = frame.getByRole('dialog');
    await dialog.getByRole('textbox').fill('合成資料測試');
    await dialog.getByRole('button', { name: '核准' }).click();
    await dialog.waitFor({ state: 'hidden' });
    await approve.nth(1).waitFor({ state: 'detached' });
    await page.click('#tab-agents');
    await heading('上游 Agent');
    await page.click('#tab-reviews');
    await heading('雙人覆核');
    await approve.first().waitFor();
    assert.equal(await approve.count(), 1);
    await page.click('[data-reset-preview]');
    await approve.nth(1).waitFor();
    await page.click('#workbench a[href="./demo/"]');
    await page.locator('#demo-identity').waitFor();
    assert.deepEqual(errors, []);
    await page.close();
    console.log(`Passed at ${width}px`);
  }
} finally {
  await browser.close();
}
