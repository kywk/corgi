"""SP13 runs with a named workspace administrator and a live Gateway."""
import json
import re
import sys

from playwright.sync_api import expect, sync_playwright


def check(browser, cfg, phase):
    session = cfg["session"]
    width = 1440 if phase == "enable" else 390
    page = browser.new_page(ignore_https_errors=True, viewport={"width": width, "height": 844})
    page.context.add_cookies(session["cookies"])
    page.set_default_timeout(6000)
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.on("dialog", lambda dialog: dialog.accept())
    route = f'/#projects/{cfg["project"]}/subprojects?workspace_id={cfg["workspace"]}'
    page.goto(session["origin"] + route, wait_until="networkidle")
    switch = page.get_by_role("switch", name=re.compile(re.escape(cfg["client"])))
    if phase == "enable":
        expect(page.get_by_text("尚無子專案", exact=True)).to_be_visible()
        expect(switch).not_to_be_checked()
        switch.press("Space")
        expect(switch).to_be_checked()
        page.reload(wait_until="networkidle")
        expect(switch).to_be_checked()
    else:
        row = page.locator(".subproject-row")
        expect(row).to_contain_text("WS-001")
        expect(row).to_contain_text("待配置")
        search = page.locator(".subprojects").get_by_role("searchbox")
        search.fill("missing")
        expect(row).to_have_count(0)
        search.fill("結帳")
        row.locator("summary").press("Enter")
        expect(row).to_contain_text(cfg["client"])
        switch.press("Space")
        expect(switch).not_to_be_checked()
        expect(row).to_have_count(1)
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert not errors, errors


with sync_playwright() as playwright:
    browser = playwright.chromium.launch()
    check(browser, json.load(sys.stdin), sys.argv[1])
    browser.close()
