"""Exercise RUDY-01 on the built admin UI and the PostgreSQL Gateway fixture."""

import os
import sys
from pathlib import Path

from playwright.sync_api import expect, sync_playwright


NOTES_SCOPE = f"workspace_id=ws-notes&project_id={sys.argv[2]}"
TASK_PAGE = "#tasks/rudy-task?" + NOTES_SCOPE
MODEL_QUERY = "provider_id=atlas&model_id=summary-v1"


def diagnosis_path(workspace, query=MODEL_QUERY):
    return f"/v1/admin/workspaces/{workspace}/rudy/model-diagnosis?{query}"


def open_rudy(page, entry):
    entry.press("Enter")
    dialog = page.get_by_role("dialog", name="Rudy", exact=True)
    expect(dialog.get_by_role("heading", name="Rudy", exact=True)).to_be_focused()
    dialog.get_by_role("button", name="模型排錯", exact=True).click()
    return dialog


def select_workspace(page, current, target):
    page.get_by_label(f"工作環境與帳戶 · {current}", exact=True).click()
    page.get_by_label("目前 Workspace", exact=True).select_option(target)


def assert_width(page, dialog, width):
    page.set_viewport_size({"width": width, "height": 920})
    expect(dialog).to_be_visible()
    page.wait_for_function("compact => document.querySelector('.rudy-panel').matches(':modal') === compact", arg=width < 1100)
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), width
    assert dialog.evaluate("element => element.scrollWidth <= element.clientWidth"), width


def verify_reader(page, base, screenshots):
    page.goto(base + "/" + TASK_PAGE)
    page.locator('input[name="username"]').fill("operator")
    page.locator('input[name="password"]').fill("test-password")
    page.get_by_role("button", name="使用企業帳號登入").click()
    expect(page.get_by_role("heading", name="任務明細", exact=True)).to_be_visible()

    global_entry = page.get_by_role("button", name="Rudy", exact=True)
    inline_entry = page.locator(".enterprise-task-reason").get_by_role("button", name="請 Rudy 排錯")
    expect(inline_entry).to_be_visible()
    for entry in (global_entry, inline_entry):
        dialog = open_rudy(page, entry)
        expect(dialog.get_by_role("textbox", name="任務 ID", exact=True)).to_have_value("rudy-task")
        expect(dialog.locator(".rudy-location").get_by_text("policy_revoked", exact=True)).to_be_visible()
        expect(dialog.get_by_text("目前 Workspace 尚未取得此 Provider 的使用權", exact=True)).to_be_visible()
        expect(dialog.get_by_role("link", name="開啟 Workspace 使用權設定")).to_have_count(0)
        dialog.get_by_text("引用資料", exact=True).press("Space")
        expect(dialog.get_by_role("heading", name="當次任務紀錄")).to_be_visible()
        expect(dialog.get_by_text(sys.argv[2], exact=True).last).to_be_visible()
        expect(dialog.get_by_text("v3", exact=True)).to_be_visible()
        expect(dialog.get_by_role("link", name="rudy-task")).to_be_visible()
        for width in (1440, 1280, 390):
            assert_width(page, dialog, width)
            if screenshots:
                page.screenshot(path=screenshots / f"rudy-reader-{width}.png")
        if entry == global_entry:
            page.keyboard.press("Escape")
        else:
            dialog.get_by_role("link", name="rudy-task").press("Enter")
        expect(dialog).to_be_hidden()
        expect(entry).to_be_focused()

    page.set_viewport_size({"width": 1440, "height": 920})
    select_workspace(page, "ws-notes", "ws-records")
    page.wait_for_url("**/#tasks?workspace_id=ws-records")
    dialog = open_rudy(page, global_entry)
    expect(dialog.get_by_text("ws-records", exact=True)).to_be_visible()
    expect(dialog.get_by_text("policy_revoked", exact=True)).to_have_count(0)
    provider = dialog.get_by_role("textbox", name="Provider ID", exact=True)
    model = dialog.get_by_role("textbox", name="模型 ID", exact=True)
    expect(provider).to_have_value("")
    expect(model).to_have_value("")
    provider.fill("atlas")
    model.fill("summary-v1")
    dialog.get_by_role("button", name="查詢模型阻擋").press("Enter")
    expect(dialog.get_by_role("status").filter(has_text="目前未發現模型設定阻擋")).to_have_text("目前未發現模型設定阻擋")
    assert page.request.get(base + diagnosis_path("ws-records", "task_id=rudy-task")).status == 404
    assert page.request.get(base + diagnosis_path("ws-private")).status == 404
    assert page.request.put(base + "/v1/admin/workspaces/ws-notes/provider-grants/atlas", data={"enabled": True}).status == 403
    dialog.get_by_role("button", name="關閉 Rudy").click()
    expect(dialog).to_have_count(0)


def verify_admin(page, base, token, screenshots):
    page.goto(base + "/#providers/atlas?" + NOTES_SCOPE)
    page.get_by_text("使用管理權杖或緊急登入", exact=True).click()
    page.locator('input[name="token"]').fill(token)
    page.get_by_role("button", name="以管理權杖登入").click()
    models = page.get_by_role("region", name="Provider 模型清冊")
    model_row = models.get_by_role("row").filter(has_text="summary-v1")
    dialog = open_rudy(page, model_row.get_by_role("button", name="請 Rudy 排錯"))
    expect(dialog.get_by_text("workspace_grant_missing", exact=True)).to_be_visible()
    expect(dialog.get_by_role("textbox", name="模型 ID", exact=True)).to_have_value("summary-v1")
    link = dialog.get_by_role("link", name="開啟 Workspace 使用權設定")
    expect(link).to_be_visible()
    if screenshots:
        page.screenshot(path=screenshots / "rudy-admin.png")
    link.click()
    expect(dialog).to_be_visible()
    expect(page.get_by_role("heading", name="Workspace 使用權", exact=True)).to_be_visible()


def main():
    base = sys.argv[1]
    token = sys.stdin.read().strip()
    screenshots = os.getenv("RUDY_BROWSER_SCREENSHOTS")
    if screenshots:
        screenshots = Path(screenshots)
        screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=os.getenv("RUDY_CHROMIUM_EXECUTABLE"))
        try:
            reader = browser.new_page(viewport={"width": 1440, "height": 920})
            admin = browser.new_page(viewport={"width": 1440, "height": 920})
            errors = []
            for page in (reader, admin):
                page.set_default_timeout(9000)
                page.on("pageerror", lambda error: errors.append(str(error)))
            verify_reader(reader, base, screenshots)
            verify_admin(admin, base, token, screenshots)

            reader.goto(base + "/" + TASK_PAGE)
            dialog = open_rudy(reader, reader.get_by_role("button", name="Rudy", exact=True))
            expect(dialog.get_by_role("status").filter(has_text="目前模型設定有阻擋")).to_have_text("目前模型設定有阻擋")
            revoke = admin.request.post(base + "/v1/admin/role-assignments/rudy-notes/revoke",
                                        data={"reason": "Rudy browser fixture"})
            assert revoke.status == 204, revoke.status
            assert reader.request.get(base + diagnosis_path("ws-notes")).status == 404
            expect(dialog).to_have_count(0, timeout=12_000)
            expect(reader.get_by_role("heading", name="目前無法存取這個頁面")).to_be_visible()
            expect(reader.get_by_role("heading", name="任務明細", exact=True)).to_have_count(0)
            expect(reader.locator("dialog.rudy-panel")).to_have_count(0)
            assert reader.request.get(base + diagnosis_path("ws-records")).ok
            assert not errors, errors
        finally:
            browser.close()
    print("RUDY-01 passed in the production admin UI with LDAP, Gateway and PostgreSQL")


if __name__ == "__main__":
    main()
