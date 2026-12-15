"""Check the scoped, read-only workflow view on a local EA7 fixture."""

import os
from pathlib import Path
import re
import sys

from playwright.sync_api import expect, sync_playwright


def screenshot(page, name):
    directory = os.environ.get("GATEWAY_TEST_EA7_SCREENSHOTS")
    if directory:
        page.screenshot(path=str(Path(directory) / f"{name}.png"), full_page=True)


def main():
    base, run_id, outside_id, project_id = sys.argv[1:]
    scope = f"?workspace_id=alpha&project_id={project_id}"
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(
            executable_path=os.environ.get("GATEWAY_TEST_BROWSER_EXECUTABLE"), headless=True
        )
        desktop = browser.new_context(
            extra_http_headers={"X-EA7-Actor": "operator"},
            viewport={"width": 1440, "height": 960},
        )
        page = desktop.new_page()
        page.goto(f"{base}#scope{scope}")
        page.wait_for_load_state("networkidle")
        entry = page.get_by_role("navigation").get_by_role("link", name="執行紀錄", exact=True)
        entry.focus()
        entry.press("Enter")
        page.wait_for_url(f"{base}#workflows{scope}")
        expect(page.get_by_role("heading", name="工作流程", exact=True)).to_be_visible()
        table = page.get_by_role("table", name="工作流程執行清單")
        expect(table.get_by_role("rowheader")).to_have_count(1)
        expect(table.get_by_text("待宿主對帳", exact=True)).to_be_visible()
        expect(table.get_by_text(outside_id)).to_have_count(0)
        screenshot(page, "ea7-list")

        run = table.get_by_role("link", name=run_id, exact=False)
        run.focus()
        run.press("Enter")
        expect(page.get_by_role("heading", name="工作流程執行", exact=True)).to_be_visible()
        expect(page.get_by_role("table", name="工作流委派步驟").get_by_role("rowheader")).to_have_count(2)
        expect(page.get_by_text("待宿主對帳", exact=True)).to_be_visible()
        expect(page.get_by_text("正式宿主待簽認", exact=False)).to_be_visible()
        expect(page.get_by_role("button", name="核准", exact=True)).to_have_count(0)
        expect(page.get_by_text("fixture:browser-summary")).to_have_count(0)
        page.reload()
        expect(page.get_by_text("待宿主對帳", exact=True)).to_be_visible()
        expect(page.locator("dd time").first).to_have_attribute("datetime", re.compile(r".+Z$"))
        screenshot(page, "ea7-detail")

        with page.expect_response(lambda response: response.url.endswith(f"/workflow-runs/{outside_id}{scope}")) as denied:
            page.goto(f"{base}#workflows/{outside_id}{scope}")
        assert denied.value.status == 404
        expect(page.get_by_text("找不到或無權存取。", exact=True)).to_be_visible()
        expect(page.get_by_text(outside_id)).to_have_count(0)

        mobile = browser.new_page(
            extra_http_headers={"X-EA7-Actor": "operator"},
            viewport={"width": 390, "height": 844},
        )
        mobile.goto(f"{base}#workflows{scope}")
        region = mobile.get_by_role("region", name="工作流程執行清單")
        expect(region).to_be_visible()
        region.focus()
        expect(region).to_be_focused()
        region.press("ArrowRight")
        mobile.wait_for_function("node => node.scrollLeft > 0", arg=region.element_handle())
        assert mobile.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
        screenshot(mobile, "ea7-mobile-list")

        auditor = browser.new_page(extra_http_headers={"X-EA7-Actor": "auditor"})
        auditor.goto(f"{base}#workflows/{run_id}{scope}")
        expect(auditor.get_by_role("heading", name="目前無法存取這個頁面")).to_be_visible()
        expect(auditor.get_by_role("navigation").get_by_role("link", name="執行紀錄", exact=True)).to_have_count(0)
        browser.close()
    print("EA7 Playwright passed: scoped list/detail, keyboard, mobile scrolling, reload and access denial.")


if __name__ == "__main__":
    main()
