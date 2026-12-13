import assert from 'node:assert/strict';
import test from 'node:test';
import type { AdminRequest, AdminSession } from '../api';
import { attestKeyReview, canAttestKeyReview, canOpenKeyReviews, keyReviewScopes, readKeyReviews } from './key-review-api';
import type { KeyReview } from './key-review-api';

const notesScope = { workspace_id: 'ws-notes', project_id: 'pr-notes' };
const financeScope = { workspace_id: 'ws-finance', project_id: 'pr-finance' };
const review: KeyReview & { workspace_id: string } = {
  id: 'review-sample', workspace_id: notesScope.workspace_id, project_id: notesScope.project_id, lineage_id: 'key-sample-root',
  due_at: '2027-01-01T00:00:00Z', status: 'due', attested_by: null, attested_at: null, outcome: null, note: null,
};

test('複核頁使用凍結的狀態查詢與確認請求', async () => {
  const calls: { path: string; options?: RequestInit }[] = [];
  const request: AdminRequest = async (path, options) => {
    calls.push({ path, options });
    return JSON.parse(JSON.stringify(path.includes('/attest') ? { ...review, status: 'done' } : { reviews: [review] }));
  };
  const { signal } = new AbortController();
  assert.deepEqual(await readKeyReviews(request, notesScope, 'overdue', signal), [review]);
  assert.equal(calls[0].path, '/key-reviews?status=overdue&workspace_id=ws-notes&project_id=pr-notes');
  assert.equal(calls[0].options?.signal, signal);
  for (const outcome of ['keep', 'revoke'] as const) {
    await attestKeyReview(request, review, outcome, '驗收備註');
    const call = calls.at(-1);
    assert.equal(call?.path, '/workspaces/ws-notes/projects/pr-notes/key-reviews/review-sample/attest');
    assert.equal(call?.options?.method, 'POST');
    assert.deepEqual(JSON.parse(String(call?.options?.body)), { outcome, note: '驗收備註' });
  }
});

test('Workspace 管理者可確認所屬範圍，稽核者可讀取清單', () => {
  const session: AdminSession = {
    actor: { kind: 'human', id: 'pw01-admin', role: 'workspace admin' },
    assignments: [
      { id: 'manager', role: 'workspace admin', scope: { workspace_id: 'ws-notes' }, revision: 1, actions: ['key.review'] },
      { id: 'auditor', role: 'audit', scope: { workspace_id: 'ws-finance' }, revision: 1, actions: ['audit.read'] },
    ],
    workspaces: [
      { id: 'ws-notes', project_ids: ['pr-notes'] },
      { id: 'ws-finance', project_ids: ['pr-finance'] },
    ],
  };
  assert.deepEqual(keyReviewScopes(session, {}), [{ workspace_id: 'ws-notes' }, { workspace_id: 'ws-finance' }]);
  assert.deepEqual(keyReviewScopes(session, notesScope), [notesScope]);
  assert.deepEqual(keyReviewScopes(session, { workspace_id: 'ws-other' }), []);
  assert.equal(canOpenKeyReviews(session, notesScope), true);
  assert.equal(canOpenKeyReviews(session, financeScope), true);
  assert.equal(canAttestKeyReview(session, notesScope), true);
  assert.equal(canAttestKeyReview(session, financeScope), false);
  assert.equal(canAttestKeyReview({
    actor: { kind: 'human', id: 'pw01-owner', role: 'superadmin' },
    workspaces: [],
    assignments: [{ id: 'platform', role: 'superadmin', scope: {}, revision: 1, actions: ['key.review'] }],
  }, notesScope), true);
});
