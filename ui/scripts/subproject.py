"""SP13 and SP22 run with named directory accounts and a live Gateway."""
import json
import os
import re
import sys

from playwright.sync_api import expect, sync_playwright


def check(browser, cfg, phase):
    session = cfg["session"]
    width = 390 if phase == "inspect" else 1440
    page = browser.new_page(ignore_https_errors=True, viewport={"width": width, "height": 844})
    page.context.add_cookies(session["cookies"])
    page.set_default_timeout(6000)
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.on("dialog", lambda dialog: dialog.accept())
    route = f'/#projects/{cfg["project"]}/subprojects?workspace_id={cfg["workspace"]}'
    page.goto(session["origin"] + route, wait_until="networkidle")
    if phase in ("configure", "readonly"):
        bindings(page, cfg, phase)
        assert not errors, errors
        return
    switch = page.get_by_role("switch", name=re.compile(re.escape(cfg["client"])))
    if phase == "enable":
        expect(page.get_by_text("尚無子專案", exact=True)).to_be_visible()
        expect(switch).not_to_be_checked()
        switch.press("Space")
        expect(switch).to_be_checked()
        page.reload(wait_until="networkidle")
        expect(switch).to_be_checked()
    else:
        row = page.locator(".subproject-row")
        expect(row).to_contain_text("WS-001")
        expect(row).to_contain_text("待配置")
        search = page.locator(".subprojects").get_by_role("searchbox")
        search.fill("missing")
        expect(row).to_have_count(0)
        search.fill("結帳")
        row.locator("summary").press("Enter")
        expect(row).to_contain_text(cfg["client"])
        switch.press("Space")
        expect(switch).not_to_be_checked()
        expect(row).to_have_count(1)
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert not errors, errors


def bindings(page, cfg, phase):
    row = page.locator(".subproject-row").filter(has_text="browser-bindings")
    summary = row.locator("summary")
    trigger = row.get_by_role("button", name="配置與啟停")
    dialog = page.get_by_role("dialog")
    base = f'/v1/admin/workspaces/{cfg["workspace"]}/subproject-bindings/'
    requests = []
    page.on("request", lambda req: requests.append(req.url) if base in req.url else None)

    def resize(width):
        page.set_viewport_size({"width": width, "height": 844})
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")

    if phase == "readonly":
        for width in (1440, 390):
            resize(width)
            page.reload(wait_until="networkidle")
            summary.press("Enter")
            expect(row).to_contain_text("無權配置子專案")
            expect(trigger).to_have_count(0)
            expect(page.locator(".subprojects").get_by_role("switch")).to_have_count(0)
            expect(dialog).to_have_count(0)
            assert not requests
        response = page.request.post(cfg["session"]["origin"] + base + "preview",
                                     data={"projectId": cfg["child"], "revision": 1, "bindings": []})
        assert response.status == 403, response.status
        assert "publications" not in response.json()
        return

    expect(summary).to_contain_text("待配置")
    summary.press("Enter")
    trigger.press("Enter")
    writer = dialog.get_by_label("writer 當地發布")
    enabled = dialog.get_by_label("啟用 writer")
    preview = dialog.get_by_role("button", name="預覽異動")
    approve = dialog.get_by_role("button", name="確認核准")
    expect(dialog.get_by_label("reviewer 當地發布")).to_have_value("")
    expect(writer).to_contain_text(cfg["provider"] + " / " + cfg["model"])
    writer.select_option(cfg["writer"]["publicationId"])
    expect(enabled).not_to_be_checked()
    preview.press("Enter")
    expect(dialog).to_contain_text("保持停用")
    expect(approve).to_be_enabled()
    assert not any(url.endswith("/apply") for url in requests)
    dialog.get_by_role("button", name="返回修改").press("Enter")
    expect(preview).to_be_focused()

    def apply(activate):
        preview.press("Enter")
        expect(dialog).to_contain_text("首次核准啟用" if activate else "保持停用")
        expect(approve).to_be_enabled()
        assert dialog.evaluate("el => el.scrollWidth <= el.clientWidth")
        with page.expect_response(lambda res: res.url.endswith(base + "apply")) as pending:
            approve.press("Enter")
        response = pending.value
        assert response.status == 200, response.status
        assert response.request.post_data_json["bindings"] == [dict(cfg["writer"], enabled=activate)]
        expect(page.get_by_text("配置已核准，稽核 ID " + response.json()["auditId"])).to_be_visible()

    apply(False)
    expect(summary).to_contain_text("已配置 1 / 2 · 可用 0")
    expect(summary).to_contain_text("待配置")
    resize(390)
    trigger.press("Enter")
    expect(writer).to_have_value(cfg["writer"]["publicationId"])
    expect(enabled).not_to_be_checked()
    enabled.press("Space")
    apply(True)
    expect(summary).to_contain_text("部分可用")
    expect(summary).to_contain_text("已配置 1 / 2 · 可用 1")
    page.reload(wait_until="networkidle")
    summary.press("Enter")
    for button, status in (("暫停子專案", "已暫停"), ("恢復子專案", "部分可用")):
        trigger.press("Enter")
        expect(enabled).to_be_checked()
        expect(dialog.get_by_label("reviewer 當地發布")).to_have_value("")
        dialog.get_by_role("button", name=button).click()
        expect(dialog).to_have_count(0)
        expect(summary).to_contain_text(status)
    assert sum(url.endswith("/apply") for url in requests) == 2
    resize(1440)


with sync_playwright() as playwright:
    engine = os.environ.get("CORGI_SUBPROJECT_BROWSER", "chromium")
    browser = {"chromium": playwright.chromium, "webkit": playwright.webkit}[engine].launch()
    check(browser, json.load(sys.stdin), sys.argv[1])
    browser.close()
