import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { DistributionTable } from './Comparison';
import { duration, missingReason, reasonText } from './format';
import { TaskLinks } from './Insights';
import type { Breakdown } from './types';

test('耗時依大小換算單位，進位後不出現 60 秒，缺值與零分開', () => {
  const cases: [number | null | undefined, string][] = [
    [null, '無資料'], [undefined, '無資料'], [0, '0 ms'], [390, '390 ms'], [44176.28, '44.18 秒'],
    [59994, '59.99 秒'], [59996, '1 分'], [119600, '2 分'], [511020, '8 分 31 秒'], [3600000, '1 小時'],
    [7500000, '2 小時 5 分'], [90000000, '1 天 1 小時'],
  ];
  for (const [value, text] of cases) assert.equal(duration(value), text, String(value));
});

test('已知代碼顯示中文，未知代碼保留原文', () => {
  assert.equal(reasonText('execution_timeout'), '執行逾時');
  assert.equal(reasonText('agent_error'), 'agent_error');
  assert.equal(reasonText(), '');
  assert.doesNotMatch(missingReason('incomplete_capacity'), /_/);
  assert.equal(missingReason('new_code'), 'new_code');
});

test('異常提示先列五筆任務並標示總數', () => {
  const tasks = Array.from({ length: 160 }, (_, i) => ({ workspaceId: 'w', projectId: 'p', taskId: 't' + i }));
  const html = renderToStaticMarkup(<TaskLinks tasks={tasks} open={() => {}} />);
  assert.equal(html.match(/class="link"/g)?.length, 5);
  assert.match(html, /160 筆/);
  assert.match(html, /顯示全部/);
  assert.doesNotMatch(renderToStaticMarkup(<TaskLinks tasks={tasks.slice(0, 5)} open={() => {}} />), /顯示全部/);
});

test('使用分布每頁十筆', () => {
  const rate = { numerator: 1, denominator: 1, value: 1 };
  const items = Array.from({ length: 11 }, (_, i) => ({
    agent: { workspaceId: 'w', sourceProjectId: 'p', agentId: 'a' + i },
    versions: { agent: '1', skill: 'unknown', harness: '' },
    current: { attempts: 1, agent: { success: rate } },
  })) as Breakdown[];
  const html = renderToStaticMarkup(<DistributionTable items={items} />);
  assert.equal(html.match(/scope="row"/g)?.length, 10);
  assert.match(html, /1 \/ 未知 \/ 未知/);
});
