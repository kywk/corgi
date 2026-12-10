"""Verify lifecycle filters against a running Gateway and its admin build."""

import os
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    expect(target).to_be_enabled()
    for _ in range(80):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the control")


def rows_match(page, ids):
    table = page.get_by_role("region", name="已核發的 API Keys", exact=True)
    headers = table.get_by_role("rowheader")
    expect(headers).to_have_count(len(ids))
    for key_id in ids:
        expect(headers.filter(has_text=key_id)).to_be_visible()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert table.evaluate("node => node.scrollWidth <= node.clientWidth")


base, project, idle, expiring, active = sys.argv[1:]
step = "launch admin"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            for width in (1440, 390):
                step = f"{width}px load Key list"
                page = browser.new_page(viewport={"width": width, "height": 844})
                page.goto(f"{base}/#projects/{project}/keys?workspace_id=reports", wait_until="networkidle")
                control = page.get_by_role("combobox", name="生命週期", exact=True)
                handover = page.get_by_role("combobox", name="交接狀態", exact=True)
                rows_match(page, [idle, expiring, active])
                if width == 390:
                    assert control.bounding_box()["height"] >= 44
                    assert abs(control.bounding_box()["x"] - handover.bounding_box()["x"]) < 2

                step = f"{width}px filter idle by keyboard"
                tab_to(page, control)
                page.keyboard.press("Space")
                page.keyboard.press("ArrowDown")
                page.keyboard.press("Enter")
                expect(control).to_have_value("idle")
                expect(control).to_be_focused()
                rows_match(page, [idle])

                step = f"{width}px filter expiring by keyboard"
                page.keyboard.press("Space")
                page.keyboard.press("ArrowDown")
                page.keyboard.press("Enter")
                expect(control).to_have_value("expiring")
                expect(control).to_be_focused()
                rows_match(page, [expiring])

                step = f"{width}px clear both filters and restore focus"
                tab_to(page, handover)
                page.keyboard.press("Space")
                page.keyboard.press("ArrowDown")
                page.keyboard.press("Enter")
                expect(handover).to_have_value("pending")
                clear = page.get_by_role("button", name="清除篩選", exact=True)
                tab_to(page, clear)
                page.keyboard.press("Enter")
                expect(control).to_be_focused()
                expect(control).to_have_value("")
                expect(handover).to_have_value("")
                rows_match(page, [idle, expiring, active])
                page.close()
        finally:
            browser.close()
except Exception as error:
    trace = extract_tb(error.__traceback__)
    line = next(frame.lineno for frame in reversed(trace) if frame.filename == __file__)
    print(f"FAIL {step} ({type(error).__name__}, line {line})", file=sys.stderr)
    sys.exit(1)

print("PASS Key lifecycle filters by keyboard at 1440px and 390px")
