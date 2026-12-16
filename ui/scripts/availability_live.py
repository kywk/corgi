"""AT-34 with the built admin UI and real Gateway. Run via the Go fixture."""
import sys
import traceback

from playwright.sync_api import expect, sync_playwright

ENGINE, WIDTH, ORIGIN, A, B, C = sys.argv[1:]
PASSWORD = sys.stdin.read()
KEYS = '#api-keys?workspace_id=team'
PROJECT = f'#projects/{A}?workspace_id=team'
BASE = '/v1/admin/workspaces/team'
ERRORS = []


def button(page, name):
    return page.get_by_role('button', name=name, exact=True)


def login(browser, user, route):
    page = browser.new_page(viewport={'width': int(WIDTH), 'height': 900})
    page.set_default_timeout(6000)
    page.on('pageerror', lambda _: ERRORS.append('pageerror'))
    page.on('dialog', lambda dialog: (ERRORS.append(dialog.type), dialog.dismiss()))
    page.goto(ORIGIN + route)
    page.locator('[name=username]').fill(user)
    page.locator('[name=password]').fill(PASSWORD)
    with page.expect_response('**/v1/admin/session/ldap') as response:
        page.locator('[name=password]').press('Enter')
    assert response.value.status == 200
    return page


def fits(page):
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')


def assert_token(page, response, prefix):
    assert response.status == 201 and response.headers['cache-control'] == 'no-store'
    secret = response.json()['token']
    assert secret.startswith(prefix)
    assert page.locator('.admin-token-value').inner_text() == secret
    assert secret not in page.evaluate('JSON.stringify([location.href, localStorage, sessionStorage])')
    return secret


def request(page, path, method='GET', body=None):
    return page.evaluate("""async ([path, method, body]) => {
        const r = await fetch(path, {method, headers: {'Content-Type':'application/json'},
            body: body ? JSON.stringify(body) : undefined});
        return [r.status, await r.json()];
    }""", [path, method, body])


def toggle(page, action, conflict=False):
    trigger = button(page, action)
    expect(trigger).to_be_enabled()
    trigger.press('Enter')
    dialog = page.get_by_role('dialog')
    if action == '停用 Agent direct':
        expect(dialog).to_contain_text('Group · mixed')
    if action == '停用 Project':
        for alias in ['direct', 'upstream', 'mixed']:
            expect(dialog).to_contain_text(alias)
    fits(page)
    with page.expect_response(lambda r: r.request.method == 'PUT' and r.url.endswith('/availability')) as response:
        button(page, '確認變更').press('Enter')
    assert response.value.status == (409 if conflict else 200)
    if conflict:
        expect(page.get_by_text('版本衝突', exact=False)).to_be_visible()
        expect(trigger).to_be_focused()
    else:
        inverse = ('啟用' if action.startswith('停用') else '停用') + action[2:]
        expect(button(page, inverse)).to_be_focused()
    fits(page)


def projects(browser, page):
    page.goto(ORIGIN + PROJECT)
    expect(button(page, '停用 Agent direct')).to_be_enabled()
    writes = []
    page.on('request', lambda r: writes.append(r.method) if r.method == 'PUT' else None)
    manager = login(browser, 'manager', PROJECT)
    expect(button(manager, '停用 Group mixed')).to_be_enabled()
    expect(button(manager, '停用 Project')).to_have_count(0)
    toggle(manager, '停用 Group mixed')
    toggle(page, '停用 Agent direct', conflict=True)
    expect(button(page, '啟用 Group mixed')).to_be_enabled()
    assert writes == ['PUT']
    page.reload()
    for name in ['停用 Agent direct', '停用 Agent upstream', '啟用 Group mixed']:
        expect(button(page, name)).to_be_enabled()
    toggle(page, '啟用 Group mixed')
    toggle(page, '停用 Agent direct')
    toggle(page, '停用 Project')
    page.reload()
    expect(page.locator('.availability-list li').filter(has_text='Agent upstream')).to_contain_text(
        '設定啟用／目前不可用，專案已停用')
    page.goto(ORIGIN + KEYS)
    summary = page.locator('.admin-keys-table .key-summary summary')
    expect(summary).to_have_text('專案C（另有 1 個受阻）')
    summary.press('Enter')
    expect(page.locator('.admin-keys-table .key-summary li').filter(has_text=A)).to_contain_text('專案已停用')
    expect(page.locator('.admin-keys-table .key-summary li').filter(has_text=C)).to_contain_text('可存取')
    page.goto(ORIGIN + PROJECT)
    toggle(page, '啟用 Project')
    page.reload()
    expect(button(page, '啟用 Agent direct')).to_be_enabled()
    expect(button(page, '停用 Agent upstream')).to_be_enabled()
    expect(page.locator('.availability-list li').filter(has_text='Group mixed')).to_contain_text('設定啟用／目前可用')
    page.goto(ORIGIN + PROJECT.replace(A, B))
    expect(button(page, '停用 Agent direct')).to_be_enabled()
    page.goto(ORIGIN + PROJECT)
    toggle(page, '啟用 Agent direct')
    page.reload()
    expect(button(page, '停用 Agent direct')).to_be_enabled()
    manager.goto(ORIGIN + KEYS)
    expect(manager.get_by_role('heading', name='目前無法存取這個頁面')).to_be_visible()
    expect(button(manager, '核發 Key')).to_have_count(0)
    assert request(manager, BASE + '/api-keys')[0] == 403
    path = BASE + '/projects/' + A + '/availability'
    status, state = request(page, path)
    assert status == 200
    change = {'revision': state['revision'], 'enabled': False}
    assert request(manager, path, 'PUT', change)[0] == 403
    manager.context.close()
    reader = login(browser, 'reader', PROJECT)
    expect(reader.get_by_text('發布目標（3）')).to_be_visible()
    expect(reader.locator('.availability-list button')).to_have_count(0)
    assert request(reader, path.replace('/availability', '/publications/direct/availability'), 'PUT', change)[0] == 403
    reader.context.close()
    for suffix in ['/api-keys', '/projects']:
        status, data = request(page, '/v1/admin/workspaces/outside' + suffix)
        assert status == 404 and 'private-project' not in str(data)
    print('Project Agent Group 409 focus RBAC 403/404 OK')


def masked_keys(browser, user, private_ids):
    reader = login(browser, user, KEYS)
    expect(reader.locator('.admin-keys-table .key-summary summary')).to_have_count(2)
    expect(reader.get_by_text('已遮罩', exact=True)).to_have_count(4)
    row = reader.locator('.admin-keys-table tr').filter(has_text='Changed')
    labels = row.get_by_text('已遮罩', exact=True)
    expect(labels).to_have_count(2)
    for label in labels.all():
        expect(label).to_be_visible()
    expect(row).not_to_contain_text('不限')
    expect(row.locator('a')).to_have_count(0)
    assert set(row.locator('summary').inner_text().split('、')) == {'專案A', '專案C'}
    row.locator('summary').press('Enter')
    expect(row.locator('li')).to_have_count(2)
    expect(row.get_by_text('·', exact=True)).to_have_count(0)
    expect(row.get_by_text('操作與發布目標已遮罩', exact=True)).to_have_count(2)
    status, keys = request(reader, BASE + '/api-keys')
    assert status == 200 and len(keys['items']) == 2
    for key in keys['items']:
        assert not set(key).intersection({'owner', 'owningTeam', 'description', 'token', 'lineageId', 'maskedKey'})
        assert all(not g['actions'] and not g['targets'] for g in key['grants'])
    assert all(value not in str(keys) for value in private_ids)
    # Only the mixed actor can issue elsewhere. Its out-of-scope write must be concealed.
    body = dict(name='Forbidden', environment='non_prod', owner='author', owningTeam='team',
                revision=keys['revision'], grants=[dict(projectId=A, enabled=True, actions=['read'], targets=['*'])])
    status, denial = request(reader, BASE + '/api-keys', 'POST', body)
    assert (status, denial['error']['code']) == ((404, 'not_found') if user == 'mixed' else (403, 'forbidden'))
    expect(button(reader, '核發 Key')).to_have_count(0)
    expect(reader.locator('.admin-keys-table button')).to_have_count(0)
    reader.goto(ORIGIN + '#projects?workspace_id=team')
    table = reader.locator('.project-table')
    expect(table.get_by_text('專案A', exact=True)).to_be_visible()
    expect(table).not_to_contain_text('派工上限')
    reader.context.close()
    print(user, 'masked business manager OK')


def production(browser, page):
    page.goto(ORIGIN + '#key-requests/new?workspace_id=team')
    form = page.get_by_role('form', name='申請資料')
    form.locator('[name=name]').fill('Live')
    form.locator('[name=owner]').fill('author')
    form.locator('[name=owningTeam]').fill('team')
    form.get_by_label('允許存取 專案A').press('Space')
    form.locator('[name=description]').fill('Reports integration')
    with page.expect_response(lambda r: r.request.method == 'POST' and r.url.endswith('/key-requests')) as created:
        button(page, '送出申請').click()
    item = created.value.json()
    path = BASE + '/key-requests/' + item['id']
    assert request(page, path + '/approve', 'POST', {'revision': item['revision']})[0] == 403
    expect(page.get_by_text('等待另一位管理者審核。')).to_be_visible()
    expect(button(page, '核准申請')).to_have_count(0)
    reviewer = login(browser, 'reviewer', page.url.removeprefix(ORIGIN))
    button(reviewer, '核准申請').click()
    with reviewer.expect_response('**/approve') as approved:
        button(reviewer, '確認核准').click()
    revision = approved.value.json()['revision']
    assert request(reviewer, path + '/issue', 'POST', {'revision': revision})[0] == 404
    expect(reviewer.get_by_text('待領取', exact=True)).to_be_visible()
    expect(button(reviewer, '領取正式環境 Key')).to_have_count(0)
    reviewer.context.close()
    page.reload()
    with page.expect_response('**/issue') as issued:
        button(page, '領取正式環境 Key').click()
    assert_token(page, issued.value, 'corgi_live_')
    page.reload()
    expect(page.get_by_text('已領取', exact=True)).to_be_visible()
    expect(page.locator('.admin-token-value')).to_have_count(0)
    expect(button(page, '領取正式環境 Key')).to_have_count(0)
    revision = request(page, BASE + '/key-requests')[1]['revision']
    assert request(page, path + '/issue', 'POST', {'revision': revision})[0] == 409
    print('production approval 403/404/409 OK')


def verify(browser):
    page = login(browser, 'author', KEYS)
    button(page, '核發 Key').click()
    form = page.get_by_role('form', name='核發 API Key')
    form.locator('[name=name]').fill('Reports')
    env = form.locator('select[name=environment]')
    for arrow, value in [('ArrowDown', 'prod'), ('ArrowUp', 'non_prod')]:
        env.press('Space')
        page.keyboard.press(arrow)
        page.keyboard.press('Enter')
        expect(env).to_have_value(value)
    heights = form.locator('.key-fields input,.key-fields select').evaluate_all(
        'els => els.map(el => el.getBoundingClientRect().height)')
    assert len(heights) == 4 and len(set(heights)) == 1 and heights[0] >= 38
    form.locator('[name=owner]').fill('author')
    form.locator('[name=owningTeam]').fill('team')
    expect(button(page, '核發')).to_be_disabled()
    for term, name in zip(['work', B, '專案C'], 'ABC'):
        form.get_by_role('searchbox').fill(term)
        expect(form.locator('.grant-row:visible')).to_have_count(1)
        form.get_by_label('允許存取 專案' + name).press('Space')
    expect(form).to_contain_text('新增 · 專案A、專案B、專案C')
    fits(page)
    with page.expect_response(lambda r: r.request.method == 'POST' and r.url.endswith('/api-keys')) as issued:
        button(page, '核發').press('Enter')
    secret = assert_token(page, issued.value, 'corgi_test_')
    page.goto(ORIGIN + PROJECT)
    expect(button(page, '停用 Project')).to_be_visible()
    page.goto(ORIGIN + KEYS)
    summary = page.locator('.admin-keys-table .key-summary summary')
    expect(summary).to_contain_text('另 1 個')
    expect(page.locator('.admin-token-value')).to_have_count(0)
    search = page.get_by_role('searchbox', name='搜尋 Key 名稱')
    search.fill('missing')
    expect(summary).to_have_count(0)
    search.press('ControlOrMeta+a')
    search.press_sequentially('report')
    expect(search).to_have_value('report')
    expect(summary).to_be_visible()
    heights_filter = page.locator('.admin-key-filters input,.admin-key-filters select').evaluate_all(
        'els => els.map(el => el.getBoundingClientRect().height)')
    assert len(heights_filter) == 4 and len(set(heights_filter)) == 1 and heights_filter[0] >= 38
    summary.press('Enter')
    fits(page)
    rows = page.locator('.admin-keys-table .key-summary li')
    expect(rows).to_have_count(3)
    for row in rows.all():
        expect(row).to_be_visible()
    names = [r.inner_text().split(' · ')[0] for r in rows.all()]
    assert summary.inner_text() == '、'.join(names[:2]) + '，另 1 個'
    for name, slug, pid in zip('ABC', ['work', 'other', 'third'], [A, B, C]):
        expect(rows.filter(has_text=pid)).to_contain_text(f'專案{name} · {slug}')
    button(page, '編輯 Reports 的授權與資料').press('Enter')
    page.get_by_label('允許存取 專案B').press('Space')
    expect(page.get_by_role('form')).to_contain_text('移除 · 專案B')
    button(page, '儲存授權與資料').press('Enter')
    expect(page.get_by_text('已更新「Reports」。', exact=True)).to_be_visible()
    expect(summary).not_to_contain_text('另 1 個')
    page.reload()
    expect(summary).to_be_visible()
    assert set(summary.inner_text().split('、')) == {'專案A', '專案C'}
    project_filter = page.locator('.admin-key-filters select').first
    project_filter.select_option(B)
    expect(summary).to_have_count(0)
    project_filter.select_option(A)
    expect(summary).to_be_visible()
    assert set(summary.inner_text().split('、')) == {'專案A', '專案C'}
    print(ENGINE, browser.version, WIDTH, 'form', heights, 'filters', heights_filter, 'Key OK')
    rotation_conflict(page, secret)
    projects(browser, page)
    production(browser, page)
    status, keys = request(page, BASE + '/api-keys')
    assert status == 200 and len(keys['items']) == 2
    private_ids = [key[field] for key in keys['items'] for field in ('id', 'lineageId')]
    for user in ('reader', 'mixed'):
        masked_keys(browser, user, private_ids)


def rotation_conflict(page, secret):
    button(page, '輪替 Reports').click()
    expect(page.get_by_role('dialog')).to_contain_text(C)
    status, current = request(page, BASE + '/api-keys')
    assert status == 200 and secret not in str(current)
    lineage = current['items'][0]['lineageId']
    path = BASE + '/api-keys/' + lineage
    assert request(page, path, 'PATCH', {'revision': current['revision'], 'name': 'Changed'})[0] == 200
    rotations = []
    page.on('request', lambda r: rotations.append(r.method) if r.url.endswith('/rotate') else None)
    with page.expect_response('**/rotate') as response:
        button(page, '確認輪替').click()
    assert response.value.status == 409
    expect(button(page, '輪替 Changed')).to_be_focused()
    assert rotations == ['POST']
    print('rotation 409 focus OK')


try:
    with sync_playwright() as engine:
        browser = getattr(engine, ENGINE).launch()
        verify(browser)
        assert not ERRORS
        browser.close()
except Exception as error:
    # Playwright call logs may contain credentials or full responses.
    print(type(error).__name__, [f.lineno for f in traceback.extract_tb(error.__traceback__) if f.filename == __file__])
    sys.exit(1)
