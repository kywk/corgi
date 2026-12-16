"""AT-34. Run against the built management UI and synthetic management responses."""
from argparse import ArgumentParser
from datetime import datetime, timedelta, timezone
import json
from urllib.parse import urlsplit
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright
from workbench_pw09 import Contract, ORIGIN, ROOT, WHEN, RBAC

DATA = json.loads((ROOT / 'integration/testdata/availability/cases.json').read_text())
WIRE = DATA['wire']
STEPS = ['disable-x', 'pause', 'resume', 'enable-x', 'disable-g', 'enable-g']
A, B, C = [DATA['projects'][k]['id'] for k in 'ABC']
BASE = '/v1/admin/workspaces/W'
KEYS = '#api-keys?workspace_id=W'
PROJECT = f'#projects/{A}?workspace_id=W'


class Gateway(Contract):
    def __init__(self):
        super().__init__()
        self.role = 'workspace admin'
        self.projects = [dict(workspace_id='W', id=p['id'], slug=p['slug'], name='專案' + k, status='active',
                              policy={'max_concurrency': 1}, limits={}, policy_version=1)
                         for k, p in DATA['projects'].items() if p['workspace'] == 'W']
        self.keys = []
        self.requests_queue = []
        self.key_revision = 10
        self.actor_id = 'operator'
        self.version = 1
        self.switches = {}
        self.secret = str(uuid4())
        self.conflict = True
        self.writes = []
        self.denied = 0

    def handle(self, route):
        req = route.request
        path = urlsplit(req.url).path.removeprefix('/admin')
        if not path.startswith('/v1/admin'):
            return super().handle(route)
        if path == '/v1/admin/session':
            return route.fulfill(json={
                'actor': {'kind': 'human', 'id': self.actor_id},
                'assignments': [dict(id='assignment', scope={'workspace_id': 'W'}, role=self.role,
                                     actions=RBAC['role_actions'][self.role], revision=1)],
                'workspaces': [dict(id='W', project_ids=[A, B, C])]})
        if path == '/v1/admin/workspaces':
            return route.fulfill(json={'workspaces': [{'id': 'W', 'name': 'Demo'}]})
        if self.denied and path == BASE + '/api-keys':
            code = 'forbidden' if self.denied == 403 else 'not_found'
            return route.fulfill(status=self.denied, json={'error': {'code': code}})
        if path == '/v1/admin/tasks':
            return route.fulfill(json={'tasks': []})
        if path == '/v1/admin/statistics':
            return route.fulfill(json={})
        if req.method != 'GET':
            body = req.post_data_json
            self.writes.append((req.method, path, body))
            if path == BASE + '/key-requests':
                assert body['environment'] == 'prod' and body['description'] == 'Reports integration'
                assert body['revision'] == self.key_revision
                self.key_revision += 1
                item = dict(body, id='r', workspaceId='W', requestedBy=self.actor_id, status='pending',
                            revision=self.key_revision, requestExpiresAt=(datetime.now(timezone.utc) + timedelta(days=1)).isoformat(),
                            expiresAt=None, replacesLineageId=None, decidedBy=None, decidedAt=None, reason=None, keyId=None)
                self.requests_queue.append(item)
                return route.fulfill(status=201, json=item)
            if path == BASE + '/key-requests/r/approve':
                item, = self.requests_queue
                assert self.actor_id != item['requestedBy'] and body['revision'] == self.key_revision
                self.key_revision += 1
                item.update(status='approved', revision=self.key_revision, decidedBy=self.actor_id, decidedAt=WHEN)
                return route.fulfill(json=item)
            if path == BASE + '/key-requests/r/issue':
                item, = self.requests_queue
                assert self.actor_id == item['requestedBy'] and item['status'] == 'approved' and req.method == 'POST'
                assert body == {'revision': self.key_revision}
                self.key_revision += 1
                item.update(status='issued', keyId='issued-key', revision=self.key_revision)
                key = dict(id=item['keyId'], workspaceId='W', lineageId='issued-line', grants=item['grants'],
                           environment='prod', name=item['name'], createdAt=WHEN, status='active', revision=self.key_revision)
                return route.fulfill(status=201, json={'key': key, 'token': self.secret})
            if path == BASE + '/api-keys':
                assert req.method == 'POST' and body['revision'] == 10
                assert [g['projectId'] for g in body['grants']] == [A, B, C]
                key = dict(body, id='test', workspaceId='W', lineageId='line', createdAt=WHEN,
                           expiresAt=(datetime.now(timezone.utc) + timedelta(days=10)).isoformat(), status='active')
                self.keys.append(key)
                self.key_revision += 1
                return route.fulfill(status=201, json={'key': key, 'token': self.secret})
            if path == BASE + '/api-keys/line/rotate':
                assert body['revision'] == 11
                self.keys[0]['name'] = 'Changed'
                return route.fulfill(status=409, json={'error': {'code': 'version_conflict'}})
            if path == BASE + '/api-keys/line':
                assert req.method == 'PATCH' and body['revision'] == 11
                assert 'environment' not in body and 'expiresAt' not in body
                assert [g['projectId'] for g in body['grants']] == [A, C]
                self.keys[0].update(body)
                return route.fulfill(json=self.keys[0])
            step = WIRE[STEPS[self.version - 1]]
            assert (req.method, path, body) == (step['method'], step['path'], step['body'])
            if self.conflict:
                self.conflict = False
                return route.fulfill(status=409, json={'error': {'code': 'version_conflict'}})
            self.switches[path] = body['enabled']
            self.version += 1
            return route.fulfill(json=step['response'])
        if path == BASE + '/api-keys':
            return route.fulfill(json={'items': self.keys, 'revision': self.key_revision})
        if path == BASE + '/key-requests':
            return route.fulfill(json={'items': self.requests_queue, 'revision': self.key_revision})
        if path == BASE + '/projects':
            projects = self.projects
            if self.role == 'business manager':
                projects = [{k: p[k] for k in ('workspace_id', 'id', 'slug', 'name', 'status')} for p in projects]
            return route.fulfill(json={'projects': projects})
        for project in self.projects:
            prefix = BASE + '/projects/' + project['id']
            if path == prefix:
                return route.fulfill(json=project)
            if path.startswith(prefix + '/') and path.endswith('/availability'):
                project_path = prefix + '/availability'
                active = self.switches.get(project_path, True)
                row = dict(projectId=project['id'], revision=self.version,
                           status='active' if active else 'suspended')
                aliases = next(p['aliases'] for p in DATA['projects'].values() if p['id'] == project['id'])
                if path == project_path:
                    return route.fulfill(json=dict(row, enabled=active, affectedAliases=aliases))
                alias = path.split('/')[-2]
                assert alias in aliases
                group = DATA['group']
                affected = [alias]
                if project['id'] == A and alias in group['members']:
                    affected.append(group['alias'])
                kind = 'group' if alias == group['alias'] else 'agent'
                return route.fulfill(json=dict(row, alias=alias, kind=kind, targetId=alias,
                                               enabled=self.switches.get(path, True), affectedAliases=affected))
        if path.endswith('/publication/revisions'):
            return route.fulfill(json={'revisions': []})
        if path.endswith('/publication/drafts'):
            return route.fulfill(json={'drafts': []})
        return route.fulfill(status=404, json={'error': {'code': 'not_found'}})


def verify_requests(page, gateway, button):
    page.goto(ORIGIN + '#key-requests/new?workspace_id=W')
    form = page.get_by_role('form', name='申請資料')
    form.locator('[name=name]').fill('Live')
    form.locator('[name=owner]').fill('owner')
    form.locator('[name=owningTeam]').fill('team')
    form.get_by_label('允許存取 專案A').press('Space')
    description = form.locator('[name=description]')
    assert description.evaluate('el => el.required')
    description.fill('Reports integration')
    button('送出申請').press('Enter')
    expect(page.get_by_text('等待另一位管理者審核。')).to_be_visible()
    expect(button('核准申請')).to_have_count(0)
    gateway.actor_id = 'approver'
    page.reload()
    button('核准申請').press('Enter')
    button('確認核准').press('Enter')
    expect(page.get_by_text('待領取', exact=True)).to_be_visible()
    expect(button('領取正式環境 Key')).to_have_count(0)
    gateway.actor_id = 'operator'
    page.reload()
    with page.expect_response(lambda r: r.url.endswith('/key-requests/r/issue') and r.status == 201):
        button('領取正式環境 Key').press('Enter')
    expect(page.get_by_text('issued-key', exact=True)).to_be_visible()
    expect(page.locator('.admin-token-value')).to_have_text(gateway.secret)
    page.reload()
    expect(page.get_by_text('已領取', exact=True)).to_be_visible()
    expect(page.locator('.admin-token-value')).to_have_count(0)
    expect(button('領取正式環境 Key')).to_have_count(0)
    assert sum(path.endswith('/issue') for _, path, _ in gateway.writes) == 1


def verify(browser, width, requests_only=False):
    gateway = Gateway()
    page = browser.new_page(viewport={'width': width, 'height': 900})
    page.route(ORIGIN + '**', gateway.handle)
    page.set_default_timeout(4500)
    errors = []
    page.on('pageerror', lambda e: errors.append(str(e)))
    def unexpected_dialog(dialog):
        errors.append(dialog.type)
        dialog.dismiss()
    page.on('dialog', unexpected_dialog)

    def button(name):
        return page.get_by_role('button', name=name, exact=True)

    if requests_only:
        verify_requests(page, gateway, button)
        assert not errors, errors
        print(browser.browser_type.name, browser.version, width, 'production issue OK', flush=True)
        page.close()
        return

    def overflow():
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), width

    page.goto(ORIGIN + KEYS)
    button('核發 Key').press('Enter')
    form = page.get_by_role('form', name='核發 API Key')
    form.locator('[name=name]').fill('Reports')
    env = form.locator('select[name=environment]')
    env.press('Space')
    page.keyboard.press('ArrowDown')
    page.keyboard.press('Enter')
    expect(env).to_have_value('prod')
    env.press('Space')
    page.keyboard.press('ArrowUp')
    page.keyboard.press('Enter')
    expect(env).to_have_value('non_prod')
    heights = form.locator('.key-fields input,.key-fields select').evaluate_all(
        'els => els.map(el => el.getBoundingClientRect().height)')
    assert len(heights) == 4 and len(set(heights)) == 1 and heights[0] >= 38, heights
    form.locator('[name=owner]').fill('owner')
    form.locator('[name=owningTeam]').fill('team')
    expect(button('核發')).to_be_disabled()
    for term, name in zip(['demo-a', B, '專案C'], 'ABC'):
        form.get_by_role('searchbox').fill(term)
        form.get_by_label('允許存取 專案' + name).press('Space')
    expect(form).to_contain_text('新增 · 專案A、專案B、專案C')
    overflow()
    button('核發').press('Enter')
    expect(page.locator('.admin-token-value')).to_have_text(gateway.secret)
    assert gateway.secret not in page.evaluate('JSON.stringify([location.href, localStorage,sessionStorage])')
    page.goto(ORIGIN + PROJECT)
    expect(button('停用 Project')).to_be_visible()
    page.goto(ORIGIN + KEYS)
    expect(page.locator('.admin-token-value')).to_have_count(0)
    summary = page.locator('.admin-keys-table .key-summary summary')
    expect(summary).to_contain_text('專案A、專案B，另 1 個')
    summary.press('Enter')
    expect(page.locator('.admin-keys-table .key-summary ul')).to_contain_text(C)
    overflow()
    button('編輯 Reports 的授權與資料').press('Enter')
    page.get_by_label('允許存取 專案B').press('Space')
    expect(page.get_by_role('form')).to_contain_text('移除 · 專案B')
    button('儲存授權與資料').press('Enter')
    expect(summary).to_have_text('專案A、專案C')
    page.reload()
    expect(summary).to_have_text('專案A、專案C')
    button('輪替 Reports').press('Enter')
    expect(page.get_by_role('dialog')).to_contain_text(C)
    button('確認輪替').press('Enter')
    expect(button('輪替 Changed')).to_be_focused()
    assert len([w for w in gateway.writes if w[1].endswith('/rotate')]) == 1
    page.goto(ORIGIN + PROJECT)
    for i, action in enumerate(['停用 Agent x', '停用 Agent x', '停用 Project', '啟用 Project',
                                '啟用 Agent x', '停用 Group g', '啟用 Group g']):
        button(action).press('Enter')
        if i < 2:
            expect(page.get_by_role('dialog')).to_contain_text('Group · g')
        button('確認變更').press('Enter')
        if i == 0:
            expect(page.get_by_text('版本衝突', exact=False)).to_be_visible()
            expect(button(action)).to_be_focused()
            assert len(gateway.writes) == 4
        else:
            inverse = ('啟用' if action.startswith('停用') else '停用') + action[2:]
            expect(button(inverse)).to_be_focused()
        if i == 2:
            expect(page.locator('li').filter(has_text='Agent y')).to_contain_text('設定啟用／目前不可用')
        if i == 3:
            page.reload()
            expect(button('啟用 Agent x')).to_be_enabled()
            expect(button('停用 Agent y')).to_be_enabled()
        overflow()
    assert gateway.version == 7
    page.goto(ORIGIN + PROJECT.replace(A, B))
    expect(button('停用 Agent x')).to_be_enabled()
    verify_requests(page, gateway, button)
    page.goto(ORIGIN + PROJECT.replace(A, B))
    expect(button('停用 Agent x')).to_be_enabled()
    gateway.role = 'workspace manager'
    page.reload()
    expect(button('停用 Agent x')).to_be_enabled()
    expect(button('停用 Project')).to_have_count(0)
    page.goto(ORIGIN + KEYS)
    expect(page.get_by_role('heading', name='目前無法存取這個頁面')).to_be_visible()
    expect(button('核發 Key')).to_have_count(0)
    gateway.role = 'business manager'
    page.reload(wait_until='networkidle')
    expect(summary).to_be_visible()
    masked = page.get_by_text('已遮罩', exact=True)
    expect(masked).to_have_count(2)
    expect(masked.first).to_be_visible()
    expect(masked.last).to_be_visible()
    expect(page.locator('.admin-keys-table')).not_to_contain_text('不限')
    page.goto(ORIGIN + '#projects?workspace_id=W')
    expect(page.locator('.project-table').get_by_text('專案A', exact=True)).to_be_visible()
    expect(page.locator('.project-table')).not_to_contain_text('派工上限')
    page.goto(ORIGIN + KEYS)
    expect(summary).to_be_visible()
    expect(button('核發 Key')).to_have_count(0)
    page.goto(ORIGIN + PROJECT.replace(A, B))
    expect(page.get_by_text('發布目標（1）')).to_be_visible()
    expect(button('停用 Agent x')).to_have_count(0)
    page.goto(ORIGIN + KEYS)
    expect(summary).to_be_visible()
    for code in (403, 404):
        gateway.denied = code
        with page.expect_response(lambda r: r.url.endswith('/api-keys') and r.status == code):
            page.reload(wait_until='networkidle')
        expect(page.get_by_role('alert').first).to_contain_text('目前身分' if code == 403 else '找不到這筆資料')
        expect(page.get_by_text('Changed')).to_have_count(0)
    assert not errors, errors
    print(browser.browser_type.name, browser.version, width, heights, 'AT-34 OK', flush=True)
    page.close()


if __name__ == '__main__':
    parser = ArgumentParser()
    parser.add_argument('--requests-only', action='store_true')
    args = parser.parse_args()
    with sync_playwright() as engine:
        for browser_type in [engine.chromium, engine.webkit]:
            browser = browser_type.launch()
            try:
                for width in [1440, 390]:
                    verify(browser, width, args.requests_only)
            finally:
                browser.close()
