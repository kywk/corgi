import assert from 'node:assert/strict';
import test from 'node:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { AdminError, createAdminClient, type AdminConnection, type AdminSession } from '../api';
import { LoginForm } from '../admin-login';
import { loginReturn, parseRoute } from '../routes';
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

test('LDAP 登入只以 JSON 傳送帳密，拒絕登入時不觸發會話撤銷', async () => {
  const original = globalThis.fetch;
  const client = createAdminClient(() => assert.fail('unexpected logout'), () => assert.fail('unexpected permission refresh'));
  const password = ' unchanged ';
  try {
    for (const status of [401, 403, 200]) {
      globalThis.fetch = async (url, init) => {
        assert.equal(url, './v1/admin/session/ldap');
        assert.equal(init?.method, 'POST');
        assert.equal(init?.redirect, 'error');
        assert.equal(init?.credentials, 'same-origin');
        assert.equal(new Headers(init?.headers).get('Content-Type'), 'application/json');
        assert.deepEqual(JSON.parse(String(init?.body)), { username: 'reader', password });
        return Response.json(status === 200 ? session : {}, { status });
      };
      const attempt = client.loginLDAP('reader', password);
      if (status === 200) assert.deepEqual(await attempt, session);
      else await assert.rejects(attempt, cause => cause instanceof AdminError && cause.status === status);
    }
  } finally {
    globalThis.fetch = original;
  }
});

test('LDAP 表單不帶入網址內容，登入後只還原可分享的專案目標與篩選', () => {
  const hash = 'projects/one/tasks?workspace_id=a&status=failed';
  const route = hash + '&token=SECRET&return_to=https://invalid.example';
  const html = renderAt('#' + route, true);
  assert.match(html, /name="username"/);
  assert.match(html, /name="password"/);
  assert.match(html, /type="password"[^>]*autoComplete="current-password"/i);
  assert.match(html, /使用企業帳號登入/);
  assert.doesNotMatch(html, /SECRET|invalid.example|return_to/);
  assert.equal(loginReturn(parseRoute(route)), '#' + hash);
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
  assert.equal(pageAllowed('api-keys', session, scope, '', '', true), true);
  assert.equal(pageAllowed('api-keys', session, { workspace_id: 'b' }), false);
  assert.equal(pageAllowed('key-requests', session, scope), false);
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

test('註冊審核中心依具名指派顯示，跨專案深連結不載入申請', () => {
  const manager: AdminSession = {
    ...session,
    assignments: [...session.assignments, { id: 'reviewer', scope: { workspace_id: 'a', project_id: 'one' },
      role: 'workspace manager', revision: 1, actions: ['registration.read'] }],
  };
  const hash = '#registrations/reg_case?workspace_id=a&project_id=one';
  assert.match(renderAt(hash, false, manager), /正在載入申請詳情/);
  for (const html of [renderAt(hash), renderAt('#registrations/reg_case?workspace_id=b&project_id=two', false, manager)]) {
    assert.match(html, /目前無法存取/);
    assert.doesNotMatch(html, /註冊審核中心|正在載入申請詳情/);
  }
});
