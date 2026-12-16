import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest, AdminSession } from '../api';
import { loginReturn, parseRoute } from '../routes';
import { entryHref, pageAllowed } from '../workbench/workbench-access';
import { TransferRow } from './transfer-inbox';
import { arrivals, decide, decisions, proposal, readArrival, readTransfers, type Decision, type Transfer } from './transfers';

const signal = new AbortController().signal;
const options = { epoch: 1, revision: 7, runningTasks: 3, requirements: 2, targets: ['B', 'C'], canAcceptImmediately: ['B'] };
const row: Transfer = { transferId: 'tx', sourceWorkspaceId: 'A', targetWorkspaceId: 'B', projectId: 'child',
  status: 'pending', reason: 'handoff', decisionReason: '', epoch: 1, revision: 7, runningTasks: 3, requirements: 2 };
const accepted: Transfer = { ...row, status: 'accepted', decisionReason: 'ready' };

test('SP43 workspace-only route requires an active named admin, independent of local parent visibility', () => {
  const session: AdminSession = {
    actor: { kind: 'human', id: 'operator' }, workspaces: [{ id: 'B', project_ids: [] }],
    assignments: [{ id: 'admin', role: 'workspace admin', revision: 1, scope: { workspace_id: 'B' }, actions: ['project.write'] }],
  };
  const href = entryHref('transfers', { workspace_id: 'B', project_id: 'child' });
  assert.equal(href, '#transfers?workspace_id=B');
  assert.equal(loginReturn(parseRoute(href.slice(1) + '&focus=tx&reason=private')), href + '&focus=tx');
  for (const path of ['transfers', 'transfers?workspace_id=B&project_id=P', 'transfers/id?workspace_id=B']) {
    assert.ok(parseRoute(path).notFound);
  }
  const allowed = (user: AdminSession) => pageAllowed('transfers', user, { workspace_id: 'B' }, '', '', true);
  assert.ok(allowed(session));
  assert.ok(!allowed({ ...session, actor: { kind: 'token', id: 'service' } }));
  assert.ok(!allowed({ ...session, actor: { kind: 'human', id: '' } }));
  for (const change of [{ role: 'superadmin' as const }, { role: 'business manager' as const }, { revoked_at: 'today' },
    { scope: { workspace_id: 'A' } }, { scope: { workspace_id: 'B', project_id: 'P' } }, { actions: ['settings.read'] }]) {
    assert.ok(!allowed({ ...session, assignments: [{ ...session.assignments[0], ...change }] }));
  }
});

test('SP43 proposal retries the same payload with the original key and constrains immediate acceptance', async () => {
  const calls: { body: unknown; key: string | null }[] = [];
  const request: AdminRequest = async <T,>(path: string, init?: RequestInit) => {
    assert.equal(path, '/workspaces/A/projects/child/transfers');
    assert.equal(init?.method, 'POST');
    calls.push({ key: new Headers(init.headers).get('Idempotency-Key'), body: JSON.parse(String(init.body)) });
    if (calls.length === 1) throw new Error('lost response');
    return (calls.length === 2 ? row : accepted) as T;
  };
  const send = proposal(request, 'A', 'child');
  await assert.rejects(send(options, 'C', 'move', true), { status: 400 });
  await assert.rejects(send(options, 'B', ' ', false), { status: 400 });
  await assert.rejects(send(options, 'B', 'handoff', false), /lost response/);
  await send(options, 'B', ' handoff ', false);
  await send(options, 'B', 'handoff', true);
  assert.ok(calls[0].key);
  assert.deepEqual(calls[0], calls[1]);
  assert.notEqual(calls[1].key, calls[2].key);
  assert.deepEqual(calls[2].body, { targetWorkspaceId: 'B', reason: 'handoff', epoch: 1, revision: 7, acceptImmediately: true });
});

test('SP43 source can cancel, target can accept or reject, history has no decision fields', async () => {
  for (const decision of Object.keys(decisions) as Decision[]) {
    const source = decision === 'cancel';
    const workspace = source ? 'A' : 'B';
    const request: AdminRequest = async <T,>(path: string, init?: RequestInit) => {
      assert.equal(path, '/workspaces/' + workspace + '/transfers/tx/' + decision);
      assert.equal(init?.method, 'POST');
      assert.deepEqual(JSON.parse(String(init.body)), { revision: 7, epoch: 1, reason: 'review' });
      return { ...row, status: decisions[decision], decisionReason: 'review' } as T;
    };
    const done = await decide(request, workspace, row, decision, ' review ');
    await assert.rejects(decide(request, source ? 'B' : 'A', row, decision, 'review'), { status: 404 });
    await assert.rejects(decide(request, workspace, done, decision, 'review'), { status: 400 });
    const render = (item: Transfer) => renderToStaticMarkup(<TransferRow request={request} workspace={workspace} row={item}
      onAccessLost={() => {}} refresh={() => {}} locked={false} focused={false} />);
    const html = render({ ...row, ...{ credential: 'never-display' } });
    assert.match(html, /受影響需求 2 項 · 執行中任務 3 件/);
    assert.doesNotMatch(html, /never-display/);
    assert.equal(html.includes('接受移轉') && html.includes('拒絕移轉'), !source);
    assert.equal(html.includes('取消移轉'), source);
    assert.doesNotMatch(render(done), /textarea|<button/);
  }
});

test('SP43 rejects mixed scopes and selects only the latest accepted epoch, even on return', async () => {
  const back: Transfer = { ...accepted, transferId: 'return', epoch: 2, sourceWorkspaceId: 'B', targetWorkspaceId: 'A' };
  const rows = [{ ...row, status: 'cancelled' as const, epoch: 3 }, back, accepted];
  const request: AdminRequest = async <T,>() => ({ transfers: rows }) as T;
  await assert.rejects(readTransfers(request, 'C', signal), { status: 404 });
  assert.deepEqual(arrivals(await readTransfers(request, 'B', signal), 'B'), []);
  assert.deepEqual(arrivals(rows, 'A'), [back]);
  assert.deepEqual(arrivals([accepted, { ...back, status: 'rejected' }], 'B'), [accepted]);
});

test('SP43 reconfiguration reads the current child revision directly and refuses stale epochs', async () => {
  const calls: string[] = [];
  let epoch = 2;
  const request: AdminRequest = async <T,>(path: string, init?: RequestInit) => {
    calls.push(path);
    if (path.endsWith('/transfers')) return { ...options, epoch, revision: 11 } as T;
    assert.deepEqual(JSON.parse(String(init?.body)), { projectId: 'child', revision: 11, bindings: [] });
    return { projectId: 'child', revision: 11, bindings: [{ enabled: true }, { enabled: false }] } as T;
  };
  const data = await readArrival(request, 'B', accepted, true, signal);
  assert.deepEqual(data.preview?.bindings.map(item => item.enabled), [true, false]);
  assert.deepEqual(calls, ['/workspaces/B/projects/child/transfers', '/workspaces/B/subproject-bindings/preview']);
  epoch = 4;
  await assert.rejects(readArrival(request, 'B', accepted, true, signal), { status: 409 });
  await assert.rejects(readArrival(request, 'A', accepted, true, signal), { status: 404 });
  assert.equal(calls.length, 3);
});
