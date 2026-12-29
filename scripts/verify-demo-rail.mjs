import assert from 'node:assert/strict';
import { join } from 'node:path';
import rail from '../ui/admin/scripts/rail.cjs';

async function checkRole(page, url, role) {
  await page.goto(new URL('./demo/', url).href);
  await page.selectOption('#demo-identity', role);
  await page.getByRole('button', { name: '登入', exact: true }).click();
  await page.getByRole('heading', { name: '總覽', exact: true, level: 1 }).waitFor();
  await page.locator('.task li').first().waitFor();
  const toggle = page.locator('.topbar [aria-controls="sidebar"]');
  const more = page.getByRole('button', { name: '更多功能' });
  const menu = page.locator('.utilities');
  const shot = async name => {
    if (process.env.SCREENS && role === 'superadmin') {
      await page.screenshot({ path: join(process.env.SCREENS, name + '.png') });
    }
  };
  for (const expanded of [true, false]) {
    await page.mouse.move(1000, 60);
    await rail.checkRail(page, expanded);
    await shot(expanded ? 'open' : 'collapsed');
    if (!expanded) {
      for (const selector of ['.brand', 'nav [aria-current]', '.more > button']) {
        const item = page.locator('#sidebar ' + selector);
        assert.ok(await item.getAttribute('aria-label'));
        await item.hover();
        await item.locator('span').waitFor();
        await page.mouse.move(1000, 60);
        await item.press('Tab');
        await page.keyboard.press('Shift+Tab');
        await item.locator('span').waitFor();
      }
    }
    await more.click();
    await rail.checkMenu(page);
    for (const region of ['#sidebar nav', '.utilities']) {
      const links = page.locator(region);
      assert.equal(await links.getByText('成員', { exact: true }).count(), Number(role !== 'audit'));
      assert.equal(await links.getByText('管理者帳號', { exact: true }).count(), Number(role === 'superadmin'));
    }
    if (expanded) await shot('menu');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Escape');
    await menu.waitFor({ state: 'hidden' });
    assert.ok(await more.evaluate(el => document.activeElement === el));
    await page.setViewportSize({ width: 1440, height: 280 });
    await more.press('Enter');
    await rail.checkMenu(page);
    await page.mouse.click(1000, 60);
    await menu.waitFor({ state: 'hidden' });
    await page.setViewportSize({ width: 1440, height: 900 });
    await toggle.press('Enter');
  }
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "開啟導覽" }).press("Enter");
  await page.locator('dialog#sidebar[open]').waitFor();
  await more.click();
  await rail.checkMenu(page);
  await page.keyboard.press('Escape');
  await menu.waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');
  await page.locator('#sidebar').waitFor({ state: 'hidden' });
  assert.ok(await toggle.evaluate(el => document.activeElement === el));
}

export async function verifyDemoRail(browser, url) {
  for (const role of ['superadmin', 'workspace admin', 'audit']) {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, reducedMotion: 'reduce' });
    page.setDefaultTimeout(5000);
    try {
      await checkRole(page, url, role);
      console.log('Demo rail passed', role);
    } finally {
      await page.close();
    }
  }
}
