import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest } from '../api';
import { subprojectAdmin } from './subproject-admin';
import { approved, failedItems, mergeResults, validateBatch, type Item } from './subproject-batch';
import { applyBindings, previewBindings } from './subproject-bindings';
import { independentSources } from './subproject-editor';
import { impactLabel, type Grant } from './subproject-management';
import type { Subproject } from './subproject-policy';
import { SubprojectList } from './subprojects';

const scope = { workspace_id: 'demo', project_id: 'parent' };
const child: Subproject = {
  workspaceId: 'demo', parentProjectId: 'parent', id: 'child', externalProjectId: 'WS-01',
  name: 'Demo', status: 'AVAILABLE', revision: 7, configured: 1, total: 1, available: 1,
  createdAt: '2026-01-01T00:00:00Z', lastUsedAt: null, accessClient: 'ac_creator',
};
const flags = { independent: true, denied: false, rename: false, archive: false };
const grant: Grant = { sourceWorkspaceId: 'demo', accessClient: 'ac_other', projectId: child.id,
  grantId: 'g', revision: 2, derived: false, ...flags };
const signal = new AbortController().signal;
const project = '/workspaces/demo/projects/child';
const change = { name: 'writer', publicationId: 'pub', publicationRevision: 5, enabled: true };
const batchId = 'batch_' + 'A'.repeat(43);
const result = (projectId: string, revision = 7) => ({
  projectId, revision, activated: false, previewHash: 'hash-' + projectId, publications: [],
  bindings: [{ name: 'writer', requirementId: 'req', requirementRevision: 1, skills: [],
    enabled: false, missing: [] as string[], proposed: change }],
});

test('SP32 grant writes separate child and grant revisions, revoke with complete flags', async () => {
  const calls: unknown[] = [];
  const request: AdminRequest = async <T,>(path: string, init?: RequestInit) => {
    calls.push([path, init?.method, init?.body && JSON.parse(String(init.body))]);
    return (path.includes('/impact?') ? { results: [grant] } : !init?.method ? { grants: [grant] } :
      path.includes('subproject-access') ? grant : child) as T;
  };
  const api = subprojectAdmin(request, scope);
  assert.deepEqual(await api.grants(child, signal), [grant]);
  const edit = { ...grant, reason: 'review' };
  await api.save(child, edit);
  await api.save(child, { ...edit, independent: false }, grant);
  await api.update(child, { name: 'Updated' });
  await api.update(child, { reason: 'Closed' });
  await api.impact('ac_other', signal);
  assert.deepEqual(calls, [
    [project + '/subproject-access', undefined, undefined],
    [project + '/subproject-access', 'POST', { ...flags, sourceWorkspaceId: 'demo', accessClient: 'ac_other', revision: 7, reason: 'review' }],
    [project + '/subproject-access/g', 'PATCH', { ...flags, independent: false, revision: 2, reason: 'review' }],
    [project + '/subproject', 'PATCH', { name: 'Updated', revision: 7 }],
    [project + '/subproject/archive', 'POST', { reason: 'Closed', revision: 7 }],
    ['/workspaces/demo/projects/parent/subproject-access/impact?accessClient=ac_other', undefined, undefined],
  ]);
  assert.equal(impactLabel({ ...grant, derived: true }), '保留獨立存取');
  assert.equal(impactLabel({ ...grant, derived: true, independent: false }), '停止衍生存取');
  assert.equal(impactLabel({ ...grant, denied: true }), '明確拒絕');
});

test('SP32 rejects foreign grants and scopes single preview and apply to independent source', async () => {
  const other = { ...grant, sourceWorkspaceId: 'other' };
  const wrong: AdminRequest = async <T,>() => ({ grants: [other] }) as T;
  const api = subprojectAdmin(wrong, scope);
  await assert.rejects(api.grants(child, signal), { status: 404 });
  await assert.rejects(api.save(child, { ...other, reason: 'review' }), { status: 404 });
  await assert.rejects(api.update({ ...child, parentProjectId: 'elsewhere' }, { name: 'Other' }), { status: 404 });
  assert.deepEqual(independentSources([grant, other, { ...grant, denied: true }, { ...grant, independent: false },
    { ...grant, projectId: 'other' }, { ...grant, accessClient: child.accessClient }], child), ['ac_other']);
  const calls: string[] = [];
  const request: AdminRequest = async <T,>(path: string, init?: RequestInit) => {
    calls.push(path);
    assert.equal(JSON.parse(String(init?.body)).accessClient, 'ac_other');
    return result(child.id) as T;
  };
  await previewBindings(request, child, [], signal, grant.accessClient);
  const plan = await previewBindings(request, child, [change], signal, grant.accessClient);
  await applyBindings(request, child, [change], plan, grant.accessClient);
  assert.equal(calls.length, 3);
});

test('SP32 batch checks indexes, applies only approved rows, retries only visible failures with new revisions', async () => {
  const items: Item[] = ['A', 'B', 'C', 'D'].map(projectId => ({ projectId, revision: 7, bindings: [change], activate: false }));
  const failure = { code: 'revision_conflict', message: 'changed' };
  const missing = result('B');
  missing.bindings[0].missing.push('skill');
  const preview = { batchId, results: [
    { index: 1, projectId: 'B', result: missing },
    { index: 0, projectId: 'A', result: result('A') },
    { index: 2, projectId: 'C', result: result('C') },
    { index: 3, projectId: 'D', error: { code: 'project_inaccessible', message: 'hidden' } },
  ] };
  const request: AdminRequest = async <T,>(path: string, init?: RequestInit) => {
    const body = JSON.parse(String(init?.body));
    if (path.endsWith('/preview')) {
      assert.deepEqual(body, { items });
      return preview as T;
    }
    assert.equal(path, '/workspaces/demo/subproject-bindings/apply');
    assert.deepEqual(body, { batchId, items: [{ ...items[0], previewHash: 'hash-A' }, { ...items[2], previewHash: 'hash-C' }] });
    return { batchId, results: [
      { index: 0, projectId: 'A', result: result('A', 8) },
      { index: 1, projectId: 'C', error: failure },
    ] } as T;
  };
  const api = subprojectAdmin(request, scope);
  const plan = await api.send(items);
  const replaced = result('A');
  replaced.bindings[0].requirementId = 'new';
  const changed = { ...plan, results: plan.results.map(row => row.index ? row :
    { index: 0, projectId: 'A', result: replaced }) };
  assert.deepEqual(approved(changed, plan).map(item => item.projectId), ['C']);
  const receipt = mergeResults(plan, await api.send(approved(plan), plan.batchId));
  assert.deepEqual(failedItems(receipt, items.map(item => ({ ...child, id: item.projectId, revision: 9 }))),
    [{ ...items[1], revision: 9 }, { ...items[2], revision: 9 }]);
  assert.throws(() => validateBatch(items, preview, 'wrong'), { status: 409 });
  assert.throws(() => validateBatch(items, { ...preview, results: preview.results.map(row => ({ ...row, index: 0 })) }), { status: 404 });
  await assert.rejects(api.send([items[0], items[0]]), { status: 400 });
  await assert.rejects(api.send(items, batchId), { status: 400 });
});

test('SP32 first page has explicit eligible selections only, read-only readers have no write actions', () => {
  const rows = Array.from({ length: 12 }, (_, i) => ({ ...child, id: String(i), externalProjectId: 'row-' + i,
    status: i ? child.status : 'ARCHIVED' }));
  const read = renderToStaticMarkup(<SubprojectList rows={rows} locked={false} access={() => {}} />);
  assert.match(read, /授權管理/);
  assert.doesNotMatch(read, /批次配置|管理子專案|配置與啟停|row-10/);
  const html = renderToStaticMarkup(<SubprojectList rows={rows} locked={false} batch={() => {}} manage={() => {}} />);
  assert.equal(html.match(/aria-label="選取 row-/g)?.length, 9);
  assert.match(html, /下一頁/);
  assert.match(html, /跨頁已選 0/);
  assert.doesNotMatch(html, /選取 row-0|row-10|全選/);
});
