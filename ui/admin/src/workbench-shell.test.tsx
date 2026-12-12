import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import type { AdminConnection, AdminSession } from './api';
import { LoginForm } from './admin-login';
import { loginReturn, parseRoute } from './routes';
import { entryHref, homeHref, pageAllowed } from './workbench-access';
import { WorkbenchConsole } from './workbench-console';
import { adminNavigation, searchNavigation } from './workbench-shell';

const session: AdminSession = {
  actor: { kind: 'human', id: 'reader' },
  assignments: [
    { id: 'a', role: 'business manager', scope: { workspace_id: 'a' }, actions: ['statistics.read', 'settings.read'], revision: 1 },
    { id: 'b', role: 'audit', scope: { workspace_id: 'b' }, actions: ['audit.read'], revision: 1 },
  ],
  workspaces: [{ id: 'a', project_ids: ['one'] }, { id: 'b', project_ids: ['two'] }],
};

function renderAt(hash: string, login = false, identity = session) {
  const original = globalThis.window;
  const connection = {} as AdminConnection;
  try {
    globalThis.window = {
      location: { hash, search: '', pathname: '/' },
      localStorage: { getItem: (key: string) => key.includes('"reader"') ? '["audit","unknown"]' : null },
    } as unknown as Window & typeof globalThis;
    return renderToStaticMarkup(login ? <LoginForm client={connection} onAuthenticated={() => {}} /> :
      <WorkbenchConsole connection={connection} session={identity} mode="test" onLogout={async () => {}} />);
  } finally {
    globalThis.window = original;
  }
}

test('登入逾時提供重試，只傳回可分享的專案目標與篩選', () => {
  const hash = 'projects/one/tasks?workspace_id=a&status=failed';
  const html = renderAt('#' + hash + '&oidc_error=timeout&token=SECRET&return_to=https://invalid.example', true);
  assert.match(html, /登入逾時/);
  assert.match(html, /OIDC_TIMEOUT/);
  assert.ok(html.includes(encodeURIComponent('#' + hash)));
  assert.doesNotMatch(html, /SECRET|invalid.example|oidc_error/);
  assert.doesNotMatch(renderAt('#scope?oidc_error=SECRET', true), /SECRET/);
  for (const invalid of ['//outside', 'projects/one', 'tasks/%2F', 'tasks?workspace_id=a&workspace_id=b',
    'projects/one?workspace_id=a&project_id=two', 'projects/one/unknown?workspace_id=a']) {
    assert.equal(loginReturn(parseRoute(invalid)), '');
  }
});

test('六組搜尋與別名共用入口權限', () => {
  assert.deepEqual(adminNavigation.map(group => group.label), ['總覽', '專案管理', 'AI 管理', '工作流程', '監控與分析', '系統管理']);
  for (const alias of ['Provider', '供應商', '模型']) {
    assert.deepEqual(searchNavigation(alias, () => true).flatMap(group => group.pages.map(([id]) => id)), ['providers']);
    assert.deepEqual(searchNavigation(alias, id => id !== 'providers'), []);
  }
});

test('跨工作區不沿用其他角色的動作，明確拒絕不改選專案', () => {
  const scope = { workspace_id: 'a', project_id: 'one' };
  assert.equal(homeHref(session), '#overview');
  assert.equal(pageAllowed('governance-settings', session), false);
  assert.equal(pageAllowed('projects', session, scope, 'one', 'keys', true), false);
  assert.equal(pageAllowed('audit', session, scope), false);
  assert.equal(entryHref('tasks', scope), '#tasks?workspace_id=a&project_id=one');
  const denied = renderAt('#projects/two?workspace_id=a');
  assert.match(denied, /找不到或無權存取/);
  assert.doesNotMatch(denied, /#projects\/one/);
});

test('收藏依帳號與有效範圍重算，撤權後移除舊內容', () => {
  const hash = '#access?workspace_id=b&project_id=two';
  assert.match(renderAt(hash), />收藏<.*#audit\?workspace_id=b&amp;project_id=two/);
  assert.doesNotMatch(renderAt('#access?workspace_id=a'), />收藏<|稽核紀錄/);
  assert.doesNotMatch(renderAt(hash, false, { ...session, actor: { kind: 'human', id: 'other' } }), />收藏</);
  const revoked = renderAt(hash, false, { ...session, assignments: [session.assignments[0]] });
  assert.match(revoked, /找不到或無權存取/);
  assert.doesNotMatch(revoked, /稽核紀錄|project_id=two/);
});
