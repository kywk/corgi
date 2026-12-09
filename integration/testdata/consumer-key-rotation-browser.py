"""Exercise the deployed Key rotation form with keyboard input at 390px."""

from datetime import datetime, timedelta, timezone
import os
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    for _ in range(80):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the expected control")


def set_days(page, amount):
    page.keyboard.press("ControlOrMeta+A")
    page.keyboard.type(str(amount))


def parse_utc(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


base, project_id, key_id, days = sys.argv[1:]
keys_path = f"/v1/admin/workspaces/reports/projects/{project_id}/keys"
step = "open Keys at 390px"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            page.goto(f"{base}/#projects/{project_id}/keys?workspace_id=reports")
            page.wait_for_load_state("networkidle")
            old_row = page.get_by_role("row").filter(has=page.locator("th > code").filter(has_text=key_id))
            trigger = old_row.get_by_role("button", name="輪替 fixture-key")
            dialog = page.get_by_role("dialog", name="輪替 Key", exact=True)
            overlap = dialog.get_by_role("spinbutton", name="重疊期（天）", exact=True)
            confirm = dialog.get_by_role("button", name="確認輪替", exact=True)
            cancel = dialog.get_by_role("button", name="取消", exact=True)
            expect(trigger).to_be_visible()
            assert page.evaluate("innerWidth === 390 && document.documentElement.scrollWidth <= 390")

            step = "open the dialog and cancel with Escape"
            tab_to(page, trigger)
            page.keyboard.press("Enter")
            expect(overlap).to_be_focused()
            expect(overlap).to_have_value("")
            box = dialog.bounding_box()
            assert box["x"] >= 0 and box["x"] + box["width"] <= 390
            for control in (overlap, cancel, confirm):
                assert control.bounding_box()["height"] >= 44
            page.keyboard.press("Escape")
            expect(dialog).to_be_hidden()
            expect(trigger).to_be_focused()

            step = "check the overlap limit"
            page.keyboard.press("Enter")
            expect(overlap).to_be_focused()
            estimate = dialog.locator("output time")
            set_days(page, 91)
            expect(overlap).to_have_value("91")
            with page.expect_response(lambda res: res.request.method == "POST" and
                                      res.url.endswith(f"{keys_path}/{key_id}/rotate")) as response:
                page.keyboard.press("Enter")
            assert response.value.status == 400
            expect(dialog).to_be_visible()

            step = "edit the overlap and check the preview"
            set_days(page, days)
            expect(overlap).to_have_value(days)
            expected_date = datetime.now(timezone.utc) + timedelta(days=int(days))
            assert abs(parse_utc(estimate.get_attribute("datetime")) - expected_date) < timedelta(seconds=30)

            step = "submit the rotation with the keyboard"
            page.keyboard.press("Tab")
            expect(cancel).to_be_focused()
            page.keyboard.press("Tab")
            expect(confirm).to_be_focused()
            with page.expect_response(lambda res: res.request.method == "POST" and
                                      res.url.endswith(f"{keys_path}/{key_id}/rotate")) as response:
                page.keyboard.press("Enter")
            assert response.value.status == 201
            assert response.value.request.post_data_json == {"overlap_days": int(days)}

            step = "read the scheduled time and dismiss the one-time value"
            issued = page.get_by_role("heading", name="已核發 API Key", exact=True)
            expect(issued).to_be_focused()
            assert page.locator(".admin-token-value").evaluate("node => node.textContent.length > 0")
            keys = page.request.get(f"{base}{keys_path}").json()["keys"]
            predecessor = next(key for key in keys if key["id"] == key_id)
            successor = next(key for key in keys if key["supersedes_key_id"] == key_id)
            assert parse_utc(predecessor["revoke_after"]) - parse_utc(successor["created_at"]) == timedelta(days=int(days))
            scheduled = old_row.locator("dl > div").filter(has_text="預定撤銷").locator("time")
            expect(scheduled).to_have_attribute("datetime", predecessor["revoke_after"])
            expect(trigger).to_have_count(0)
            tab_to(page, page.get_by_role("button", name="關閉憑證", exact=True))
            page.keyboard.press("Enter")
            expect(issued).to_have_count(0)
            expect(page.get_by_role("heading", name="API Keys", exact=True)).to_be_focused()
            page.reload()
            expect(scheduled).to_be_visible()
            expect(issued).to_have_count(0)
        finally:
            browser.close()
except Exception as error:
    line = extract_tb(error.__traceback__)[0].lineno
    print(f"FAIL {step} ({type(error).__name__}, line {line})", file=sys.stderr)
    sys.exit(1)

print("PASS GA3 admin keyboard and 390px")
