const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { resolve } = require('node:path');
const { buildSync } = require('esbuild');
const { chromium, webkit } = require('playwright');

const root = resolve(__dirname, '..');
const script = buildSync({
  stdin: { resolveDir: root, loader: 'tsx', contents: `
    import { useState } from 'react';
    import { createRoot } from 'react-dom/client';
    import { Stepper, Status, ChangeSummary, SortableList } from './src';
    function Demo() {
      const [items, setItems] = useState(['甲','乙','丙'].map(id => ({ id, label: id })));
      const [current, setCurrent] = useState('a');
      return <>
        <Stepper current={current} steps={[
          { id:'a', label:'建立', complete:true },
          { id:'b', label:'測試', complete:false, onSelect:() => setCurrent('b') },
          { id:'c', label:'發布', complete:false, blockedReason:'等待覆核', onSelect:() => setCurrent('c') },
        ]}/>
        <Status label="未知" detail="尚無樣本" />
        <ChangeSummary target="範例" scope="測試" impact="清除上限" review="需覆核"
          changes={[{id:'quota', label:'上限', before:0, after:'未設定'}]}/>
        <SortableList items={items} label="順序" onChange={setItems}
          moveError={(item,to) => item.id === '丙' && to === 1 ? '不可移至第二位' : undefined}/>
      </>;
    }
    createRoot(document.body).render(<Demo/>);
  ` },
  bundle: true, write: false, jsx: 'automatic',
}).outputFiles[0].text;

async function check(engine) {
  const browser = await engine.launch();
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(3000);
    await page.setContent('<!doctype html><html lang="zh-Hant"><body class="ag-ui ag-console"></body></html>');
    for (const file of ['styles.css', '../../admin/src/styles.css']) {
      await page.addStyleTag({ content: readFileSync(resolve(root, file), 'utf8') });
    }
    await page.addScriptTag({ content: script });
    const button = name => page.getByRole('button', { name, exact: true });
    await button('2. 測試').press('Enter');
    assert.match(await page.locator('[aria-current=step]').innerText(), /測試/);
    assert.equal(await button('3. 發布').count(), 0);
    assert.match(await page.locator('.ag-stepper').innerText(), /已完成 1 \/ 3/);
    assert.match(await page.locator('.ag-status').innerText(), /未知/);
    assert.deepEqual(await page.locator('dd').allTextContents(), ['變更前 0', '變更後 未設定']);
    for (const width of [1366, 1100, 390, 320]) {
      await page.setViewportSize({ width, height: 800 });
      const heights = await page.locator('button').evaluateAll(nodes => nodes.map(n => n.getBoundingClientRect().height));
      console.log(engine.name(), width, heights);
      assert.equal(new Set(heights).size, 1);
      assert.ok(heights[0] >= (width <= 390 ? 44 : 38));
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    }
    const rows = page.locator('.ag-sort li');
    const status = page.locator('.ag-sort [role=status]');
    async function expectOrder(order, focus) {
      assert.deepEqual(await rows.locator('span').allTextContents(), [...order].map((id,i) => (i+1)+'. '+id));
      assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-label')), focus);
    }
    await button('下移甲').press('ArrowDown');
    await expectOrder('乙甲丙', '下移甲');
    assert.match(await status.innerText(), /第 2 位/);
    await button('上移甲').click();
    await expectOrder('甲乙丙', '上移甲');
    await button('上移丙').press('Enter');
    assert.match(await status.innerText(), /不可移至第二位/);
    await expectOrder('甲乙丙', '上移丙');
    await page.setViewportSize({ width: 1100, height: 800 });
    // Exercise cancellation and invalid targets without relying on OS drag timing.
    const transfer = await page.evaluateHandle(() => new DataTransfer());
    const drag = (index, event) => rows.nth(index).dispatchEvent(event, { dataTransfer: transfer });
    await drag(2, 'dragstart');
    await drag(1, 'dragover');
    await page.locator('[data-drop=invalid]').waitFor();
    assert.match(await status.innerText(), /不可移至第二位/);
    await drag(1, 'drop');
    await expectOrder('甲乙丙', '上移丙');
    await drag(0, 'dragstart');
    await drag(1, 'dragover');
    await page.locator('[data-drop=valid]').waitFor();
    assert.match(await status.innerText(), /放開.*第 2 位/);
    await page.keyboard.press('Escape');
    await drag(1, 'drop');
    await expectOrder('甲乙丙', '上移甲');
    assert.match(await status.innerText(), /已取消/);
    await rows.first().dragTo(rows.nth(1), { sourcePosition: { x: 15, y: 20 } });
    await expectOrder('乙甲丙', '上移甲');
    assert.match(await status.innerText(), /第 2 位/);
  } finally {
    await browser.close();
  }
}
check(chromium).then(() => check(webkit)).catch(error => { console.error(error); process.exitCode = 1; });
