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


base, project, name, other, key, example = sys.argv[1:]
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
                return req.method == "PUT" and req.url in (base + project_path + "/availability", base + project_path + "/status")

            page.on("request", lambda req: status_writes.append(req.post_data_json) if is_status_write(req) else None)

            step = "open a Project from the list with the keyboard"
            page.goto(f"{base}/#projects?workspace_id=reports")
            table = page.get_by_role("table", name="Project 清單")
            row = table.get_by_role("row").filter(has=page.get_by_role("link", name=name, exact=True))
            link = row.get_by_role("link", name=name, exact=True)
            expect(link).to_be_visible()
            expect(row.get_by_text("啟用中", exact=True)).to_be_visible()
            tab_to(page, link)
            page.keyboard.press("Enter")
            panel = page.get_by_role("region", name="Project 狀態", exact=True)
            pause = panel.get_by_role("button", name="停用 Project", exact=True)
            resume = panel.get_by_role("button", name="啟用 Project", exact=True)
            archive = panel.get_by_role("button", name="封存 Project", exact=True)
            expect(pause).to_be_visible()
            check_width(page, (pause, archive))

            changes = []

            def toggle(target, inverse, enabled, action):
                label = target.inner_text()
                tab_to(page, target)
                page.keyboard.press("Enter")
                dialog = page.get_by_role("dialog", name="確認變更")
                expect(dialog.get_by_role("heading")).to_have_text(label)
                expect(dialog.get_by_text(project, exact=True)).to_be_visible()
                expect(dialog.get_by_text("受影響的發布目標 · 無")).to_be_visible()
                cancel = dialog.get_by_role("button", name="取消", exact=True)
                confirm = dialog.get_by_role("button", name="確認變更", exact=True)
                expect(cancel).to_be_focused()
                check_width(page, (cancel, confirm))
                revision = int(dialog.locator("p").first.inner_text().split(" · v")[-1])
                assert status_writes == changes
                tab_to(page, confirm)
                with page.expect_response(lambda response: is_status_write(response.request)) as transition:
                    page.keyboard.press("Enter")
                assert transition.value.url == base + project_path + "/availability"
                assert transition.value.status == 200
                state = transition.value.json()
                assert state["projectId"] == project
                assert state["enabled"] is enabled and state["status"] == requests[action]["status"]
                assert state["revision"] > revision
                expect(dialog).to_be_hidden()
                expect(inverse).to_be_enabled()
                expect(panel.get_by_text("變更原因 · availability", exact=True)).to_be_visible()
                expect(panel.locator("time")).to_contain_text("UTC")
                changes.append({"enabled": enabled, "revision": revision})
                assert status_writes == changes

            step = "disable and enable the Project with revision checks"
            toggle(pause, resume, False, "suspend")
            toggle(resume, pause, True, "resume")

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
                check_width(page, (reason, next_step))
                tab_to(page, next_step)
                page.keyboard.press("Enter")
                expect(reason).to_be_focused()
                assert reason.evaluate("node => node.validity.valueMissing")
                assert status_writes == changes
                page.keyboard.insert_text(requests["archive"]["reason"])
                tab_to(page, next_step)
                page.keyboard.press("Enter")
                expect(dialog.get_by_role("heading", name="確認封存 Project")).to_be_visible()
                expect(dialog.get_by_text(requests["archive"]["reason"], exact=True)).to_be_visible()
                expect(cancel).to_be_focused()
                check_width(page, (cancel, confirm))
                assert status_writes == changes

            review_archive()
            page.keyboard.press("Escape")
            expect(dialog).to_be_hidden()
            expect(archive).to_be_focused()
            expect(pause).to_be_enabled()

            step = "confirm archive and verify the archived Project and shared Key grants"
            review_archive()
            page.keyboard.press("Tab")
            expect(confirm).to_be_focused()
            with page.expect_response(lambda response: is_status_write(response.request)) as transition:
                page.keyboard.press("Enter")
            assert transition.value.status == 200
            assert transition.value.url == base + project_path + "/status"
            assert status_writes == changes + [requests["archive"]]
            expect(dialog).to_be_hidden()
            expect(panel.get_by_role("heading", name="Project 狀態", exact=True)).to_be_focused()
            expect(panel.get_by_text("此 Project 已封存，僅供查閱。", exact=True)).to_be_visible()
            expect(panel.get_by_role("button")).to_have_count(0)
            page.reload()
            expect(panel.get_by_text("此 Project 已封存，僅供查閱。", exact=True)).to_be_visible()
            tabs = page.get_by_role("navigation", name="Project 功能分頁")
            tab_to(page, tabs.get_by_role("link", name="政策與設定", exact=True))
            page.keyboard.press("Enter")
            expect(page.get_by_role("region", name="Project 資訊", exact=True)).to_be_visible()
            expect(page.get_by_role("button", name="儲存基本資料")).to_have_count(0)
            expect(page.get_by_role("button", name="儲存政策")).to_have_count(0)
            expect(panel.get_by_text("變更原因 · " + requests["archive"]["reason"], exact=True)).to_be_visible()
            expect(panel.locator("time")).to_contain_text("UTC")
            keys = page.get_by_role("link", name="專案的 API Key", exact=True)
            tab_to(page, keys)
            page.keyboard.press("Enter")
            row = page.get_by_role("row").filter(has=page.get_by_text(key, exact=True))
            summary = row.locator("summary")
            expect(summary).to_be_visible()
            tab_to(page, summary)
            page.keyboard.press("Enter")
            grants = row.get_by_role("listitem")
            expect(grants.filter(has_text=project)).to_contain_text("未授權")
            expect(grants.filter(has_text=other)).to_contain_text("可存取")

            step = "prevent new grants for the archived Project"
            tab_to(page, page.get_by_role("button", name="核發 Key", exact=True))
            page.keyboard.press("Enter")
            grant = page.get_by_role("checkbox", name=f"允許存取 {name}", exact=True)
            expect(grant).to_be_visible()
            expect(grant).to_be_disabled()
            expect(grant).not_to_be_checked()
        finally:
            browser.close()
except Exception as error:
    trace = extract_tb(error.__traceback__)
    line = next((frame.lineno for frame in reversed(trace) if frame.filename == __file__), trace[0].lineno)
    print(f"FAIL {step} ({type(error).__name__}, line {line})", file=sys.stderr)
    sys.exit(1)

print("PASS GA7 Project status keyboard and 390px")
