import os
import sys

from playwright.sync_api import expect, sync_playwright


base, target_id = sys.argv[1:]
api = f"{base}v1/admin/rudy/chat"

with sync_playwright() as playwright:
    browser = playwright.chromium.launch(
        headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE")
    )
    page = browser.new_page(viewport={"width": 390, "height": 844})
    page.set_default_timeout(8000)

    def open_rudy():
        page.get_by_role("button", name="Rudy", exact=True).press("Enter")
        panel = page.get_by_role("dialog", name="Rudy", exact=True)
        expect(panel).to_be_visible()
        return panel

    try:
        page.goto(f"{base}#rudy", wait_until="networkidle")
        page.locator('input[name="username"]').fill("operator")
        page.locator('input[name="password"]').fill("test-password")
        page.get_by_role("button", name="使用企業帳號登入").click()
        expect(page.get_by_role("heading", name="客服模型與備援")).to_be_visible()
        panel = open_rudy()
        expect(panel.get_by_text("目前尚未啟用客服模型。", exact=False)).to_be_visible()
        expect(panel.get_by_role("link", name="開啟 Rudy 接入與模型設定")).to_be_visible()
        expect(panel.get_by_role("button", name="取得固定導引")).to_be_visible()
        page.keyboard.press("Escape")
        expect(panel).to_have_count(0)

        settings = page.get_by_role("region", name="客服模型與備援")
        for provider in ("support-primary", "support-backup"):
            settings.locator('select[name=provider]').select_option(provider)
            settings.locator('select[name=model]').select_option("fixture/support")
            settings.get_by_role("button", name="實測客服模型").click()
            if provider == "support-primary":
                settings.get_by_text("客服模型實測紀錄", exact=True).click()
            verification = settings.locator("details li").filter(has_text=f"{provider} / fixture/support")
            expect(verification.get_by_text("通過", exact=True)).to_be_visible()
            source = settings.locator("form") if provider == "support-primary" else verification
            source.get_by_role("button", name="加入客服選路").click()
        rows = settings.locator(".rudy-order li")
        rows.last.locator(".rudy-grip").drag_to(rows.first)
        expect(rows.first).to_contain_text("support-backup")
        rows.first.get_by_role("button", name="往後移").press("Enter")
        expect(rows.first).to_contain_text("support-primary")
        settings.get_by_label("第 2 個模型的資料政策").select_option("workspace_grant")
        settings.get_by_role("checkbox", name="確認套用這個客服順序與資料政策。").check()
        settings.get_by_role("button", name="儲存客服選路").click()
        expect(settings.get_by_role("button", name="儲存客服選路")).to_have_count(0)
        configured = page.request.get(f"{api}/settings").json()
        assert [route["provider_id"] for route in configured["routes"]] == ["support-primary", "support-backup"]

        page.goto(f"{base}#rudy/{target_id}", wait_until="networkidle")
        page.get_by_role("button", name="請 Rudy 排錯").click()
        panel = page.get_by_role("dialog", name="Rudy", exact=True)
        panel.locator(".rudy-compose summary").click()
        expect(panel.get_by_text("平台客服配額", exact=True)).to_be_visible()
        expect(panel.get_by_text("8,704 Token", exact=True)).to_be_visible()
        panel.get_by_label("詢問 Rudy").fill("為什麼指定目標逾時？")
        panel.get_by_role("button", name="送出問題").press("Enter")
        receipt = panel.get_by_role("article", name="客服工作")
        expect(receipt.get_by_text("Rudy", exact=True)).to_be_visible()
        expect(receipt.get_by_text("失敗", exact=True)).to_be_visible()
        expect(receipt.get_by_text("provider_timeout", exact=True)).to_be_visible()
        expect(receipt.get_by_role("link", name=target_id)).to_be_visible()
        receipt.get_by_text("Gateway 引用與客服選路").click()
        expect(receipt.get_by_text("support-backup / fixture/support", exact=True)).to_be_visible()
        assert panel.evaluate("el => el.scrollWidth <= el.clientWidth")

        saved = page.request.get(api).json()["latest_turn"]
        assert saved["references"]["target"]["status"] == "failed"
        assert saved["usage"]["status"] == "unknown"
        page.reload(wait_until="networkidle")
        panel = open_rudy()
        panel.get_by_text("Gateway 引用與客服選路").click()
        expect(panel.get_by_text(saved["work_id"], exact=True)).to_be_visible()
        if os.environ.get("GATEWAY_RUDY_CHAT_SCREENSHOTS"):
            page.screenshot(path=os.path.join(os.environ["GATEWAY_RUDY_CHAT_SCREENSHOTS"], "rudy-chat-mobile.png"))
        panel.get_by_text("切換對話範圍").click()
        panel.get_by_label("診斷 Workspace").select_option("ws-notes")
        expect(panel.get_by_text(saved["work_id"], exact=True)).to_have_count(0)
        print("Verified named login, fixed guidance, routing setup, scoped reload and original failure evidence on Chromium 390px")
    finally:
        browser.close()
