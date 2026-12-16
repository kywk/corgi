"""SP43 against the built workbench and a named Gateway session on stdin."""
import json
import os
import sys
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


def button(root, name):
    return root.get_by_role("button", name=name, exact=True)


def fits(page):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    for panel in page.locator(".subprojects, dialog[open], .transfer-current, .transfer-row[open]").all():
        assert panel.evaluate("el => el.scrollWidth <= el.clientWidth"), "horizontal overflow"


def hidden(text, values):
    for value in values:
        assert value not in text, "restricted transfer data exposed"


def submit(page, control, path, statuses=(200,)):
    expect(control).to_be_enabled()
    with page.expect_response(lambda r: r.request.method == "POST" and urlsplit(r.url).path == path) as result:
        control.press("Enter")
    response = result.value
    assert response.status in statuses, (path, response.status)
    return response


def base(ws):
    return "/v1/admin/workspaces/" + ws


def inbox(ws):
    return "/#transfers?workspace_id=" + ws


def current(page, cfg):
    return page.locator(f'.transfer-current[data-project-id="{cfg["child"]}"]')


def request_move(page, cfg, root, phase):
    back = phase == "return"
    ws = cfg["ws"]
    target = cfg["workspace"] if back else cfg["target"]
    path = base(ws) + "/projects/" + cfg["child"] + "/transfers"
    trigger = button(root, "移轉子專案")
    dialog = page.get_by_role("dialog")
    trigger.press("Enter")
    expect(dialog.get_by_role("heading", name="移轉子專案")).to_be_focused()
    expect(dialog.get_by_label("目標 Workspace")).to_be_enabled()
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(trigger).to_be_focused()
    with page.expect_response(lambda r: r.url.endswith(path) and r.request.method == "GET") as loading:
        trigger.press("Enter")
    options = loading.value.json()
    assert options["epoch"] == (2 if back else 1)
    assert target in options["targets"] and (target in options["canAcceptImmediately"]) == back
    for text in ("受影響需求 2 項", "執行中任務 0 件", "關閉更名與封存權", "新任務由目標負擔"):
        expect(dialog).to_contain_text(text)
    send = button(dialog, "提出移轉")
    selector = dialog.get_by_label("目標 Workspace")
    selector.select_option(target)
    selector.press("Tab")
    expect(dialog.get_by_label("移轉理由")).to_be_focused()
    expect(send).to_be_disabled()
    reason = "移轉驗收-" + phase
    field = dialog.get_by_label("移轉理由")
    field.fill(reason)
    immediate = dialog.get_by_label("一次完成")
    if back:
        expect(immediate).not_to_be_checked()
        immediate.press("Space")
    else:
        expect(immediate).to_have_count(0)
    fits(page)
    if phase == "request-reject":
        # Race a real rename against the open form. Retry only after re-reading impact.
        changed = page.request.patch(cfg["session"]["origin"] + path.removesuffix("/transfers") + "/subproject",
                                     data={"revision": options["revision"], "name": "移轉前更名"})
        assert changed.status == 200
        with page.expect_response(lambda r: r.url.endswith(path) and r.request.method == "GET") as refreshed:
            conflict = submit(page, send, path, (409,))
        assert conflict.json()["error"]["code"] == "revision_conflict"
        options = refreshed.value.json()
        assert options["revision"] == changed.json()["revision"]
        expect(field).to_have_value(reason)
        expect(dialog).to_contain_text("版本已變更")
    response = submit(page, send, path)
    assert response.request.headers.get("idempotency-key")
    assert response.request.post_data_json == dict(targetWorkspaceId=target, reason=reason, acceptImmediately=back,
                                                   epoch=options["epoch"], revision=options["revision"])
    result = response.json()
    assert result["projectId"] == cfg["child"] and result["sourceWorkspaceId"] == ws
    assert result["targetWorkspaceId"] == target and result["reason"] == reason
    assert result["status"] == ("accepted" if back else "pending")
    expect(dialog).to_have_count(0)


def restricted(page, url, values):
    # Read every real response before navigation discards its body.
    replies = []

    def inspect(route):
        response = route.fetch()
        replies.append((response.status, response.text()))
        route.fulfill(response=response)

    page.route("**/v1/admin/**", inspect)
    if url:
        page.goto(url, wait_until="networkidle")
        page.reload(wait_until="networkidle")
        expect(page.locator("body")).to_contain_text("找不到或無權存取")
    else:
        page.reload(wait_until="networkidle")
        assert any(status in (403, 404) for status, _ in replies)
    assert replies
    for _, body in replies:
        hidden(body, values)
    expect(page.locator(".transfer-row, .transfer-current")).to_have_count(0)
    hidden(page.content(), values)


def decide(page, cfg, phase):
    ws = cfg["ws"]
    origin = cfg["session"]["origin"]
    path = base(ws) + "/transfers"
    url = origin + inbox(ws)
    if page.url != url:
        page.goto(url, wait_until="networkidle")
    with page.expect_response(lambda r: r.url.endswith(path)) as loading:
        page.reload(wait_until="networkidle")
    pending = [r for r in loading.value.json()["transfers"] if r["status"] == "pending"]
    assert len(pending) == 1
    item = pending[0]
    tid = item["transferId"]
    assert item["projectId"] == cfg["child"] and item["epoch"] == 1
    assert item["decisionReason"] == "" and item["requirements"] == 2
    row = page.locator(f'.transfer-row[data-transfer-id="{tid}"]')
    summary = row.locator("summary")
    summary.press("Enter")
    row.get_by_role("link", name="申請 " + tid).press("Enter")
    page.wait_for_url("**&focus=" + tid)
    expect(summary).to_be_focused()
    page.go_back()
    expect(page).to_have_url(url)
    page.goto(url + "&focus=" + tid)
    page.reload(wait_until="networkidle")
    expect(summary).to_be_focused()
    expect(row).to_contain_text(item["reason"])
    expect(row.get_by_label("決定理由")).to_be_visible()
    action = "accept" if phase == "revoke" else phase
    labels = {"cancel": "取消移轉", "accept": "接受移轉", "reject": "拒絕移轉"}
    for name, label in labels.items():
        control = button(row, label)
        if (action == "cancel") == (name == "cancel"):
            expect(control).to_be_disabled()
        else:
            expect(control).to_have_count(0)
    reason = "決定驗收-" + phase
    row.get_by_label("決定理由").fill(reason)
    fits(page)
    response = submit(page, button(row, labels[action]), path + "/" + tid + "/" + action,
                      (403, 404) if phase == "revoke" else (200,))
    assert response.request.post_data_json == dict(revision=item["revision"], epoch=1, reason=reason)
    if phase == "revoke":
        values = [tid, cfg["child"], item["reason"], reason, "ac14-browser"]
        hidden(response.text(), values)
        expect(page.locator(".transfer-row, .transfer-current, .subprojects")).to_have_count(0)
        hidden(page.content(), values)
        restricted(page, None, values)
        return
    result = response.json()
    assert result["transferId"] == tid and result["decisionReason"] == reason
    assert result["status"] == {"accept": "accepted", "reject": "rejected", "cancel": "cancelled"}[action]
    expect(row).to_contain_text(reason)
    page.reload(wait_until="networkidle")
    expect(row).to_contain_text(reason)
    expect(row.get_by_label("決定理由")).to_have_count(0)
    if action == "accept":
        expect(current(page, cfg)).to_contain_text("待配置")
        expect(page.locator(".subprojects")).to_contain_text("沿用母案 Key")
    else:
        expect(current(page, cfg)).to_have_count(0)
    fits(page)


def configure(page, cfg):
    arrival = current(page, cfg)
    epoch = 2 if cfg["ws"] == cfg["target"] else 3
    expect(arrival).to_contain_text(f"歸屬期 {epoch}")
    expect(arrival).to_contain_text("待配置")
    button(arrival, "配置與啟停").press("Enter")
    dialog = page.get_by_role("dialog")
    writer = dialog.get_by_label("writer 當地發布")
    expect(writer).to_have_value("")
    expect(dialog.get_by_label("reviewer 當地發布")).to_have_value("")
    writer.select_option(cfg["writer"]["publicationId"])
    enabled = dialog.get_by_label("啟用 writer")
    expect(enabled).not_to_be_checked()
    enabled.press("Space")
    path = base(cfg["ws"]) + "/subproject-bindings/"
    plan = submit(page, button(dialog, "預覽異動"), path + "preview")
    body = plan.request.post_data_json
    assert body["projectId"] == cfg["child"] and body["bindings"] == [cfg["writer"]]
    expect(button(dialog, "確認核准")).to_be_enabled()
    fits(page)
    applied = submit(page, button(dialog, "確認核准"), path + "apply")
    assert applied.request.post_data_json == dict(body, previewHash=plan.json()["previewHash"])
    assert applied.json()["auditId"] and applied.json()["revision"] == body["revision"] + 1
    expect(dialog).to_have_count(0)
    page.reload(wait_until="networkidle")
    expect(arrival).to_contain_text("啟用 1 / 2")
    fits(page)


def check(page, cfg, phase):
    origin = cfg["session"]["origin"]
    ws = cfg["ws"]
    if phase in ("reject", "accept", "revoke"):
        decide(page, cfg, phase)
    elif phase in ("configure", "return"):
        with page.expect_response(lambda r: r.url.endswith("/v1/admin/session")) as session:
            page.goto(origin + inbox(ws), wait_until="networkidle")
        if phase == "configure":
            configure(page, cfg)
        else:
            assignments = session.value.json()["assignments"]
            assert len(assignments) == 2 and all(a["role"] == "workspace admin" for a in assignments)
            assert {a["scope"]["workspace_id"] for a in assignments} == {ws, cfg["workspace"]}
            arrival = current(page, cfg)
            expect(arrival).to_contain_text("啟用 1 / 2")
            request_move(page, cfg, arrival, phase)
            expect(arrival).to_have_count(0)
            page.reload(wait_until="networkidle")
            expect(arrival).to_have_count(0)
    elif phase == "denied":
        values = [cfg["child"], "ac14-browser", "移轉前更名", "移轉驗收-request-accept"]
        listing = base(ws) + "/projects/" + cfg["project"] + "/subprojects"
        with page.expect_response(lambda r: r.url.endswith(listing)) as response:
            page.goto(origin + f'/#projects/{cfg["project"]}/subprojects?workspace_id={ws}', wait_until="networkidle")
        assert response.value.status == 200
        hidden(response.value.text(), values)
        hidden(page.content(), values)
        restricted(page, origin + inbox(cfg["target"]), values)
        denied = page.request.get(origin + base(cfg["target"]) + "/transfers")
        assert denied.status == 404 and denied.json()["error"]["code"] == "project_inaccessible"
        hidden(denied.text(), values)
    else:
        page.goto(origin + f'/#projects/{cfg["project"]}/subprojects?workspace_id={ws}', wait_until="networkidle")
        root = page.locator(".subproject-row").filter(has_text="ac14-browser")
        summary = root.locator("summary")
        expect(summary).to_contain_text("已配置 1 / 2 · 可用 1")
        summary.press("Enter")
        if phase == "reader":
            expect(root).to_contain_text("無權配置子專案")
            expect(button(root, "移轉子專案")).to_have_count(0)
            expect(page.locator('a[aria-label="子專案移轉"]')).to_have_count(0)
            denied = page.request.get(origin + base(ws) + "/projects/" + cfg["child"] + "/transfers")
            assert denied.status in (403, 404)
            hidden(denied.text(), [cfg["child"], "canAcceptImmediately", "runningTasks"])
            page.goto(origin + inbox(ws), wait_until="networkidle")
            expect(page.locator("body")).to_contain_text("找不到或無權存取")
            expect(page.locator(".transfer-row, .transfer-current")).to_have_count(0)
        else:
            assert phase in ("request-reject", "cancel", "request-accept")
            request_move(page, cfg, root, phase)
            if phase == "cancel":
                page.get_by_role("link", name="子專案移轉收件匣", exact=True).press("Enter")
                expect(page).to_have_url(origin + inbox(ws))
                decide(page, cfg, phase)
    fits(page)


if __name__ == "__main__":
    config = json.load(sys.stdin)
    with sync_playwright() as playwright:
        engine = os.environ.get("CORGI_SUBPROJECT_BROWSER", "chromium")
        browser = {"chromium": playwright.chromium, "webkit": playwright.webkit}[engine].launch()
        page = browser.new_page(ignore_https_errors=True, viewport={"width": config["width"], "height": 844})
        page.context.add_cookies(config["session"]["cookies"])
        page.set_default_timeout(8000)
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        check(page, config, sys.argv[1])
        assert not errors, errors
        browser.close()
