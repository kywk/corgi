import test from 'node:test';
import assert from 'node:assert/strict';
import { renderToStaticMarkup } from 'react-dom/server';
import { DataTable, sortedRows } from './DataTable';

test('only the first 50 rows render, with actions limited to sortable columns in the header', () => {
  const rows = Array.from({ length: 51 }, (_, i) => String(i + 1));
  const html = renderToStaticMarkup(
    <DataTable caption="測試清單" rows={rows} rowKey={String} rowName={String} columns={[
      { key: 'id', label: '編號', render: String, sort: Number },
      { key: 'name', label: '名稱', render: (id) => '名稱' + id },
    ]} />,
  );
  assert.equal(html.match(/scope="row"/g)?.length, 50);
  assert.match(html, /名稱50</);
  assert.doesNotMatch(html, /名稱51</);
  assert.equal(html.match(/class="sort"/g)?.length, 1);
  assert.match(html, /下一頁/);
});

test('natural sorting extracts one key per row and preserves equal keys and the input', () => {
  const rows = ['專案10', '專案2', '專案02'];
  let calls = 0;
  const ascending = sortedRows(rows, (name) => { calls++; return name; }, false);
  assert.equal(calls, rows.length);
  assert.deepEqual(ascending, ['專案2', '專案02', '專案10']);
  assert.deepEqual(rows, ['專案10', '專案2', '專案02']);
  assert.deepEqual(sortedRows([2, -1, 10], Number, true), [10, 2, -1]);
});
