const assert = require('node:assert/strict');

async function checkRail(page, expanded) {
  const width = expanded ? 248 : 68;
  const toggle = page.locator('.topbar > [aria-controls="sidebar"]:first-child');
  assert.equal(await toggle.getAttribute('aria-expanded'), String(expanded));
  const name = expanded ? '收合側欄' : '展開側欄';
  assert.ok(await toggle.and(page.getByRole('button', { name, exact: true })).isVisible());
  assert.equal((await page.locator('#sidebar').boundingBox()).width, width);
  assert.equal((await page.locator('.topbar').boundingBox()).height, 64);
  assert.deepEqual(await toggle.boundingBox(), { x: width + 20, y: 14, width: 36, height: 36 });
  assert.deepEqual(await toggle.evaluate(el => {
    const s = getComputedStyle(el);
    return [s.borderWidth, s.borderColor, s.borderRadius, s.backgroundColor];
  }), ['1px', 'rgb(223, 229, 236)', '8px', 'rgb(255, 255, 255)']);
  const svg = toggle.locator('svg');
  assert.deepEqual(await svg.boundingBox(), { x: width + 27, y: 21, width: 22, height: 22 });
  assert.deepEqual(await svg.evaluate(el =>
    ['aria-hidden', 'width', 'height', 'viewBox', 'fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin'].map(k => el.getAttribute(k))),
    ['true', '22', '22', '0 0 24 24', 'none', 'currentColor', '1.8', 'round', 'round']);
  assert.equal(await svg.locator(':scope > *').count(), 1);
  assert.equal(await svg.locator('path').getAttribute('d'), expanded
    ? 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m6-12-3 3 3 3'
    : 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m4-12 3 3-3 3');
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
