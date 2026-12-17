"""Build admin first, then run with the UI Playwright venv. All HTTP is intercepted."""
from pathlib import Path
from urllib.parse import parse_qsl, urlsplit

from playwright.sync_api import expect, sync_playwright

DIST = Path(__file__).resolve().parents[1] / 'dist'
URL = 'https://example.invalid/#costs?workspace_id=demo&view=task-budgets'


def verify(browser, width):
    page = browser.new_page(viewport={'width': width, 'height': 900})
    actions = ['cost.read', 'budget.write']
    writes = []
    reads = []
    status = 200

    def handle(route):
        request = route.request
        url = urlsplit(request.url)
        if url.path == '/v1/admin/session':
            return route.fulfill(json={
                'actor': {'kind': 'human', 'id': 'tester'},
                'assignments': [
                    {'id': 'ws', 'role': 'workspace admin', 'scope': {'workspace_id': 'demo'},
                     'revision': 1, 'actions': actions},
                    {'id': 'pr', 'role': 'workspace manager', 'scope': {'workspace_id': 'demo', 'project_id': 'local'},
                     'revision': 1, 'actions': ['cost.read', 'budget.write']},
                ],
                'workspaces': [{'id': 'demo', 'project_ids': ['local']}],
            })
        if url.path == '/v1/admin/workspaces/demo/task-budgets':
            if status != 200:
                return route.fulfill(status=status, json={'error': {'code': 'forbidden' if status == 403 else 'unknown'}})
            if request.method == 'PUT':
                assert not url.query
                data = request.post_data_json
                writes.append(data)
                if len(writes) == 1:
                    return route.fulfill(status=409, json={'error': {'code': 'version_conflict'}})
            else:
                data = dict(parse_qsl(url.query))
                reads.append(data)
            return route.fulfill(json={
                **data, 'from': '2026-01-01T00:00:00Z', 'before': '2026-02-01T00:00:00Z',
                'mode': 'hard', 'limit_minor': data.get('limit_minor', '10000'), 'version': 1 + len(writes),
                'settled_minor': '9999', 'reserved_minor': '1',
                'state': 'normal' if len(writes) == 2 else 'hard_limit_reached',
            })
        if url.path == '/' or url.path.startswith('/assets/'):
            return route.fulfill(path=DIST / (url.path.lstrip('/') or 'index.html'))
        return route.abort()

    page.route('**/*', handle)
    page.goto(URL)
    expect(page.get_by_text('已達硬上限')).to_be_visible()
    assert reads[-1]['currency'] == 'TWD'
    currency = page.locator('[name=currency]')
    expect(currency).to_have_value('TWD')
    currency.fill('U2D')
    page.get_by_text('查詢預算', exact=True).click()
    assert not currency.evaluate('el => el.checkValidity()')
    currency.fill('usd')
    expect(currency).to_have_value('USD')
    page.select_option('[name=scope]', 'parent')
    subject = 'p' * 128
    page.fill('[name=subject_id]', subject)
    page.get_by_text('查詢預算', exact=True).click()
    page.get_by_text('編輯預算', exact=True).click()
    assert reads[-1]['currency'] == 'USD'
    expect(page.get_by_text('任務成功費彙總（USD）')).to_be_visible()
    expect(page.get_by_text('上限（USD 最小貨幣單位）')).to_be_visible()
    expect(currency).to_be_disabled()
    page.fill('[name=reason]', '字' * 257)
    expect(page.locator('[name=reason]')).to_have_value('字' * 256)
    page.fill('[name=limit_minor]', '9007199254740993')
    page.fill('[name=reason]', '調整額度')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    save = page.get_by_text('儲存預算', exact=True)
    save.click()
    expect(page.get_by_text('預算版本已變更', exact=False)).to_be_visible()
    expect(page.locator('[name=reason]')).to_have_value('調整額度')
    expect(page.get_by_text('版本 2', exact=False)).to_be_visible()
    assert len(writes) == 1
    save.click()
    expect(page.get_by_text('已儲存預算', exact=False)).to_be_visible()
    assert writes == [dict(scope='parent', subject_id=subject, currency='USD', period='month',
                           mode='hard', limit_minor='9007199254740993', reason='調整額度',
                           expected_version=v) for v in (1, 2)]
    page.select_option('[name=scope]', 'child')
    page.fill('[name=subject_id]', 'local')
    page.select_option('[name=period]', 'day')
    page.fill('[name=at]', '2026-01-01')
    search = page.get_by_text('查詢預算', exact=True)
    search.click()
    expect(page.get_by_text('子案 · local')).to_be_visible()
    expect(page.get_by_text('現行預算門檻', exact=False)).to_be_visible()
    assert reads[-1] == dict(scope='child', subject_id='local', period='day', currency='USD', at='2026-01-01T00:00:00Z')
    expect(page.get_by_text('編輯預算')).to_have_count(0)
    actions.remove('budget.write')
    page.reload()
    expect(page.get_by_text('Workspace · demo')).to_be_visible()
    expect(page.locator('option[value=parent]')).to_have_count(0)
    expect(page.get_by_text('編輯預算')).to_have_count(0)
    status = 500
    search.click()
    expect(page.get_by_text('HTTP 500', exact=False)).to_be_visible()
    expect(page.get_by_text('Workspace · demo')).to_have_count(0)
    status = 403
    search.click()
    expect(search).to_have_count(0)
    page.close()
    print(width, 'passed')


if __name__ == '__main__':
    with sync_playwright() as playwright:
        chromium = playwright.chromium.launch()
        for size in (1440, 375):
            verify(chromium, size)
        chromium.close()
