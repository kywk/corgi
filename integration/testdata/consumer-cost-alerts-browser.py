"""Set and remove a cost alert in the deployed Key details with the keyboard."""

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
    raise RuntimeError("target is outside the tab order")


base, project, key_id, lineage, name, period, warning = sys.argv[1:]
path = f"/v1/admin/workspaces/reports/projects/{project}/api-keys/{lineage}/cost-alerts/USD"
step = "launch"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            for width in (1440, 390):
                step = f"{width}px open Key details"
                page = browser.new_page(viewport={"width": width, "height": 844})
                page.goto(f"{base}/#api-keys?workspace_id=reports&project_id={project}")
                page.wait_for_load_state("networkidle")
                row = page.get_by_role("row").filter(has=page.get_by_text(key_id, exact=True))
                trigger = row.get_by_role("button", name=f"設定 {name} 的成本警示", exact=True)
                expect(trigger).to_be_visible()
                tab_to(page, trigger)
                page.keyboard.press("Enter")
                dialog = page.get_by_role("dialog", name="Key 成本警示", exact=True)
                currency = dialog.get_by_role("textbox", name="幣別", exact=True)
                cycle = dialog.get_by_role("combobox", name="週期（UTC）", exact=True)
                amount = dialog.get_by_role("textbox", name="警示門檻（微單位）", exact=True)
                save = dialog.get_by_role("button", name="儲存門檻", exact=True)
                remove = dialog.get_by_role("button", name="移除門檻", exact=True)
                scope = dialog.get_by_role("combobox", name="警示專案", exact=True)
                expect(scope).to_be_focused()
                expect(scope).to_have_value(project)
                expect(dialog.get_by_text(lineage, exact=True)).to_be_visible()
                page.keyboard.press("Tab")
                expect(currency).to_be_focused()
                expect(dialog.get_by_text("譜系 ID", exact=False)).to_be_visible()
                assert page.evaluate("width => innerWidth === width && document.documentElement.scrollWidth <= width", width)
                if width == 390:
                    box = dialog.bounding_box()
                    assert box["x"] >= 0 and box["x"] + box["width"] <= width
                    for control in (trigger, scope, currency, cycle, amount, save, remove):
                        assert control.bounding_box()["height"] >= 44

                step = f"{width}px validate and submit with the keyboard"
                page.keyboard.type("usd")
                expect(currency).to_have_value("USD")
                page.keyboard.press("Tab")
                expect(cycle).to_be_focused()
                page.keyboard.press("Space")
                page.keyboard.press("End" if period == "day" else "Home")
                page.keyboard.press("Enter")
                expect(cycle).to_have_value(period)
                page.keyboard.press("Tab")
                expect(amount).to_be_focused()
                page.keyboard.type("-1")
                page.keyboard.press("Enter")
                assert amount.evaluate("node => node.validity.patternMismatch")
                expect(amount).to_be_focused()
                page.keyboard.press("ControlOrMeta+A")
                page.keyboard.type(warning)
                tab_to(page, save)
                with page.expect_response(lambda res: res.request.method == "PUT" and res.url.endswith(path)) as saved:
                    page.keyboard.press("Enter")
                assert saved.value.status == 200
                assert saved.value.request.post_data_json == {"period": period, "warning_micros": warning}
                expect(dialog.get_by_role("status")).to_have_text("已儲存 USD 成本警示門檻。")

                step = f"{width}px remove and restore focus"
                tab_to(page, remove)
                with page.expect_response(lambda res: res.request.method == "DELETE" and res.url.endswith(path)) as removed:
                    page.keyboard.press("Enter")
                assert removed.value.status == 204
                expect(dialog.get_by_role("status")).to_have_text("已移除 USD 成本警示門檻。")
                page.keyboard.press("Escape")
                expect(dialog).to_be_hidden()
                expect(trigger).to_be_focused()
                page.close()
        finally:
            browser.close()
except Exception as error:
    line = extract_tb(error.__traceback__)[0].lineno
    sys.exit(f"{step} ({type(error).__name__}, line {line})")
