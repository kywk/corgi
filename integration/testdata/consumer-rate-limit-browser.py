"""Exercise GA16 in the built admin UI against the test Gateway."""

import os
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    for _ in range(90):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard could not reach the expected control")


def type_number(page, control, value):
    tab_to(page, control)
    page.keyboard.press("ControlOrMeta+A")
    page.keyboard.insert_text(str(value))


def check_mobile_width(page):
    assert page.evaluate("innerWidth === 390 && document.documentElement.scrollWidth <= innerWidth")


def response_for(method, path):
    return lambda response: response.request.method == method and response.url.endswith(path)


base, project_id, lineage = sys.argv[1:]
project_path = f"/v1/admin/workspaces/reports/projects/{project_id}"
step = "open Project policy"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(
            headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE")
        )
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            page.goto(f"{base}/#projects/{project_id}/policy?workspace_id=reports")
            form = page.get_by_role("form", name="編輯任務政策", exact=True)
            concurrency_ceiling = form.get_by_role("spinbutton", name="平台上限 · 併行上限", exact=True)
            rate_ceiling = form.get_by_role("spinbutton", name="平台上限 · 每秒請求數", exact=True)
            expect(rate_ceiling).to_have_value("0")
            check_mobile_width(page)

            step = "save Project limits by keyboard"
            type_number(page, concurrency_ceiling, 3)
            type_number(page, rate_ceiling, 8)
            tab_to(page, form.get_by_role("button", name="儲存政策", exact=True))
            with page.expect_response(response_for("PUT", project_path + "/policy")) as update:
                page.keyboard.press("Enter")
            assert update.value.status == 200
            limits = update.value.json()["limits"]
            assert limits["rate_limit_rps"] == 8 and limits["max_concurrency"] == 3
            expect(rate_ceiling).to_have_value("8")
            check_mobile_width(page)

            step = "open Key limits by keyboard"
            page.goto(f"{base}/#api-keys?workspace_id=reports&project_id={project_id}")
            trigger = page.get_by_role("button", name="設定 fixture-key 的流量限制", exact=True)
            expect(trigger).to_be_enabled()
            tab_to(page, trigger)
            assert trigger.evaluate("node => node.getBoundingClientRect().height >= 44")
            page.keyboard.press("Enter")
            editor = page.get_by_role("form", name="設定 Key 流量限制", exact=True)
            expect(editor.get_by_role("heading")).to_be_focused()
            rps = editor.get_by_role("spinbutton", name="每秒請求數上限", exact=True)
            concurrency = editor.get_by_role("spinbutton", name="並行上限", exact=True)
            expect(rps).to_have_value("0")
            expect(concurrency).to_have_value("0")
            check_mobile_width(page)

            step = "reject excess and save both limits"
            patches = []
            page.on("request", lambda req: patches.append(req.url) if req.method == "PATCH" else None)
            # Workspace Key limits are independent of the Project ceiling.
            assert rps.get_attribute("max") == str(2**53 - 1)
            type_number(page, rps, 2**53)
            submit = editor.get_by_role("button", name="儲存流量限制", exact=True)
            tab_to(page, submit)
            page.keyboard.press("Enter")
            expect(rps).to_be_focused()
            assert rps.evaluate("node => node.validity.rangeOverflow")
            assert not patches
            type_number(page, rps, 4)
            type_number(page, concurrency, 2)
            tab_to(page, submit)
            key_path = f"/v1/admin/workspaces/reports/api-keys/{lineage}"
            with page.expect_response(response_for("PATCH", key_path)) as update:
                page.keyboard.press("Enter")
            assert update.value.status == 200
            assert patches == [base + key_path]
            patch = update.value.request.post_data_json
            assert patch["revision"] > 0
            assert patch == {"revision": patch["revision"], "rateLimitRps": 4, "maxConcurrency": 2}
            expect(trigger).to_be_focused()
            expect(page.get_by_text("已更新「fixture-key」的流量限制。", exact=True)).to_be_visible()

            step = "read saved values after reopening and cancel"
            page.reload()
            expect(trigger).to_be_enabled()
            tab_to(page, trigger)
            page.keyboard.press("Enter")
            expect(rps).to_have_value("4")
            expect(concurrency).to_have_value("2")
            tab_to(page, editor.get_by_role("button", name="取消", exact=True))
            page.keyboard.press("Enter")
            expect(trigger).to_be_focused()
            check_mobile_width(page)
        finally:
            browser.close()
except Exception as error:
    frame = next((item for item in reversed(extract_tb(error.__traceback__)) if item.filename == __file__), None)
    print(f"GA16 browser failed during {step} ({type(error).__name__}, line {frame.lineno if frame else '?'})")
    sys.exit(1)

print("GA16 browser PASS: Project ceiling, Key limits, native validation, keyboard focus and 390px layout.")
