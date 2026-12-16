import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { AdminError, type AdminRequest } from '../api';
import { applyBindings, canApprove, previewBindings, readChildSwitch, toggleChild, type Preview } from './subproject-bindings';
import { SubprojectList } from './subprojects';

const child = { workspaceId: 'demo', id: 'prj_child', revision: 3 };
const change = { name: 'writer', publicationId: 'pub_writer', publicationRevision: 1, enabled: false };
const row = { name: 'writer', requirementId: 'req_writer', requirementRevision: 1, skills: [], enabled: false, missing: [] };
const preview: Preview = {
  projectId: child.id, revision: child.revision, previewHash: 'sha256:' + '1'.repeat(64),
  publications: [{ publicationId: 'pub_writer', publicationRevision: 1, alias: 'compose', agentId: 'writer' }],
  bindings: [{ ...row, proposed: change }, { ...row, name: 'reviewer', requirementId: 'req_reviewer', missing: ['skill'] }],
};

test('SP22 apply pins only the proposed rows and preserves explicit false', async () => {
  const calls: unknown[] = [];
  const request: AdminRequest = async <T,>(path: string, options?: RequestInit) => {
    calls.push([path, options?.method, JSON.parse(String(options?.body))]);
    return (path.endsWith('/apply') ? { ...preview, revision: 4, auditId: 'audit' } : preview) as T;
  };
  const plan = await previewBindings(request, child, [change]);
  const result = await applyBindings(request, child, [change], plan);
  assert.equal(result.auditId, 'audit');
  const body = { projectId: child.id, revision: 3, bindings: [change] };
  assert.deepEqual(calls, [
    ['/workspaces/demo/subproject-bindings/preview', 'POST', body],
    ['/workspaces/demo/subproject-bindings/apply', 'POST', { ...body, previewHash: preview.previewHash }],
  ]);
});

test('SP22 blocks missing resources, mismatched previews and cross-project responses', async () => {
  assert.ok(!canApprove(preview, []));
  assert.ok(!canApprove(preview, [{ ...change, enabled: true }]));
  assert.ok(!canApprove(preview, [{ ...change, publicationRevision: 2 }]));
  assert.ok(!canApprove({ ...preview, bindings: [{ ...row, proposed: change, missing: ['skill'] }] }, [change]));
  const wrong: AdminRequest = async <T,>() => ({ ...preview, projectId: 'other' }) as T;
  await assert.rejects(previewBindings(wrong, child, []), { status: 404 });
  await assert.rejects(readChildSwitch(wrong, child, new AbortController().signal), { status: 404 });
  const never: AdminRequest = async () => assert.fail('unexpected apply');
  await assert.rejects(applyBindings(never, { ...child, revision: 4 }, [change], preview), AdminError);
  await assert.rejects(applyBindings(never, { ...child, id: 'other' }, [change], preview), AdminError);
});

test('SP22 suspension uses the separate availability revision', async () => {
  const request: AdminRequest = async <T,>(path: string, options?: RequestInit) => {
    assert.equal(path, '/workspaces/demo/projects/prj_child/availability');
    if (options?.method === 'PUT') assert.deepEqual(JSON.parse(String(options.body)), { enabled: false, revision: 19 });
    return { projectId: child.id, enabled: !options?.method, revision: 19 } as T;
  };
  const state = await readChildSwitch(request, child, new AbortController().signal);
  assert.equal((await toggleChild(request, child, state)).enabled, false);
});

test('SP22 directory renders six server states and hides restricted controls', () => {
  const rows = ['PENDING_CONFIGURATION', 'AVAILABLE', 'PARTIALLY_AVAILABLE', 'UNAVAILABLE', 'SUSPENDED', 'ARCHIVED']
    .map(status => ({ ...child, status, id: status, parentProjectId: 'P', externalProjectId: 'ext', name: 'Demo',
      accessClient: 'client', createdAt: '2026-01-01T00:00:00Z', lastUsedAt: null, configured: 1, available: 1, total: 2 }));
  const html = renderToStaticMarkup(<SubprojectList rows={rows} locked={false} />);
  for (const label of ['待配置', '全部可用', '部分可用', '不可用', '已暫停', '已封存', '無權配置子專案']) {
    assert.ok(html.includes(label));
  }
  assert.ok(!html.includes('配置與啟停'));
  const editable = renderToStaticMarkup(<SubprojectList rows={rows} locked={false} configure={() => {}} />);
  assert.equal(editable.match(/配置與啟停/g)?.length, 5);
});
