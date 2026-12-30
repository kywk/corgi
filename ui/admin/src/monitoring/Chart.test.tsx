import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { Chart, nearest } from './Chart';
import { Status } from './Common';
import type { Meta } from './types';

const meta: Meta = {
  scope: {},
  timezone: 'UTC',
  window: { start: '2026-01-01T00:00:00Z', end: '2026-01-02T00:00:00Z' },
  unit: 'task',
  timeBasis: 'acceptedAt',
  updatedAt: '2026-01-02T00:00:00Z',
};

test('次要面板平時不重複更新時間，失敗或資料不完整時才列出', () => {
  const show = (data: Meta, error?: unknown) =>
    renderToStaticMarkup(<Status secondary result={{ data: { meta: data }, error, retry() {} }} />);
  assert.equal(show(meta), '');
  assert.match(show({ ...meta, missingReason: 'incomplete_capacity' }), /最後更新/);
  assert.match(show(meta, '讀取失敗'), /重試[\s\S]*最後更新/);
});

test('指標位置對應最近的時間桶，超出圖面取頭尾', () => {
  assert.deepEqual([-1, 0, 0.49, 0.51, 1, 2].map((ratio) => nearest(ratio, 3)), [0, 0, 1, 1, 2, 2]);
  assert.equal(nearest(0.7, 1), 0);
});

test('趨勢的最大值不貼齊上緣，缺漏的時間桶保留斷點', () => {
  const html = renderToStaticMarkup(
    <Chart name="甲" values={[10, null, 10, 5]} max={10} times={['a', 'b', 'c', 'd']} format={(v) => String(v)} />,
  );
  assert.match(html, /甲 · 期末 5/);
  assert.match(html, /M2,8 {2}M/);
});
