import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminRequest, AdminSession } from '../api';
import { parseRoute, scopedHref } from '../routes';
import { entryHref, pageAllowed } from '../workbench/workbench-access';
import { searchNavigation } from '../workbench/workbench-shell';
import { RegistrationCenter } from './center';
import { ReviewDetail, VersionText } from './detail';
import { initial, listReviews, matches, reviewPath } from './reviews';
import type { Item, Review } from './reviews';

const scope = { workspace_id: 'sample', project_id: 'demo' };
const session: AdminSession = {
  actor: { kind: 'human', id: 'manager' },
  assignments: [{ id: 'one', role: 'workspace manager', actions: ['registration.read'], scope, revision: 1 }],
  workspaces: [{ id: 'sample', project_ids: ['demo'] }],
};
const agent: Item = {
  itemId: 'item_reader', kind: 'agent', name: 'reader', revision: 2, status: 'pending_review',
  dependencies: ['item_check'], actionRequired: 'admin', assignee: 'manager',
  requirement: { name: 'reader', requiredSkills: [{ name: 'check', revision: 3 }], requiredTools: ['read'] },
};
const skill: Item = {
  itemId: 'item_check', kind: 'skill', name: 'check', revision: 3, status: 'changes_requested',
  actionRequired: 'consumer', content: '<script>private-review-text</script>', diff: ['+ <img src="remote">'],
};
const review: Review = {
  registrationId: 'reg_first', accessClient: 'ac_demo', submittedAt: '2026-01-01T00:00:00Z',
  items: [skill, agent, { ...agent, itemId: 'item_writer', name: 'writer', status: 'enabled' }],
};

test('註冊入口限具名且在目前專案有讀權的指派，切換範圍清除申請編號', () => {
  const allowed = (s: AdminSession) => pageAllowed('registrations', s, scope);
  assert.equal(allowed(session), true);
  assert.equal(allowed({ ...session, actor: { kind: 'bootstrap', id: 'bootstrap' } }), false);
  assert.equal(allowed({ ...session, assignments: [{ ...session.assignments[0], revoked_at: 'now' }] }), false);
  assert.equal(allowed({ ...session, assignments: [{ ...session.assignments[0], role: 'audit', actions: ['audit.read'] }] }), false);
  assert.equal(pageAllowed('registrations', session, { ...scope, project_id: 'another' }), false);
  assert.equal(pageAllowed('registrations', session, {}), false);
  assert.equal(searchNavigation('註冊', page => pageAllowed(page, session, scope))[0].pages[0][0], 'registrations');
  assert.equal(entryHref('registrations', scope), '#registrations?workspace_id=sample&project_id=demo');
  const hash = scopedHref('registrations', scope, review.registrationId).slice(1);
  assert.equal(parseRoute(hash).notFound, false);
  assert.equal(parseRoute(hash.replace('reg_first', 'other')).notFound, true);
  assert.equal(parseRoute('registrations/reg_first').notFound, true);
});

test('清單只送凍結的管理路由參數並綁定取消訊號', async () => {
  const signal = new AbortController().signal;
  const request: AdminRequest = async (path, options) => {
    assert.equal(path, '/workspaces/sample/projects/demo/registrations?limit=50&kind=agent&status=reviewing&accessClient=ac_demo&cursor=a%2Bb');
    assert.equal(options?.signal, signal);
    assert.equal(options?.body, undefined);
    throw new Error('checked');
  };
  await assert.rejects(listReviews(request, scope, { ...initial, kind: 'agent', status: 'reviewing',
    accessClient: 'ac_demo', wait: 'short', mine: true }, 'a+b', signal), /checked/);
  assert.equal(reviewPath(scope, 'reg_first'), '/workspaces/sample/projects/demo/registrations/reg_first');
  const html = renderToStaticMarkup(<RegistrationCenter request={request} session={session} scope={scope} id="" onAccessLost={assert.fail} />);
  for (const label of ['待處理', '已啟用', '歷程', '需我處理', '等待時間', '消費端']) assert.ok(html.includes(label));
});

test('混合狀態申請逐項交集，等待時間與處理人不跨項目誤判', () => {
  const now = Date.parse(review.submittedAt!) + 3600000;
  assert.ok(matches(review, { ...initial, mine: true, wait: 'long' }, 'manager', now));
  assert.ok(!matches(review, { ...initial, mine: true }, 'other', now));
  assert.ok(!matches(review, { ...initial, wait: 'short' }, 'manager', now));
  assert.ok(!matches(review, { ...initial, kind: 'skill', mine: true }, 'manager', now));
  assert.ok(matches(review, { ...initial, view: 'enabled' }, 'manager', now));
  assert.ok(!matches(review, { ...initial, view: 'enabled', kind: 'skill' }, 'manager', now));
  assert.ok(matches(review, { ...initial, view: 'history', status: 'changes_requested' }, 'manager', now));
});

test('詳情預選指派項目，呈現相依版本、權限缺口與共用反查', () => {
  const render = (actor: string) => renderToStaticMarkup(<ReviewDetail review={review} actor={actor}
    path={reviewPath(scope, review.registrationId)} onAccessLost={assert.fail} />);
  const html = render('manager');
  assert.match(html, /check r3/);
  assert.match(html, /必要工具/);
  assert.match(html, /未獲候選預覽權限/);
  assert.doesNotMatch(html, /remote|script|核准並啟用|執行隔離試跑/);
  const shared = render('other');
  assert.match(shared, /受影響項目（2）/);
  assert.match(shared, /&lt;img/);
  assert.doesNotMatch(shared, /<img|<script|private-review-text/);
});

test('正文只呈現伺服器回傳的純文字，缺權時不補造內容', () => {
  const html = renderToStaticMarkup(<VersionText item={{ ...skill, diff: undefined }} />);
  assert.match(html, /&lt;script&gt;/);
  assert.doesNotMatch(html, /<script/);
  const hidden = renderToStaticMarkup(<VersionText item={{ ...skill, content: undefined, diff: undefined }} />);
  assert.match(hidden, /正文權限/);
  assert.doesNotMatch(hidden, /<pre|完整原文/);
});

test('重開申請保留決策與個別試跑結果，缺權時遮蔽證據及兩版正文', () => {
  const createdAt = '2026-01-02T00:00:00Z';
  const data: Review = { ...review, items: [{ ...skill, status: 'enabled', previousContent: 'prior-text', diff: ['version_mismatch'] }],
    history: [{ itemId: skill.itemId, actorId: 'approver', createdAt, action: 'approve', target: 'item', revision: 2, evidenceId: 'ev_saved' }],
    trials: [{ trialId: 'trial_saved', createdAt, actorId: 'runner', status: 'failed', results: [
      { itemId: skill.itemId, itemRevision: 2, candidateId: 'res_read', candidateRevision: 5, policyRevision: 7,
        passed: true, verifiedCases: 2, missingSuites: 0 },
    ] }],
  };
  const render = (allowed: boolean) => renderToStaticMarkup(<ReviewDetail review={data} actor="manager" path="/review"
    flow={{ can: (action: string) => allowed && ['registration.test', 'resource.export'].includes(action),
      entries: [], planned: [], runs: {}, notes: {} } as unknown as import('./workflow').Workflow} onAccessLost={assert.fail} />);
  const html = render(true);
  for (const text of ['approver', 'trial_saved', '單項通過', '整批未通過', 'res_read r5', '政策 v7', '2 筆案例', '− prior-text',
    '+ &lt;script&gt;', '相同版本標籤']) assert.ok(html.includes(text), text);
  const hidden = render(false);
  assert.match(hidden, /approver/);
  assert.doesNotMatch(hidden, /trial_saved|ev_saved|runner|prior-text|private-review-text/);
});
