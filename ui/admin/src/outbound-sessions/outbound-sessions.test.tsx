import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { readAttemptTrace, readConnection, readPools } from './outbound-sessions';
import type { WorkerPool } from './outbound-sessions';
import { AttemptWorker, ConnectionSummary, ProviderCredentials, WorkerPools } from './outbound-sessions-view';

// 以 npm test（工作目錄 ui/admin）執行；fixture 由 OS01 維護，這裡只讀取。
const fixture = (name: string) => JSON.parse(readFileSync(`../../contracts/fixtures/node-sessions/${name}.json`, 'utf8'));
const pools = fixture('manager-pools');
const providers = fixture('provider-calls');

const outbound = providers.provider_config.response_fields;
const inbound = providers.provider_config.inbound_defaults;
const registered: WorkerPool[] = pools.register.request.worker_pools;
// 5 + 1 派工情境：claude 2 件、codex 1 件使用中。
const busy = pools.scenarios?.at?.(-1)?.expected?.by_pool ?? { claude: 2, codex: 1 };
const withBusy = registered.map(pool => ({ ...pool, busy: busy[pool.pool_id] ?? 0 }));

test('Provider outbound 回應顯示連線狀態、傳輸、最後連線時間與 epoch', () => {
  assert.deepEqual(readConnection(outbound), {
    supported: true, state: 'connected', transport: 'websocket', lastSeenAt: '2026-12-08T03:00:30Z', epoch: 7,
  });
  const html = renderToStaticMarkup(<ConnectionSummary source={outbound} />);
  for (const text of ['已連線', 'WebSocket', 'Epoch', '7', '2026-12-08T03:00:30Z']) assert.match(html, new RegExp(text));
});

test('inbound Provider 為未連線且其餘欄位為 null，不顯示假資料', () => {
  const view = readConnection(inbound);
  assert.equal(view.state, 'disconnected');
  assert.equal(view.transport, undefined);
  assert.equal(view.epoch, undefined);
  const html = renderToStaticMarkup(<ConnectionSummary source={inbound} />);
  assert.match(html, /未連線/);
  assert.doesNotMatch(html, /WebSocket/);
});

test('節點回應（管理端節點投影）：長輪詢與 session_epoch 可讀', () => {
  const node = { connection_state: 'connected', transport: 'long_poll', last_seen_at: '2026-12-08T03:01:00Z', session_epoch: 4 };
  assert.equal(readConnection(node).epoch, 4);
  assert.match(renderToStaticMarkup(<ConnectionSummary source={node} />), /長輪詢/);
  assert.equal(readConnection({ connection_state: 'disconnected', transport: null, last_seen_at: null, session_epoch: null }).epoch, undefined);
});

test('Manager 節點顯示各 Worker 群組使用中／上限', () => {
  const html = renderToStaticMarkup(<WorkerPools pools={withBusy} />);
  assert.match(html, /claude/);
  assert.match(html, /<strong>2<\/strong>／3/);
  assert.match(html, /<strong>1<\/strong>／2/);
  assert.match(html, /claude-opus-5-5/);
  assert.doesNotMatch(html, /已滿/);
});

test('群組滿載標示已滿；busy 缺席時只顯示上限而非 0', () => {
  assert.equal(readPools([{ pool_id: 'a', capacity: 2, busy: 2 }])[0]?.full, true);
  assert.match(renderToStaticMarkup(<WorkerPools pools={[{ pool_id: 'a', capacity: 2, busy: 2 }]} />), /已滿/);
  const html = renderToStaticMarkup(<WorkerPools pools={registered} />);
  assert.match(html, /上限 3/);
  assert.doesNotMatch(html, /<strong>0<\/strong>/);
});

test('attempt 詳情顯示 Worker 群組、編號與模型', () => {
  const trace = pools.attempt_trace;
  assert.deepEqual(readAttemptTrace(trace), { pool: 'claude', slot: 0, model: 'claude-opus-5-5' });
  const html = renderToStaticMarkup(<AttemptWorker attempt={trace} />);
  assert.match(html, /Worker 群組/);
  assert.match(html, /claude/);
  assert.match(html, /Worker 編號<\/dt><dd>0</);
  assert.match(html, /claude-opus-5-5/);
});

test('Provider 憑證面板：核發／輪替／撤銷表單，不顯示或預填 token，且不開放 mtls', () => {
  const api = { issue: async () => { throw new Error('unused'); }, rotate: async () => { throw new Error('unused'); }, revoke: async () => {} };
  const html = renderToStaticMarkup(<ProviderCredentials api={api} providerId="boreal" />);
  for (const text of ['核發 bearer 憑證', '輪替', '確認撤銷', '憑證 ID']) assert.match(html, new RegExp(text));
  assert.match(html, /max="604800"/);
  assert.doesNotMatch(html, /issued-once|<code class="admin-token-value"|value="mtls"/);
});

test('token 只存在於元件 state：原始碼不寫入任何瀏覽器儲存體或網址', () => {
  for (const file of ['src/outbound-sessions/outbound-sessions-view.tsx', 'src/providers/providers.tsx', 'src/workbench/workbench-api.ts']) {
    assert.doesNotMatch(readFileSync(file, 'utf8'), /localStorage|sessionStorage|indexedDB|document\.cookie/, file);
  }
});
