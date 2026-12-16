"""AC12 against a built admin bundle and a real Gateway. Sessions arrive on stdin."""
import json
import os
import re
import sys
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


def button(root, name):
    return root.get_by_role("button", name=name, exact=True)


def row(page, external):
    return page.locator(".subproject-row").filter(has_text=external)


def fits(page):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    for panel in page.locator(".subprojects, dialog[open]").all():
        assert panel.evaluate("el => el.scrollWidth <= el.clientWidth")


def submit(page, control, method, path, status=200):
    with page.expect_response(lambda r: r.request.method == method and urlsplit(r.url).path == path) as pending:
        expect(control).to_be_enabled()
        control.press("Enter")
    response = pending.value
    assert response.status == status, (method, path, response.status)
    return response.request.post_data_json, response.json()


def assert_hidden(text, values):
    for value in values:
        assert value not in text, "restricted child data exposed"


def open_impact(page, cfg, projects):
    client = page.locator(".subproject-client").filter(has_text=cfg["client"])
    impact = projects + cfg["project"] + "/subproject-access/impact?accessClient=" + cfg["client"]
    with page.expect_response(lambda r: r.url.endswith(impact)) as pending:
        button(client, "撤母影響").press("Enter")
    assert pending.value.status == 200
    return pending.value


def reader(page, cfg, projects, session, listing):
    hidden = [cfg["second"], "ac12-second", cfg["writers"][cfg["second"]]["publicationId"]]
    for response in (session, listing):
        assert response.status == 200
        assert_hidden(response.text(), hidden)
    assert cfg["first"] in session.text()
    expect(page.locator(".subproject-row")).to_have_count(1)
    first = row(page, "ac12-first")
    first.locator("summary").press("Enter")
    expect(first).to_contain_text("無權配置子專案")
    expect(page.locator(".subprojects").get_by_role("checkbox")).to_have_count(0)
    for name in ("管理子專案", "批次配置", "配置與啟停"):
        expect(button(page, name)).to_have_count(0)
    assert_hidden(page.content(), hidden)
    fits(page)
    access = button(first, "授權管理")
    access.press("Enter")
    dialog = page.get_by_role("dialog")
    expect(dialog).to_contain_text("母案衍生")
    expect(dialog.locator("input")).to_have_count(0)
    expect(button(dialog, "新增授權")).to_have_count(0)
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(access).to_be_focused()
    origin = cfg["session"]["origin"]
    impact = open_impact(page, cfg, projects)
    assert_hidden(impact.text(), hidden)
    expect(page.get_by_role("dialog")).to_contain_text(cfg["first"])
    assert_hidden(page.content(), hidden)
    denied = page.request.patch(origin + projects + cfg["first"] + "/subproject",
                                data={"name": "唯讀更名", "revision": 1})
    assert denied.status == 403
    assert_hidden(denied.text(), hidden + ["ac12-first", cfg["first"]])
    denied = page.request.get(origin + projects + cfg["second"] + "/subproject-access")
    assert denied.status == 404 and denied.json()["error"]["code"] == "project_inaccessible"
    assert_hidden(denied.text(), hidden + [cfg["client"]])


def batch(page, cfg, base):
    first, second = cfg["first"], cfg["second"]
    rows = page.locator(".subproject-row")
    search = page.get_by_label("名稱、外部或內部 ID")
    search.fill("no-such-child")
    expect(rows).to_have_count(0)
    search.fill(second)
    expect(rows).to_have_count(1)
    expect(rows).to_contain_text("ac12-second")
    search.fill("ac12-first")
    expect(rows).to_have_count(1)
    expect(rows).to_contain_text("ac12-first")
    button(page, "清除篩選").press("Enter")
    expect(rows).to_have_count(2)
    for external in ("ac12-first", "ac12-second"):
        select = page.get_by_role("checkbox", name="選取 " + external, exact=True)
        expect(select).not_to_be_checked()
        select.press("Space")
        expect(select).to_be_checked()
    button(page, "批次配置").press("Enter")
    dialog = page.get_by_role("dialog")
    expect(dialog).to_contain_text("跨頁已選 2 案")
    expect(button(dialog, "預覽批次")).to_be_disabled()
    for external, child in (("ac12-first", first), ("ac12-second", second)):
        dialog.get_by_label(external + " writer 發布版本").select_option(cfg["writers"][child]["publicationId"])
    activate = dialog.get_by_label("一併啟用")
    expect(activate).not_to_be_checked()
    activate.press("Space")
    fits(page)
    endpoint = base + "/subproject-bindings/"
    previous = None
    for retry in (False, True):
        preview = button(dialog, "僅重試失敗列" if retry else "預覽批次")
        body, plan = submit(page, preview, "POST", endpoint + "preview")
        batch_id = plan["batchId"]
        assert re.fullmatch(r"batch_[A-Za-z0-9_-]{43}", batch_id) and batch_id != previous
        items = body["items"]
        assert sorted(item["projectId"] for item in items) == sorted([second] if retry else [first, second])
        assert len(plan["results"]) == len(items)
        approved = []
        for i, item in enumerate(items):
            child = item["projectId"]
            assert item["activate"] is True and item["bindings"] == [cfg["writers"][child]]
            entry = plan["results"][i]
            assert entry["index"] == i and entry["projectId"] == child
            assert entry["result"]["revision"] == item["revision"]
            approved.append(dict(item, previewHash=entry["result"]["previewHash"]))
        if not retry:
            # Invalidate only the second row, independently of the UI's ordering.
            revision = next(x["revision"] for x in items if x["projectId"] == second)
            changed = page.request.patch(cfg["session"]["origin"] + base + "/projects/" + second + "/subproject",
                                         data={"name": "並行更名", "revision": revision})
            assert changed.status == 200 and changed.json()["revision"] == revision + 1
        previous = batch_id
        apply = button(dialog, "確認套用")
        expect(apply).to_be_enabled()
        expect(dialog).to_contain_text(batch_id)
        expect(dialog).to_contain_text(f"將套用 {len(items)} / {len(items)} 案")
        if retry:
            expect(dialog).to_contain_text("先前成功 1 案")
        fits(page)
        sent, receipt = submit(page, apply, "POST", endpoint + "apply")
        assert sent == {"batchId": batch_id, "items": approved}
        assert receipt["batchId"] == batch_id and len(receipt["results"]) == len(items)
        for i, result in enumerate(receipt["results"]):
            assert result["index"] == i and result["projectId"] == items[i]["projectId"]
            if not retry and result["projectId"] == second:
                assert result["error"]["code"] == "revision_conflict" and "result" not in result
            else:
                assert result["result"]["activated"] is True
                assert result["result"]["revision"] == items[i]["revision"] + 1
                assert result["result"]["auditId"]
        expect(dialog).to_contain_text(f"本批完成 {len(items)} 案 · 成功 1 案 · 失敗 {int(not retry)} 案")
        fits(page)
        if not retry:
            expect(dialog).to_contain_text("revision_conflict")
            expect(button(dialog, "僅重試失敗列")).to_be_enabled()
    page.reload(wait_until="networkidle")
    for external in ("ac12-first", "ac12-second"):
        expect(row(page, external).locator("summary")).to_contain_text("已配置 1 / 2 · 可用 1")
    search.fill("並行更名")
    expect(rows).to_have_count(1)
    expect(rows).to_contain_text("ac12-second")
    search.fill("")
    fits(page)


def open_action(page, external, action):
    target = row(page, external)
    summary = target.locator("summary")
    summary.press("Enter")
    expect(summary).to_be_focused()
    button(target, action).press("Enter")
    dialog = page.get_by_role("dialog")
    expect(dialog).to_be_visible()
    fits(page)
    return dialog


def governance(page, cfg, projects):
    access = projects + cfg["first"] + "/subproject-access"
    other = cfg["other"]
    dialog = open_action(page, "ac12-first", "授權管理")
    source = dialog.get_by_label("來源 Workspace")
    expect(source).to_have_value(cfg["workspace"])
    expect(source).not_to_be_editable()
    dialog.get_by_label("Access Client", exact=True).fill(other)
    dialog.get_by_label("獨立存取").press("Space")
    dialog.get_by_label("變更原因").fill("新增獨立授權")
    body, grant = submit(page, button(dialog, "新增授權"), "POST", access)
    expect(dialog).to_have_count(0)
    assert body["revision"] == 2
    assert grant["projectId"] == cfg["first"] and grant["accessClient"] == other
    assert grant["sourceWorkspaceId"] == cfg["workspace"] and not grant["derived"]
    assert grant["independent"] and not any(grant[k] for k in ("denied", "rename", "archive"))
    # The second source has only an unrelated private approval. Changing
    # sources must drop the creator's data, including the configured pin.
    page.reload(wait_until="networkidle")
    dialog = open_action(page, "ac12-first", "配置與啟停")
    selector = dialog.get_by_label("配給來源")
    expect(selector).to_be_enabled()
    with page.expect_response(lambda r: r.url.endswith("/subproject-bindings/preview")
                              and r.request.post_data_json.get("accessClient") == other) as snapshot:
        selector.select_option(other)
    assert snapshot.value.status == 200 and snapshot.value.json()["bindings"] == []
    expect(dialog).to_contain_text("母案目前沒有可繼承的核准需求。")
    expect(dialog.locator(".subproject-requirement")).to_have_count(0)
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    for action in ("儲存授權", "撤回授權"):
        page.reload(wait_until="networkidle")
        dialog = open_action(page, "ac12-first", "授權管理")
        button(dialog, "修改 " + other).press("Enter")
        expect(dialog.get_by_label("獨立存取")).to_be_checked()
        deny = dialog.get_by_label("明確拒絕")
        if action == "儲存授權":
            deny.press("Space")
            expect(deny).to_be_checked()
        else:
            expect(deny).to_be_checked()
        dialog.get_by_label("變更原因").fill(action)
        body, updated = submit(page, button(dialog, action), "PATCH", access + "/" + grant["grantId"])
        expect(dialog).to_have_count(0)
        assert body["revision"] == grant["revision"]
        assert updated["grantId"] == grant["grantId"] and updated["revision"] == grant["revision"] + 1
        assert updated["denied"] is True  # Revoking allowed actions preserves an explicit denial.
        assert updated["independent"] is (action == "儲存授權")
        grant = updated
    page.reload(wait_until="networkidle")
    dialog = open_action(page, "ac12-first", "授權管理")
    button(dialog, "修改 " + cfg["client"]).press("Enter")
    for label in ("獨立存取", "允許更名", "允許封存"):
        flag = dialog.get_by_label(label, exact=True)
        expect(flag).not_to_be_checked()
        flag.press("Space")
        expect(flag).to_be_checked()
    dialog.get_by_label("變更原因").fill("核准建立者操作")
    with page.expect_response(lambda r: r.request.method == "PATCH" and access + "/" in r.url) as pending:
        button(dialog, "儲存授權").press("Enter")
    assert pending.value.status == 200
    expect(dialog).to_have_count(0)
    creator = pending.value.json()
    assert creator["accessClient"] == cfg["client"] and not creator["denied"]
    assert all(creator[k] for k in ("derived", "independent", "rename", "archive"))
    page.reload(wait_until="networkidle")
    impact = open_impact(page, cfg, projects)
    results = impact.json()["results"]
    assert {r["projectId"] for r in results if r["derived"]} == {cfg["first"], cfg["second"]}
    assert {r["projectId"] for r in results if r["independent"]} == {cfg["first"]}
    expect(dialog).to_contain_text("保留獨立存取")
    expect(dialog).to_contain_text("停止衍生存取")
    for child in (cfg["first"], cfg["second"]):
        expect(dialog).to_contain_text(child)
    fits(page)
    page.reload(wait_until="networkidle")


def lifecycle(page, cfg, projects):
    path = projects + cfg["first"] + "/subproject"
    dialog = open_action(page, "ac12-first", "管理子專案")
    dialog.get_by_label("新名稱").fill("結案驗收")
    body, renamed = submit(page, button(dialog, "確認更名"), "PATCH", path)
    expect(dialog).to_have_count(0)
    assert body == {"name": "結案驗收", "revision": 3}
    assert renamed["id"] == cfg["first"] and renamed["name"] == body["name"] and renamed["revision"] == 4
    page.reload(wait_until="networkidle")
    expect(row(page, "ac12-first").locator("summary")).to_contain_text("結案驗收")
    dialog = open_action(page, "ac12-first", "管理子專案")
    expect(dialog).to_contain_text("不可逆")
    dialog.get_by_label("封存原因").fill("已完成驗收")
    messages = []
    page.on("dialog", lambda prompt: messages.append(prompt.message))
    body, archived = submit(page, button(dialog, "確認封存"), "POST", path + "/archive")
    expect(dialog).to_have_count(0)
    assert any("封存" in message for message in messages)
    assert body == {"reason": "已完成驗收", "revision": 4}
    assert archived["id"] == cfg["first"] and archived["status"] == "ARCHIVED"
    page.reload(wait_until="networkidle")
    expect(row(page, "ac12-first").locator("summary")).to_contain_text("已封存")
    fits(page)


def revoked(page, cfg, projects):
    dialog = open_action(page, "ac12-second", "管理子專案")
    dialog.get_by_label("新名稱").fill("已失權的修改")
    path = projects + cfg["second"] + "/subproject"
    _, failure = submit(page, button(dialog, "確認更名"), "PATCH", path, 403)
    hidden = [cfg["first"], cfg["second"], "並行更名", "結案驗收", "ac12-first", "ac12-second", cfg["client"]]
    assert_hidden(json.dumps(failure, ensure_ascii=False), hidden)
    expect(dialog).to_have_count(0)
    expect(page.locator(".subprojects")).to_have_count(0)
    assert_hidden(page.content(), hidden)
    page.wait_for_load_state("networkidle")
    # Read each actual response before navigation can evict the browser's
    # response body. Forward the unchanged Gateway status, headers and body.
    responses = []

    def inspect(route):
        response = route.fetch()
        responses.append((response.status, response.text()))
        route.fulfill(response=response)

    page.route("**/v1/admin/**", inspect)
    page.reload(wait_until="networkidle")
    assert any(status == 403 for status, _ in responses)
    for _, body in responses:
        assert_hidden(body, hidden)
    expect(page.locator(".subprojects")).to_have_count(0)
    assert_hidden(page.content(), hidden)


def check(browser, cfg, phase):
    page = browser.new_page(ignore_https_errors=True, viewport={"width": cfg["width"], "height": 844})
    page.context.add_cookies(cfg["session"]["cookies"])
    page.set_default_timeout(8000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.on("dialog", lambda prompt: prompt.accept())
    base = f'/v1/admin/workspaces/{cfg["workspace"]}'
    projects = base + "/projects/"
    route = f'/#projects/{cfg["project"]}/subprojects?workspace_id={cfg["workspace"]}'
    listing = projects + cfg["project"] + "/subprojects"
    with page.expect_response(lambda r: r.url.endswith(listing)) as pending, page.expect_response(
        lambda r: r.url.endswith("/v1/admin/session")
    ) as session:
        page.goto(cfg["session"]["origin"] + route, wait_until="networkidle")
    assert pending.value.status == 200
    expect(row(page, "ac12-first").locator("summary")).to_be_visible()
    if phase == "reader":
        reader(page, cfg, projects, session.value, pending.value)
    elif phase == "admin":
        batch(page, cfg, base)
        governance(page, cfg, projects)
        lifecycle(page, cfg, projects)
    else:
        assert phase == "revoked"
        revoked(page, cfg, projects)
    assert not errors, errors


if __name__ == "__main__":
    with sync_playwright() as playwright:
        engine = os.environ.get("CORGI_SUBPROJECT_BROWSER", "chromium")
        browser = {"chromium": playwright.chromium, "webkit": playwright.webkit}[engine].launch()
        check(browser, json.load(sys.stdin), sys.argv[1])
        browser.close()
