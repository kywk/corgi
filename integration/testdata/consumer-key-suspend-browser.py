"""Exercise Key suspension and recovery via the real admin UI and Gateway."""

import os
import sys
import traceback

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    expect(target).to_be_enabled()
    for _ in range(80):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the control")


def verify_width(page, table, dialog=None):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert table.evaluate("node => node.scrollWidth <= node.clientWidth")
    if dialog:
        box = dialog.bounding_box()
        assert box and box["x"] >= 0 and box["x"] + box["width"] <= page.viewport_size["width"]
        assert dialog.evaluate("node => node.scrollWidth <= node.clientWidth")


base, workspace, project, key_id, lineage = sys.argv[1:]
key_path = f"/v1/admin/workspaces/{workspace}/api-keys/{lineage}"
step = "launch Chromium"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            for width in (1280, 390):
                step = f"{width}px open Keys"
                page = browser.new_page(viewport={"width": width, "height": 844})
                page.goto(f"{base}/#api-keys?workspace_id={workspace}")
                page.wait_for_load_state("networkidle")
                table = page.get_by_role("region", name="已核發的 API Keys", exact=True)
                row = table.get_by_role("row").filter(has=page.get_by_text(key_id, exact=True))
                revision = page.request.get(base + key_path).json()["revision"]
                pause = row.get_by_role("button", name="暫停 fixture-key", exact=True)
                expect(row.get_by_text("有效", exact=True)).to_be_visible()
                if width == 390:
                    verify_width(page, table)
                    assert pause.bounding_box()["height"] >= 44

                step = f"{width}px cancel with Escape"
                tab_to(page, pause)
                page.keyboard.press("Enter")
                dialog = page.get_by_role("dialog", name="暫停 Key", exact=True)
                expect(dialog).to_contain_text(project)
                reason = dialog.get_by_role("textbox", name="原因", exact=True)
                expect(reason).to_be_focused()
                page.keyboard.press("Escape")
                expect(dialog).to_have_count(0)
                expect(pause).to_be_focused()

                step = f"{width}px require a reason and suspend"
                page.keyboard.press("Enter")
                expect(reason).to_be_focused()
                if width == 390:
                    verify_width(page, table, dialog)
                confirm = dialog.get_by_role("button", name="確認暫停", exact=True)
                tab_to(page, confirm)
                page.keyboard.press("Enter")
                expect(reason).to_be_focused()
                expect(reason).to_have_attribute("aria-invalid", "true")
                suspension_reason = "服務維護期間停止新請求"
                page.keyboard.insert_text(suspension_reason)
                tab_to(page, confirm)
                with page.expect_response(lambda response: response.url.endswith(key_path + "/suspend") and
                                          response.request.method == "POST") as response:
                    page.keyboard.press("Enter")
                assert response.value.status == 200
                assert response.value.request.post_data_json == {"reason": suspension_reason, "revision": revision}
                assert response.value.json()["revision"] == revision + 1
                expect(dialog).to_have_count(0)
                expect(row.get_by_text("已暫停", exact=True)).to_be_visible()
                expect(row.get_by_text(suspension_reason, exact=True)).to_be_visible()
                resume = row.get_by_role("button", name="恢復 fixture-key", exact=True)
                expect(resume).to_be_focused()

                step = f"{width}px resume by keyboard"
                page.keyboard.press("Enter")
                dialog = page.get_by_role("dialog", name="恢復 Key", exact=True)
                expect(dialog.get_by_role("textbox", name="原因", exact=True)).to_be_focused()
                recovery_reason = "維護完成"
                page.keyboard.insert_text(recovery_reason)
                tab_to(page, dialog.get_by_role("button", name="確認恢復", exact=True))
                with page.expect_response(lambda response: response.url.endswith(key_path + "/resume") and
                                          response.request.method == "POST") as response:
                    page.keyboard.press("Enter")
                assert response.value.status == 200
                assert response.value.request.post_data_json == {"reason": recovery_reason, "revision": revision + 1}
                expect(dialog).to_have_count(0)
                expect(row.get_by_text("有效", exact=True)).to_be_visible()
                expect(row.get_by_text(suspension_reason, exact=True)).to_have_count(0)
                expect(pause).to_be_focused()
                page.close()
        finally:
            browser.close()
except Exception as error:
    frames = [frame for frame in traceback.extract_tb(error.__traceback__) if frame.filename == __file__]
    line = frames[-1].lineno if frames else "?"
    print(f"FAIL {step} (line {line}, {type(error).__name__})", file=sys.stderr)
    sys.exit(1)

print("PASS Key suspension and recovery by keyboard at 1280px and 390px")
