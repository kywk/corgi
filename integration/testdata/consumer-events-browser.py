"""Operate the actual admin event pages by keyboard at 390px."""

import os
from pathlib import Path
import sys

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    for _ in range(80):
        if target.count() == 1 and target.evaluate("(node) => node === document.activeElement"):
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the expected control")


def activate(page, target, key="Enter"):
    tab_to(page, target)
    assert target.evaluate("(node) => node.matches(':focus-visible')")
    page.keyboard.press(key)


def assert_width(page, width):
    assert page.evaluate("(width) => innerWidth === width && document.documentElement.scrollWidth <= width", width)


base, receiver_url, workspace, lineage, revision = sys.argv[1:]
step = "launch"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            page.goto(base)
            page.wait_for_load_state("networkidle")
            step = "open subscription navigation at 390px"
            activate(page, page.get_by_role("button", name="導覽", exact=True))
            activate(page, page.get_by_role("link", name="事件訂閱", exact=True))
            expect(page.get_by_role("heading", name="事件訂閱", exact=True)).to_be_visible()
            assert_width(page, 390)
            step = "create via labeled form controls"
            for label, value in [
                ("訂閱 ID", "ga10-browser"),
                ("Webhook URL", receiver_url),
                ("Workspace ID", workspace),
            ]:
                tab_to(page, page.get_by_role("textbox", name=label, exact=True))
                page.keyboard.type(value)
            checked = page.get_by_role("checkbox", name="key.revoked", exact=True)
            activate(page, checked, "Space")
            expect(checked).to_be_checked()
            assert checked.locator("..").bounding_box()["height"] >= 44
            save = page.get_by_role("button", name="儲存訂閱", exact=True)
            activate(page, save)
            one_time = page.get_by_role("heading", name="簽章金鑰", exact=True)
            expect(one_time).to_be_focused()
            assert page.locator(".admin-token-value").evaluate("(node) => node.textContent.length > 0")
            activate(page, page.get_by_role("button", name="關閉憑證", exact=True))
            expect(save).to_be_focused()
            expect(one_time).to_have_count(0)

            step = "update then rotate with single-use display"
            with page.expect_response(lambda res: res.request.method == "PUT" and res.url.endswith("/ga10-browser")) as update:
                activate(page, save)
            assert update.value.ok
            assert update.value.request.post_data_json["project_id"] is None
            expect(page.get_by_role("status").filter(has_text=f"已儲存訂閱（{workspace}）。")).to_be_visible()
            expect(one_time).to_have_count(0)
            activate(page, page.get_by_role("button", name="輪替簽章金鑰", exact=True))
            expect(one_time).to_be_focused()
            assert page.locator(".admin-token-value").evaluate("(node) => node.textContent.length > 0")

            step = "check responsive delivery and keyboard redelivery"
            activate(page, page.get_by_role("link", name="查看投遞紀錄", exact=True))
            expect(page.get_by_role("heading", name="投遞紀錄", exact=True)).to_be_focused()
            expect(one_time).to_have_count(0)
            revoke = page.request.post(f"{base}/v1/admin/workspaces/{workspace}/api-keys/{lineage}/revoke",
                                       data={"revision": int(revision)})
            assert revoke.status == 200
            refresh = page.get_by_role("button", name="重新整理", exact=True)
            activate(page, refresh)
            expect(page.get_by_text("已送達", exact=True)).to_be_visible(timeout=12000)
            redeliver = page.get_by_role("button", name="重送事件", exact=True)
            assert redeliver.bounding_box()["height"] >= 44
            assert page.locator(".event-outlet-deliveries table").evaluate("(node) => getComputedStyle(node).display") == "block"
            assert page.locator(".event-outlet-deliveries").evaluate("(node) => node.scrollWidth <= node.clientWidth")
            assert_width(page, 390)
            activate(page, redeliver)
            expect(page.get_by_text("已排入重送。", exact=True)).to_be_visible()
            expect(redeliver).to_be_focused()
            expect(page.get_by_text("已送達", exact=True)).to_be_visible(timeout=12000)

            evidence = os.getenv("GATEWAY_TEST_EVENT_SCREENSHOTS")
            if evidence:
                page.screenshot(path=str(Path(evidence) / "deliveries-390.png"))
            step = "check desktop table and return focus"
            page.set_viewport_size({"width": 1440, "height": 900})
            assert_width(page, 1440)
            assert page.locator(".event-outlet-deliveries table").evaluate("(node) => getComputedStyle(node).display") == "table"
            if evidence:
                page.screenshot(path=str(Path(evidence) / "deliveries-1440.png"))
            activate(page, page.get_by_role("link", name="返回訂閱設定", exact=True))
            expect(page.get_by_role("link", name="查看投遞紀錄", exact=True)).to_be_focused()
            expect(one_time).to_have_count(0)
        finally:
            browser.close()
except Exception as error:
    print(f"FAIL {step} ({type(error).__name__})", file=sys.stderr)
    sys.exit(1)

print("PASS GA10 admin keyboard, 390px and 1440px")
