import assert from 'node:assert/strict';
import test from 'node:test';
import { pagesFor } from '../pages';
import { endpoint, type Operation } from '../api';
import { answer, DemoProblem, sessionFor } from './routes';

const values = {
  workspaceId: 'ws_ops', projectId: 'prj_alpha', agentId: 'agt_orch', resourceId: 'res_pdf', revision: 2, id: 'sub_evt_01',
};
const ask = (method: string, path: string, role: Parameters<typeof answer>[2] = 'superadmin') =>
  answer(method, new URL(path, 'https://demo.example'), role);

test('示範環境的每個清單頁都有資料', () => {
  for (const page of pagesFor(sessionFor('superadmin'))) {
    if (!('list' in page)) continue;
    const reply = ask('GET', endpoint(page.list as Operation, values)) as Record<string, unknown>;
    assert.ok(Object.values(reply).some((value) => Array.isArray(value) && value.length), page.slug);
  }
});

test('示範 Agent 的槽位不超過上限，監控歷程預設依受理時間', () => {
  const { items } = ask('GET', endpoint('listUpstreamAgents', values)) as { items: { capacity: number; availableSlots: number }[] };
  for (const item of items) assert.ok(item.availableSlots <= item.capacity);
  const { meta } = ask('GET', '/v1/admin/monitoring/tasks') as { meta: { timeBasis: string } };
  assert.equal(meta.timeBasis, 'acceptedAt');
});

test('示範角色沿用權限限制，核准後改變覆核狀態', () => {
  assert.throws(() => ask('GET', '/v1/admin/users', 'workspace admin'), DemoProblem);
  const reviews = '/v1/admin/workspaces/ws_ops/projects/prj_alpha/reviews';
  ask('POST', reviews + '/rev_01/approve');
  const { items } = ask('GET', reviews) as { items: { reviewId: string; status: string }[] };
  assert.equal(items.find((item) => item.reviewId === 'rev_01')?.status, 'approved');
});
