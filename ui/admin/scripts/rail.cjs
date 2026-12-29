const assert = require('node:assert/strict');

async function checkRail(page, expanded) {
  const width = expanded ? 248 : 68;
  const toggle = page.locator('.topbar > [aria-controls="sidebar"]:first-child');
  assert.equal(await toggle.getAttribute('aria-expanded'), String(expanded));
  assert.equal(await toggle.getAttribute('aria-label'), expanded ? '收合側欄' : '展開側欄');
  assert.equal((await page.locator('#sidebar').boundingBox()).width, width);
  assert.equal((await page.locator('.topbar').boundingBox()).height, 64);
  assert.deepEqual(await toggle.boundingBox(), { x: width + 20, y: 14, width: 36, height: 36 });
  assert.deepEqual(await toggle.evaluate(el => {
    const s = getComputedStyle(el);
    return [s.borderWidth, s.borderColor, s.borderRadius, s.backgroundColor];
  }), ['1px', 'rgb(223, 229, 236)', '8px', 'rgb(255, 255, 255)']);
  const svg = toggle.locator('svg');
  assert.deepEqual(await svg.boundingBox(), { x: width + 28, y: 22, width: 20, height: 20 });
  assert.deepEqual(await svg.evaluate(el =>
    ['viewBox', 'fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin'].map(k => el.getAttribute(k))),
    ['0 0 20 20', 'none', 'currentColor', '1.6', 'round', 'round']);
  assert.equal(await svg.locator('rect[x="3"][y="4"][width="14"][height="12"][rx="2"]').count(), 1);
  assert.equal(await svg.locator('path').getAttribute('d'), 'M7.5 4v12');
  assert.deepEqual(await page.locator('.brand img').evaluate(el => {
    const s = getComputedStyle(el);
    return [el.naturalWidth > 0, s.borderWidth, s.boxShadow, s.backgroundColor];
  }), [true, '0px', 'none', 'rgba(0, 0, 0, 0)']);
  assert.ok(await page.locator('#sidebar nav [aria-current="page"] svg').isVisible());
}

async function checkMenu(page) {
  const rail = await page.locator('#sidebar').boundingBox();
  const trigger = await page.locator('.more > button').boundingBox();
  const menu = page.locator('.utilities');
  await menu.waitFor();
  const box = await menu.boundingBox();
  const { width, height } = page.viewportSize();
  assert.ok(box.y >= 0 && box.y + box.height <= height && box.x + box.width <= width);
  if (rail.width === 68) {
    assert.ok(box.x > rail.width && box.width === 220);
  } else {
    assert.equal(box.x, 14);
    assert.equal(box.width, rail.width - 28);
    assert.equal(box.x, trigger.x);
    assert.equal(box.width, trigger.width);
  }
  if (height <= 300) {
    assert.ok(await menu.evaluate(el => {
      el.scrollTop = el.scrollHeight;
      return el.scrollTop > 0;
    }));
  }
}

module.exports = { checkRail, checkMenu };
