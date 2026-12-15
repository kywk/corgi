"""Operations workbench acceptance with the Gateway LDAP test directory."""
import sys

from playwright.sync_api import expect, sync_playwright


def exercise(browser, base):
    page = browser.new_page(viewport={"width": 1366, "height": 900})
    page.set_default_timeout(7000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(base)
    page.locator('input[name="username"]').fill("operator")
    password = page.locator('input[name="password"]')
    password.fill("wrong-password")
    with page.expect_response("**/v1/admin/session/ldap") as denied:
        password.press("Enter")
    assert denied.value.status == 401
    expect(page.get_by_role("alert")).to_be_visible()
    assert "wrong-password" not in page.url
    password.fill("test-password")
    password.press("Enter")
    page.wait_for_url("**/#overview")
    expect(page.locator(".overview-services")).to_contain_text("Atlas")
    sources = page.locator(".overview-sources")
    expect(sources.get_by_role("button")).to_have_count(5)
    sources.get_by_text("服務失聯", exact=False).click()
    page.get_by_role("button", name="回到全部待辦").click()
    for width in (1366, 1100, 390, 320):
        page.set_viewport_size({"width": width, "height": 860})
        page.get_by_role("button", name="Rudy", exact=True).click()
        panel = page.get_by_role("dialog", name="Rudy", exact=True)
        expect(panel.locator("textarea")).to_be_visible()
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), width
        page.keyboard.press("Escape")
        expect(panel).to_be_hidden()
    page.set_viewport_size({"width": 1366, "height": 900})
    page.keyboard.press("Control+k")
    search = page.get_by_role("combobox", name="搜尋功能")
    search.fill("治理設定")
    search.press("Enter")
    page.wait_for_url("**/#governance-settings*")
    field = page.locator("input[name=rotation_overlap_default_days]")
    original = field.input_value()
    maximum = int(page.locator("input[name=rotation_overlap_max_days]").input_value())
    field.fill(str(maximum + 1))
    expect(page.get_by_text("輪替重疊期預設不得超過上限", exact=False)).to_be_visible()
    field.fill(str(int(original) + 1 if int(original) < maximum else maximum - 1))
    page.get_by_role("button", name="還原未儲存變更").click()
    expect(field).to_have_value(original)
    page.goto(base + "#providers/atlas")
    for action in ("啟用", "停用"):
        page.get_by_role("checkbox", name="atlas / summary-preview").check()
        page.get_by_role("button", name=f"預檢{action} 1 個模型").click()
        page.get_by_role("button", name=f"確認{action} 1 個模型").click()
        expect(page.get_by_text("已讀回", exact=False)).to_be_visible()
        page.reload()
    page.goto(base + "#projects?workspace_id=ws-records")
    page.get_by_role("button", name="新增 Project", exact=True).click()
    form = page.get_by_role("form", name="Project 基本資料")
    form.get_by_role("textbox", name="名稱").fill("Operations onboarding")
    form.get_by_role("combobox", name="專案範本").select_option("document")
    form.get_by_text("查看建立摘要").click()
    page.get_by_role("button", name="建立 Project", exact=True).click()
    expect(page.get_by_role("heading", name="專案啟用進度")).to_be_visible()
    page.reload()
    expect(page.get_by_role("combobox", name="專案範本")).to_have_value("document")
    expect(page.get_by_text("修訂 1", exact=False).first).to_be_visible()
    page.get_by_role("button", name="Rudy", exact=True).click()
    panel = page.get_by_role("dialog", name="Rudy", exact=True)
    panel.get_by_role("button", name="建立專案", exact=True).click()
    panel.get_by_role("textbox", name="專案名稱").fill("Assistant onboarding")
    panel.get_by_role("button", name="預覽變更").click()
    panel.get_by_role("button", name="確認套用", exact=True).click()
    panel.get_by_role("link", name="前往新專案繼續設定").click()
    expect(page.get_by_role("heading", name="專案啟用進度")).to_be_visible()
    page.goto(base + "#overview")
    page.reload()
    page.get_by_role("button", name="Rudy", exact=True).click()
    panel.get_by_role("button", name="在這裡新增 Workspace").click()
    panel.get_by_role("button", name="預檢 Workspace").click()
    panel.get_by_role("checkbox", name="確認建立此 Workspace。").check()
    panel.get_by_role("button", name="確認建立 Workspace").click()
    expect(panel.get_by_text("已建立空 Workspace。")).to_be_visible()
    with page.expect_response(lambda r: r.url.endswith(f"/projects/{sys.argv[2]}/workflow-definitions")) as definitions:
        page.goto(base + f"#projects/{sys.argv[2]}/designer?workspace_id=ws-records")
    assert definitions.value.ok, definitions.value.status
    expect(page.get_by_role("heading", name="單線流程設計器")).to_be_visible()
    assert not errors, errors
    page.close()


with sync_playwright() as pw:
    for engine in (pw.chromium, pw.webkit):
        browser = engine.launch()
        try:
            exercise(browser, sys.argv[1])
            print(engine.name, "operations acceptance passed")
        finally:
            browser.close()
