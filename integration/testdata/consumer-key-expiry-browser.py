"""Verify the actual Key page and its revocation action at 390px."""

import os
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright


def activate(page, target):
    expect(target).to_be_enabled()
    for _ in range(80):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            page.keyboard.press("Enter")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the control")


base, workspace, project, key_id, lineage, expired_at = sys.argv[1:]
step = "launch admin"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            page.goto(f"{base}/#api-keys?workspace_id={workspace}")
            page.wait_for_load_state("networkidle")
            step = "read expiry and status"
            table = page.get_by_role("region", name="已核發的 API Keys", exact=True)
            row = table.get_by_role("row").filter(has=page.get_by_text(key_id, exact=True)).filter(
                has=page.get_by_text("已過期", exact=True)
            )
            expect(row.locator(f'time[datetime="{expired_at}"]')).to_contain_text("UTC")
            path = f"{base}/v1/admin/workspaces/{workspace}/api-keys/{lineage}"
            expired = page.request.get(path).json()
            assert expired["id"] == key_id and expired["expiresAt"] == expired_at
            assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
            assert table.evaluate("node => node.scrollWidth <= node.clientWidth")

            step = "revoke by keyboard"
            revoke = row.get_by_role("button", name="撤銷 Expiry browser fixture", exact=True)
            assert revoke.bounding_box()["height"] >= 44
            activate(page, revoke)
            dialog = page.get_by_role("dialog", name="撤銷 Key", exact=True)
            reason = dialog.get_by_role("textbox", name="撤銷原因", exact=True)
            expect(reason).to_be_focused()
            expect(dialog).to_contain_text("撤銷後無法恢復，將拒絕所有新請求。")
            expect(dialog).to_contain_text(project)
            confirm = dialog.get_by_role("button", name="確認撤銷", exact=True)
            expect(confirm).to_be_disabled()
            note = "到期後撤銷"
            page.keyboard.insert_text(note)
            with page.expect_response(lambda r: r.url == path + "/revoke" and r.request.method == "POST") as revoked:
                activate(page, confirm)
            assert revoked.value.status == 200
            assert revoked.value.request.post_data_json == {"revision": expired["revision"], "reason": note}
            expect(table.get_by_role("row").filter(has=page.get_by_text(key_id, exact=True))).to_contain_text("已撤銷")
            expect(page.get_by_role("heading", name="API Keys", exact=True)).to_be_focused()
        finally:
            browser.close()
except Exception as error:
    print(f"FAIL {step} ({type(error).__name__}, line {extract_tb(error.__traceback__)[0].lineno})", file=sys.stderr)
    sys.exit(1)

print("PASS Key expiry and revocation at 390px by keyboard")
