"""SP13. Run after building the admin bundle with the Playwright environment in ui/README.md."""
import json
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright
from workbench_pw09 import Contract, ORIGIN, ROOT, WHEN

CASE = json.loads((ROOT / 'integration/testdata/subproject/cases.json').read_text())['wire']['createWorkspace']
PARENT = CASE['response']['parentProjectId']
CLIENT = CASE['client']
W = '/v1/admin/workspaces/W'
A = W + '/projects/' + PARENT
URL = ORIGIN + '#projects/' + PARENT + '/subprojects?workspace_id=W'


class Gateway(Contract):
    def __init__(self):
        super().__init__()
        self.role = 'workspace admin'
        self.actions = ['settings.read', 'project.write']
        self.client = dict(accessClient=CLIENT, name='帳務服務', createSubproject=False, rateLimit=10, revision=5)
        row = dict(CASE['response'], workspaceId='W', accessClient=CLIENT, createdAt=WHEN, lastUsedAt=None)
        self.data = dict(revision=1, limit=100, activeCount=1, pendingCount=1, clients=[self.client], subprojects=[row])
        self.writes = []
        self.reads = 0
        self.reject = 0

    def handle(self, route):
        req = route.request
        address = urlsplit(req.url)
        path = address.path.removeprefix('/admin')
        if not path.startswith('/v1/admin'):
            return super().handle(route)
        if path == '/v1/admin/session':
            return route.fulfill(json=dict(actor=dict(kind='human', id='operator'),
                assignments=[dict(id='a', role=self.role, scope=dict(workspace_id='W'), revision=1, actions=self.actions)],
                workspaces=[dict(id='W', project_ids=[PARENT])]))
        if path == '/v1/admin/workspaces':
            return route.fulfill(json=dict(workspaces=[dict(id='W', name='Demo')]))
        if path == A:
            return route.fulfill(json=dict(workspace_id='W', id=PARENT, name='測試母案', status='active'))
        if path == A + '/availability':
            return route.fulfill(json=dict(projectId=PARENT, revision=1, status='active', enabled=True, affectedAliases=[]))
        if path == A + '/subprojects':
            assert req.method == 'GET' and not address.query
            self.reads += 1
            if self.reject == 500:
                return route.fulfill(status=500, json=dict(error=dict(code='internal_error')))
            return route.fulfill(json=self.data)
        if req.method == 'PATCH':
            body = req.post_data_json
            self.writes.append((path, body))
            if self.reject:
                if self.reject == 409:
                    self.data.update(revision=2, limit=90)
                code = 'revision_conflict' if self.reject == 409 else 'forbidden'
                return route.fulfill(status=self.reject, json=dict(error=dict(code=code)))
            if path == A + '/subproject-policy':
                assert body['revision'] == self.data['revision']
                if 'limit' in body:
                    self.data['limit'] = body['limit']
                else:
                    self.client['createSubproject'] = body['createSubproject']
                target = self.data
            else:
                assert path == W + '/access-clients/' + CLIENT + '/subproject-policy'
                assert body['revision'] == self.client['revision']
                self.client['rateLimit'] = body['rateLimit']
                target = self.client
            target['revision'] += 1
            return route.fulfill(json=dict(revision=target['revision'], auditId='audit-demo'))
        return route.fulfill(status=404, json=dict(error=dict(code='not_found')))


def verify(page):
    gateway = Gateway()
    page.route(ORIGIN + '**', gateway.handle)
    page.goto(URL)
    page.set_default_timeout(4000)
    tab = page.get_by_role('link', name='子專案', exact=True)
    expect(tab).to_have_attribute('aria-current', 'page')
    panel = page.get_by_role('region', name='子專案建立權')
    toggle = panel.get_by_role('switch')
    expect(toggle).not_to_be_checked()
    summary = page.locator('.subproject-row summary')
    expect(summary).to_contain_text(CASE['response']['name'])
    for width in (1280, 360):
        page.set_viewport_size(dict(width=width, height=800))
        summary.focus()
        page.keyboard.press('Enter')
        expect(page.get_by_text(CASE['response']['id'], exact=True)).to_be_visible()
        assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
        assert page.locator('.subprojects').evaluate('el => el.scrollWidth <= el.clientWidth')
        page.keyboard.press('Enter')
    page.get_by_label('名稱、外部或內部 ID').fill('no-match')
    expect(page.get_by_text('找不到符合條件的子專案')).to_be_visible()
    page.get_by_role('button', name='清除篩選').click()
    page.get_by_label('最近使用', exact=True).select_option('never')
    expect(summary).to_be_visible()
    limit = panel.get_by_label('母案未封存上限')
    save = panel.get_by_role('button', name='儲存上限')
    for invalid in ('0', '-1', '2.5'):
        limit.fill(invalid)
        expect(save).to_be_disabled()
    gateway.reject = 409
    limit.fill('120')
    save.click()
    expect(panel.get_by_role('alert')).to_contain_text('版本')
    expect(page.locator('.project-summary')).to_contain_text('1 / 90')
    expect(limit).to_have_value('120')
    gateway.reject = 0
    save.click()
    expect(page.locator('.project-summary')).to_contain_text('1 / 120')
    page.on('dialog', lambda dialog: dialog.accept())
    toggle.press('Space')
    expect(toggle).to_be_checked()
    expect(toggle).to_be_focused()
    panel.get_by_label(CLIENT + ' 每分鐘新增上限').fill('12')
    panel.get_by_role('button', name='儲存速率').click()
    expect(panel).to_contain_text('每分鐘最多新增 12 個')
    toggle.click()
    expect(toggle).not_to_be_checked()
    assert gateway.writes == [
        (A + '/subproject-policy', dict(revision=1, limit=120)),
        (A + '/subproject-policy', dict(revision=2, limit=120)),
        (A + '/subproject-policy', dict(revision=3, accessClient=CLIENT, createSubproject=True)),
        (W + '/access-clients/' + CLIENT + '/subproject-policy', dict(revision=5, rateLimit=12)),
        (A + '/subproject-policy', dict(revision=4, accessClient=CLIENT, createSubproject=False)),
    ]
    gateway.reject = 403
    toggle.click()
    expect(page.get_by_text('找不到或無權存取。', exact=False)).to_be_visible()
    expect(summary).to_have_count(0)
    expect(toggle).to_have_count(0)
    gateway.role = 'business manager'
    gateway.actions = ['settings.read']
    gateway.reject = 0
    page.reload()
    expect(panel).to_contain_text('僅供查閱')
    expect(panel.locator('input, [role=switch]')).to_have_count(0)
    gateway.data.update(subprojects=[], pendingCount=0, activeCount=0)
    panel.get_by_role('button', name='重新整理').click()
    expect(page.get_by_text('尚無子專案')).to_be_visible()
    gateway.reject = 500
    panel.get_by_role('button', name='重新整理').click()
    expect(page.get_by_role('button', name='重試', exact=True)).to_be_visible()
    reads = gateway.reads
    gateway.actions = ['statistics.read']
    page.reload()
    expect(page.get_by_text('目前無法存取這個頁面')).to_be_visible()
    assert gateway.reads == reads and len(gateway.writes) == 6


if __name__ == '__main__':
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch()
        verify(browser.new_page())
        browser.close()
        print('SP13 Chromium passed')
