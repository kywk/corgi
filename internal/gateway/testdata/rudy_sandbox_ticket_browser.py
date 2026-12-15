"""Verify approved ticket effects against the built Workbench and a real Gateway."""

import os
from pathlib import Path
import sys

from playwright.sync_api import expect, sync_playwright


def capture(page, name):
    directory = os.environ.get("GATEWAY_RUDY_SANDBOX_SCREENSHOTS")
    if directory:
        page.screenshot(path=str(Path(directory) / f"{name}.png"), full_page=True)


def fill_ticket_case(page):
    page.get_by_role("combobox", name="Workspace", exact=True).select_option("alpha")
    site = page.get_by_label("工具環境")
    expect(site).to_have_value("")
    site.select_option("ticket-test")
    page.get_by_label("試跑 Worker").select_option("sandbox-a")
    page.get_by_label("測試模型").select_option(label="sandbox-provider · fixture-model · TWD")
    page.get_by_label("本次費用上限（TWD）").fill("0.20")
    page.get_by_label("案例名稱").fill("外部工單驗收")
    page.get_by_label("案例輸入（JSON）").fill('{"sample":"synthetic"}')
    page.get_by_label("預期文字").fill("verified synthetic result")
    page.get_by_label("允許此案例建立測試工單").press("Space")


def main():
    base, resource, destination, project_id = sys.argv[1:]
    with sync_playwright() as p:
        browser = p.chromium.launch(
            headless=True, executable_path=os.environ.get("GATEWAY_TEST_BROWSER_EXECUTABLE")
        )
        context = browser.new_context(
            extra_http_headers={"X-Test-Release-Actor": "sandbox-author"},
            viewport={"width": 1440, "height": 1050},
        )
        page = context.new_page()
        errors = []
        page.on("pageerror", lambda error: errors.append(error))
        page.goto(f"{base}/#projects/{project_id}/agent-resources?workspace_id=alpha&resource_id={resource}")
        page.wait_for_load_state("networkidle")
        page.get_by_role("link", name="隔離試跑").press("Enter")
        fill_ticket_case(page)
        page.get_by_role("button", name="預檢與估算費用").press("Enter")
        expect(page.get_by_role("heading", name="試跑紀錄")).to_be_focused()
        expect(page.get_by_text(destination, exact=True)).to_be_visible()
        expect(page.get_by_text("[Sandbox] 外部工單驗收", exact=True)).to_be_visible()
        expect(page.get_by_text("Project 費用與用量", exact=True)).to_be_visible()
        run_url = page.url
        capture(page, "rudy-ticket-preview")

        page.reload()
        start = page.get_by_role("button", name="確認費用並開始試跑")
        consent = page.get_by_role("checkbox", name="我確認在上列測試站建立測試工單")
        start.press("Enter")
        expect(consent).to_be_focused()
        consent.press("Space")
        start.press("Enter")
        expect(page.get_by_text("試跑完成", exact=True)).to_be_visible(timeout=15000)
        expect(page.get_by_text("結果待確認", exact=True)).to_be_visible()
        expect(page.get_by_text("測試站工單編號", exact=True)).to_have_count(0)
        assert page.url == run_url
        capture(page, "rudy-ticket-pending")

        mobile = context.new_page()
        mobile.set_viewport_size({"width": 390, "height": 844})
        mobile.on("pageerror", lambda error: errors.append(error))
        mobile.goto(run_url)
        expect(mobile.get_by_text("結果待確認", exact=True)).to_be_visible()
        mobile.get_by_role("button", name="查詢原工單").click()
        expect(mobile.get_by_text("TEST-TICKET-42", exact=True)).to_be_visible()
        expect(mobile.get_by_text("通過", exact=True)).to_have_count(2)
        for state in ("清理失敗", "已清理"):
            mobile.get_by_role("checkbox", name="確認清理工單 TEST-TICKET-42").check()
            mobile.get_by_role("button", name="清理測試工單").click()
            expect(mobile.get_by_text(state, exact=True)).to_be_visible()
        mobile.reload()
        expect(mobile.get_by_text("已清理", exact=True)).to_be_visible()
        expect(mobile.get_by_text("TEST-TICKET-42", exact=True)).to_be_visible()
        assert mobile.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
        capture(mobile, "rudy-ticket-cleaned-mobile")

        page.get_by_role("link", name="返回試跑與歷程").click()
        fill_ticket_case(page)
        page.get_by_role("button", name="儲存發布必要案例").click()
        comparison = page.get_by_role("region", name="必要案例與版本比較")
        expect(comparison.get_by_text("ticket-test", exact=True)).to_be_visible()
        comparison.get_by_role("button", name="編輯必要案例").click()
        expect(page.get_by_label("工具環境")).to_have_value("ticket-test")
        expect(page.get_by_role("checkbox", name="允許此案例建立測試工單")).to_be_checked()
        page.get_by_role("button", name="取消編輯").click()
        comparison.get_by_role("button", name="預檢選取的案例").press("Enter")
        expect(page.get_by_role("heading", name="試跑紀錄")).to_be_focused()
        expect(page.get_by_role("heading", name="外部寫入預覽")).to_be_visible()
        expect(page.get_by_text(destination, exact=True)).to_be_visible()
        expect(page.get_by_role("checkbox", name="我確認在上列測試站建立測試工單")).not_to_be_checked()
        capture(page, "rudy-ticket-evidence-preflight")
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    main()
