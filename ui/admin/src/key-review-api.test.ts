import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminRequest, AdminSession } from './api';
import { attestKeyReview, canAttestKeyReview, canOpenKeyReviews, keyReviewScopes, readKeyReviews } from './key-review-api';
import type { KeyReview } from './key-review-api';

const legacy = { project_id: 'sample-project', workspace_id: 'reports' };
const canonical = { project_id: 'reports-project', workspace_id: 'reports-team' };
const review: KeyReview = {
  id: 'review-sample', project_id: legacy.project_id, lineage_id: 'key-sample-root',
  due_at: '2027-01-01T00:00:00Z', status: 'due', attested_by: null, attested_at: null, outcome: null, note: null,
};

test('複核頁使用凍結的狀態查詢與確認請求', async () => {
  const calls: { path: string; options?: RequestInit }[] = [];
  const request: AdminRequest = async (path, options) => {
    calls.push({ path, options });
    return JSON.parse(JSON.stringify(path.includes('/attest') ? { ...review, status: 'done' } : { reviews: [review] }));
  };
  const { signal } = new AbortController();
  assert.deepEqual(await readKeyReviews(request, legacy, 'overdue', signal), [review]);
  assert.equal(calls[0].path, '/key-reviews?status=overdue&project_id=sample-project&workspace_id=reports');
  assert.equal(calls[0].options?.signal, signal);
  for (const outcome of ['keep', 'revoke'] as const) {
    await attestKeyReview(request, review, outcome, '驗收備註');
    const call = calls.at(-1);
    assert.equal(call?.path, '/projects/sample-project/key-reviews/review-sample/attest');
    assert.equal(call?.options?.method, 'POST');
    assert.deepEqual(JSON.parse(String(call?.options?.body)), { outcome, note: '驗收備註' });
  }
});

test('Workspace 管理者可確認所屬範圍，稽核者可讀取清單', () => {
  const session: AdminSession = {
    role: 'project_admin',
    workbench: {
      assignments: [
        { id: 'manager', role: 'workspace admin', scope: { workspace_id: 'reports-team' }, revision: 1, actions: ['key.review'] },
        { id: 'auditor', role: 'audit', scope: { workspace_id: 'finance-team' }, revision: 1, actions: ['audit.read'] },
      ],
      workspaces: [
        { id: 'reports-team', project_ids: ['reports-project'], legacy_scopes: [{ project_id: 'reports-project', legacy_scope: legacy }] },
        { id: 'finance-team', project_ids: ['finance-project'], legacy_scopes: [{
          project_id: 'finance-project', legacy_scope: { project_id: legacy.project_id, workspace_id: 'finance' },
        }] },
      ],
    },
  };
  const finance = { ...legacy, workspace_id: 'finance' };
  assert.deepEqual(keyReviewScopes(session, {}, canonical), [legacy]);
  assert.deepEqual(keyReviewScopes(session, {}, { ...canonical, project_id: 'elsewhere' }), []);
  assert.equal(canOpenKeyReviews(session, legacy), true);
  assert.equal(canOpenKeyReviews(session, finance), true);
  assert.equal(canAttestKeyReview(session, legacy), true);
  assert.equal(canAttestKeyReview(session, finance), false);
  assert.equal(canAttestKeyReview({ role: 'project_admin', grants: [{ role: 'project_admin', scope: legacy }] }, legacy), false);
  assert.equal(canAttestKeyReview({ role: 'platform_admin', grants: [{ role: 'platform_admin', scope: {} }] }, legacy), true);
});
