"""Accept the periodic Key review page against a real Gateway."""

import json
import os
from pathlib import Path
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright


def tab_to(page, control):
    expect(control).to_be_enabled()
    for _ in range(80):
        if control.evaluate("node => node === document.activeElement"):
            assert control.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the control")


def check_width(page, region):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert region.evaluate("node => node.scrollWidth <= node.clientWidth")


def open_review(page, dialog, lineage):
    path = f"/v1/admin/workspaces/{workspace}/api-keys/{lineage}"
    with page.expect_response(lambda r: r.request.method == "GET" and r.url.endswith(path)) as detail:
        page.keyboard.press("Enter")
    assert detail.value.status == 200
    key = detail.value.json()
    assert key["workspaceId"] == workspace and key["lineageId"] == lineage
    # The outcome radios are disabled while the grant details load.
    expect(dialog.get_by_role("textbox", name="複核備註", exact=True)).to_be_focused()
    keep = dialog.get_by_role("radio", name="保留譜系", exact=True)
    expect(keep).to_be_enabled()
    expect(keep).to_be_checked()
    page.keyboard.press("Shift+Tab")
    expect(keep).to_be_focused()
    return key["revision"]


def capture(page, state):
    if directory := os.getenv("GATEWAY_TEST_KEY_REVIEW_SCREENSHOTS"):
        page.screenshot(path=Path(directory) / f"ga12-{state}.png", full_page=True)


base, workspace, due, overdue, fixture = sys.argv[1:]
step = "read fixture and launch Chromium"
try:
    examples = json.loads(Path(fixture).read_text(encoding="utf-8"))
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            step = "1280px review list"
            desktop = browser.new_page(viewport={"width": 1280, "height": 900})
            desktop.goto(f"{base}/#key-reviews")
            desktop.wait_for_load_state("networkidle")
            table = desktop.get_by_role("region", name="Key 定期複核清單", exact=True)
            expect(table.get_by_text(due, exact=True)).to_be_visible()
            check_width(desktop, table)
            capture(desktop, "1280-due")
            desktop.close()

            step = "390px keyboard navigation to the review list"
            page = browser.new_page(viewport={"width": 390, "height": 844}, has_touch=True)
            page.goto(f"{base}/#projects")
            page.wait_for_load_state("networkidle")
            tab_to(page, page.get_by_role("button", name="導覽", exact=True))
            page.keyboard.press("Enter")
            tab_to(page, page.get_by_role("link", name="Key 複核", exact=True))
            page.keyboard.press("Enter")
            statuses = page.get_by_role("group", name="複核狀態", exact=True)
            due_status = statuses.get_by_role("radio", name="到期", exact=True)
            overdue_status = statuses.get_by_role("radio", name="逾期", exact=True)
            done_status = statuses.get_by_role("radio", name="已完成", exact=True)
            expect(due_status).to_be_checked()
            table = page.get_by_role("region", name="Key 定期複核清單", exact=True)
            expect(table.get_by_text(due, exact=True)).to_be_visible()
            expect(table.get_by_text(overdue, exact=True)).to_have_count(0)
            check_width(page, table)
            capture(page, "390-due")

            step = "Escape returns focus and an empty note stays invalid"
            trigger = table.get_by_role("button", name=f"確認複核 {due}", exact=True)
            assert trigger.bounding_box()["height"] >= 44
            tab_to(page, trigger)
            dialog = page.get_by_role("dialog", name="確認 Key 複核", exact=True)
            choice = dialog.get_by_role("group", name="複核結果", exact=True)
            open_review(page, dialog, due)
            page.keyboard.press("Escape")
            expect(dialog).to_have_count(0)
            expect(trigger).to_be_focused()
            examples["keep"]["revision"] = open_review(page, dialog, due)
            note = dialog.get_by_role("textbox", name="複核備註", exact=True)
            keep = dialog.get_by_role("button", name="確認保留", exact=True)
            tab_to(page, keep)
            page.keyboard.press("Enter")
            expect(note).to_be_focused()
            expect(note).to_have_attribute("aria-invalid", "true")
            check_width(page, dialog)

            step = "save keep using the example and return to the filter"
            page.keyboard.insert_text(examples["keep"]["note"])
            tab_to(page, keep)
            with page.expect_response(lambda r: r.request.method == "POST" and r.url.endswith("/attest")) as saved:
                page.keyboard.press("Enter")
            assert saved.value.status == 200 and saved.value.request.post_data_json == examples["keep"]
            expect(due_status).to_be_focused()
            expect(table.get_by_text(due, exact=True)).to_be_visible()
            expect(page.get_by_text("已保留譜系並排定下次複核。", exact=True)).to_be_visible()

            step = "filter overdue and confirm revocation"
            page.keyboard.press("ArrowRight")
            expect(overdue_status).to_be_checked()
            expect(table.get_by_text(overdue, exact=True)).to_be_visible()
            check_width(page, table)
            capture(page, "390-overdue")
            tab_to(page, table.get_by_role("button", name=f"確認複核 {overdue}", exact=True))
            examples["revoke"]["revision"] = open_review(page, dialog, overdue)
            page.keyboard.press("ArrowRight")
            expect(choice.get_by_role("radio", name="撤銷譜系", exact=True)).to_be_checked()
            expect(dialog.get_by_text("將撤銷整個譜系的有效 Key，且無法恢復。", exact=True)).to_be_visible()
            tab_to(page, note)
            page.keyboard.insert_text(examples["revoke"]["note"])
            revoke = dialog.get_by_role("button", name="確認撤銷", exact=True)
            tab_to(page, revoke)
            with page.expect_response(lambda r: r.request.method == "POST" and r.url.endswith("/attest")) as saved:
                page.keyboard.press("Enter")
            assert saved.value.status == 200 and saved.value.request.post_data_json == examples["revoke"]
            expect(overdue_status).to_be_focused()

            step = "read completed records at 390px"
            page.keyboard.press("ArrowRight")
            expect(done_status).to_be_checked()
            for example in examples.values():
                expect(table.get_by_text(example["note"], exact=True)).to_be_visible()
            assert table.get_by_role("button", name="確認複核").count() == 0
            check_width(page, table)
            capture(page, "390-done")
        finally:
            browser.close()
except Exception as exc:
    line = next(frame.lineno for frame in reversed(extract_tb(exc.__traceback__)) if frame.filename == __file__)
    print(f"GA12 browser: {step} failed at line {line} ({type(exc).__name__})", file=sys.stderr)
    sys.exit(1)

print("GA12 browser: 1280px list and 390px keyboard due, overdue and completed review flows passed")
