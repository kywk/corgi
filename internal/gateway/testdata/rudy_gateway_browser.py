import os
import sys
import time

from playwright.sync_api import expect, sync_playwright


base, endpoint, fixture_key = sys.argv[1:]
path = f"{base}v1/admin/rudy/gateway"

with sync_playwright() as playwright:
    browser = playwright.chromium.launch(
        headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE")
    )
    page = browser.new_page(viewport={"width": 390, "height": 844})
    page.set_default_timeout(8000)
    leaked_response = []

    def inspect(response):
        if response.url.startswith(path) and response.ok and fixture_key in response.text():
            leaked_response.append(response.status)

    page.on("response", inspect)
    try:
        page.goto(f"{base}#rudy", wait_until="networkidle")
        page.locator('input[name="username"]').fill("operator")
        page.locator('input[name="password"]').fill("test-password")
        page.get_by_role("button", name="使用企業帳號登入").click()
        expect(page.get_by_role("heading", name="Rudy 接入設定")).to_be_visible()
        expect(page.get_by_text("尚未設定回覆模型", exact=False)).to_be_visible()
        page.get_by_text("接入新的 OpenAI 相容 Gateway").click()
        page.get_by_role("textbox", name="Provider ID", exact=True).fill("fixture-gateway")
        page.get_by_label("顯示名稱").fill("Fixture Gateway")
        page.get_by_label("Gateway API 基底 URL").fill(endpoint)
        page.get_by_role("button", name="儲存 Gateway 草稿").click()
        expect(page.get_by_role("button", name="探索模型清冊")).to_be_disabled()
        credential = page.get_by_label("Gateway 憑證", exact=True)
        credential.fill(fixture_key)
        page.get_by_role("button", name="儲存 Gateway 草稿").click()
        expect(credential).to_have_value("")
        page.get_by_role("button", name="探索模型清冊").click()
        expect(page.get_by_text("連線成功，已找到 2 個模型。")).to_be_visible()
        page.get_by_role("combobox", name="指定模型", exact=True).select_option("fixture/model-a")
        expect(page.get_by_text("平台驗證配額", exact=True)).to_be_visible()
        expect(page.get_by_text("128 Token，最多輸出 64 Token")).to_be_visible()
        assert page.evaluate("document.scrollingElement.scrollWidth <= window.innerWidth")
        page.get_by_role("checkbox", name="我確認向上游發送實際推論").check()
        page.get_by_role("button", name="實測指定模型", exact=True).click()
        deadline = time.monotonic() + 4
        original = None
        while time.monotonic() < deadline:
            receipts = page.request.get(path).json()["verifications"]
            if receipts:
                original = receipts[0]["id"]
                break
            time.sleep(0.05)
        assert original, "the first request did not create a work ID"

        page.reload(wait_until="networkidle")
        page.get_by_text("接入新的 OpenAI 相容 Gateway").click()
        expect(page.get_by_text("指定模型回應逾時。")).to_be_visible(timeout=8000)
        expect(page.get_by_role("link", name=original).first).to_be_visible()
        expect(page.get_by_text("待確認，保留全額配額")).to_be_visible()
        expect(page.get_by_role("button", name="確認並啟用")).to_have_count(0)
        page.get_by_role("checkbox", name="我確認向上游發送實際推論").check()
        page.get_by_role("button", name="接受可能的重複費用並重新實測").click()
        expect(page.get_by_text("輸入 7、輸出 3 Token")).to_be_visible()
        page.get_by_role("checkbox", name="我確認在全平台啟用這個 Rudy 客服模型。").press("Space")
        page.get_by_role("button", name="確認並啟用").press("Enter")
        expect(page.get_by_role("heading", name="首個客服模型已啟用")).to_be_visible()
        session = page.request.get(f"{base}v1/admin/session").json()
        state = page.request.get(path).json()
        assert state["activation"]["confirmed_by"] == session["actor"]["id"]
        assert state["activation"]["model_id"] == "fixture/model-a"
        assert state["activation"]["work_id"] != original
        assert state["quota"]["remaining_tokens"] == 1024 - 128 - 10
        assert not leaked_response
        assert fixture_key not in page.locator("body").inner_text()
        assert page.evaluate("document.scrollingElement.scrollWidth <= window.innerWidth")
        print("Chromium 390px verified named login, draft, discovery, reload, timeout, capped retry and activation")
    finally:
        browser.close()
