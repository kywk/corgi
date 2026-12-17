"""Exercise the built budget page with an isolated Gateway and directory."""
import json
import os
import sys

from playwright.sync_api import expect, sync_playwright


def check(page, cfg, role):
    session = cfg["session"]
    page.context.add_cookies(session["cookies"])
    page.goto(session["origin"] + "/#costs?workspace_id=" + cfg["workspace"] + "&view=task-budgets")
    heading = page.get_by_text("任務成功費彙總（TWD）", exact=True)
    expect(heading).to_be_visible()
    edit = page.get_by_role("button", name="編輯預算")
    if role == "business manager":
        expect(edit).to_have_count(0)
        expect(page.locator('[name=scope] option[value=parent]')).to_have_count(0)
        return
    page.select_option('[name=scope]', "parent")
    page.fill('[name=subject_id]', cfg["parent"])
    page.select_option('[name=period]', "day")
    page.get_by_role("button", name="查詢預算").press("Enter")
    expect(page.get_by_text("母案共用池 · " + cfg["parent"])).to_be_visible()
    edit.press("Enter")
    page.select_option('[name=mode]', "hard")
    page.fill('[name=limit_minor]', str(cfg["fee"]))
    page.fill('[name=reason]', "驗證未結預留")
    with page.expect_response(lambda r: r.request.method == "PUT" and r.url.endswith("/task-budgets")) as saved:
        page.get_by_role("button", name="儲存預算").press("Enter")
    assert saved.value.status == 200, saved.value.status
    assert saved.value.json()["reserved_minor"] == str(cfg["fee"])
    expect(page.get_by_text("已達硬上限", exact=True)).to_be_visible()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")


if __name__ == "__main__":
    config = json.load(sys.stdin)
    with sync_playwright() as playwright:
        engine = os.environ.get("CORGI_SUBPROJECT_BROWSER", "chromium")
        browser = {"chromium": playwright.chromium, "webkit": playwright.webkit}[engine].launch()
        page = browser.new_page(ignore_https_errors=True, viewport={"width": config["width"], "height": 844})
        page.set_default_timeout(8000)
        check(page, config, sys.argv[1])
        browser.close()
