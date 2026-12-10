"""Verify Project status changes and the two-step archive at 390px."""

import json
import os
from pathlib import Path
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


def check_width(page, controls):
    assert page.evaluate("innerWidth === 390 && document.documentElement.scrollWidth <= 390")
    for control in controls:
        box = control.bounding_box()
        assert box and box["x"] >= 0 and box["x"] + box["width"] <= 390 and box["height"] >= 44


base, project, key, example = sys.argv[1:]
project_path = f"/v1/admin/workspaces/reports/projects/{project}"
step = "read the Project status examples"
try:
    requests = json.loads(Path(example).read_text(encoding="utf-8"))
    with sync_playwright() as playwright:
        step = "launch Chromium"
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            status_writes = []

            def is_status_write(req):
                return req.method == "PUT" and req.url.endswith(project_path + "/status")

            page.on("request", lambda req: status_writes.append(req.post_data_json) if is_status_write(req) else None)

            step = "open a Project from the list with the keyboard"
            page.goto(f"{base}/#projects?workspace_id=reports")
            table = page.get_by_role("table", name="Project 清單")
            link = table.get_by_role("link", name=project, exact=True)
            expect(link).to_be_visible()
            expect(table.get_by_text("啟用中", exact=True)).to_be_visible()
            tab_to(page, link)
            page.keyboard.press("Enter")
            panel = page.get_by_role("region", name="Project 狀態", exact=True)
            pause = panel.get_by_role("button", name="暫停 Project", exact=True)
            resume = panel.get_by_role("button", name="恢復 Project", exact=True)
            archive = panel.get_by_role("button", name="封存 Project", exact=True)
            expect(pause).to_be_visible()
            check_width(page, (pause, archive))

            def submit(target, action, visible_label):
                label = target.inner_text()
                tab_to(page, target)
                page.keyboard.press("Enter")
                dialog = page.get_by_role("dialog")
                reason = dialog.get_by_role("textbox", name="變更原因")
                confirm = dialog.get_by_role("button", name=label, exact=True)
                expect(reason).to_be_focused()
                check_width(page, (reason, confirm))
                if action == "suspend":
                    tab_to(page, confirm)
                    page.keyboard.press("Enter")
                    expect(reason).to_be_focused()
                    assert not status_writes
                page.keyboard.insert_text(requests[action]["reason"])
                tab_to(page, confirm)
                with page.expect_response(lambda response: is_status_write(response.request)) as transition:
                    page.keyboard.press("Enter")
                assert transition.value.status == 200
                expect(dialog).to_be_hidden()
                expect(panel.locator("dt + dd .status-badge")).to_have_text(visible_label)
                expect(panel.get_by_text(requests[action]["reason"], exact=True)).to_be_visible()
                expect(panel.locator("time")).to_contain_text("UTC")

            step = "suspend with a required reason and resume"
            submit(pause, "suspend", "已暫停")
            submit(resume, "resume", "啟用中")

            step = "review the consequences without saving and cancel with Escape"
            tab_to(page, archive)
            dialog = page.get_by_role("dialog")
            reason = dialog.get_by_role("textbox", name="變更原因")
            next_step = dialog.get_by_role("button", name="繼續封存", exact=True)
            cancel = dialog.get_by_role("button", name="取消", exact=True)
            confirm = dialog.get_by_role("button", name="確認封存", exact=True)

            def review_archive():
                page.keyboard.press("Enter")
                expect(reason).to_be_focused()
                page.keyboard.insert_text(requests["archive"]["reason"])
                tab_to(page, next_step)
                page.keyboard.press("Enter")
                expect(dialog.get_by_role("heading", name="確認封存 Project")).to_be_visible()
                expect(dialog.get_by_text(requests["archive"]["reason"], exact=True)).to_be_visible()
                expect(cancel).to_be_focused()
                check_width(page, (cancel, confirm))
                assert status_writes == [requests["suspend"], requests["resume"]]

            review_archive()
            page.keyboard.press("Escape")
            expect(dialog).to_be_hidden()
            expect(archive).to_be_focused()
            expect(panel.locator("dt + dd .status-badge")).to_have_text("啟用中")

            step = "confirm archive and verify the archived Project and revoked Key stay readable"
            review_archive()
            page.keyboard.press("Tab")
            expect(confirm).to_be_focused()
            with page.expect_response(lambda response: is_status_write(response.request)) as transition:
                page.keyboard.press("Enter")
            assert transition.value.status == 200
            assert status_writes == [requests["suspend"], requests["resume"], requests["archive"]]
            expect(dialog).to_be_hidden()
            expect(panel.get_by_role("heading", name="Project 狀態", exact=True)).to_be_focused()
            expect(panel.locator("dt + dd .status-badge")).to_have_text("已封存")
            expect(panel.get_by_role("button")).to_have_count(0)
            page.reload()
            expect(panel.locator("dt + dd .status-badge")).to_have_text("已封存")
            tabs = page.get_by_role("navigation", name="Project 功能分頁")
            tab_to(page, tabs.get_by_role("link", name="政策與設定", exact=True))
            page.keyboard.press("Enter")
            expect(page.get_by_role("region", name="Project 資訊", exact=True)).to_be_visible()
            expect(page.get_by_role("button", name="儲存基本資料")).to_have_count(0)
            keys = tabs.get_by_role("link", name="Keys 與治理", exact=True)
            tab_to(page, keys)
            page.keyboard.press("Enter")
            expect(page.get_by_role("row").filter(has=page.locator("th > code").filter(has_text=key))
                   .get_by_text("已撤銷", exact=True)).to_be_visible()
            expect(page.get_by_role("button", name="核發 Key", exact=True)).to_have_count(0)
        finally:
            browser.close()
except Exception as error:
    trace = extract_tb(error.__traceback__)
    line = next((frame.lineno for frame in reversed(trace) if frame.filename == __file__), trace[0].lineno)
    print(f"FAIL {step} ({type(error).__name__}, line {line})", file=sys.stderr)
    sys.exit(1)

print("PASS GA7 Project status keyboard and 390px")
