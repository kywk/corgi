"""Run against the VITE_ENTERPRISE_FIXTURES preview only."""
import os
from pathlib import Path
import sys
from playwright.sync_api import expect, sync_playwright


def verify(browser, url, width):
    page = browser.new_page(viewport={"width": width, "height": 844})
    page.set_default_timeout(4000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(url)
    entry = page.get_by_role("button", name="Rudy", exact=True)
    entry.click()
    panel = page.get_by_role("dialog", name="Rudy", exact=True)
    expect(panel.get_by_text("模擬對話")).to_be_visible()
    box = panel.locator("textarea")
    expect(box).to_be_visible()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert panel.evaluate("e => e.scrollWidth <= e.clientWidth")
    folder = os.getenv("RUDY_BROWSER_SCREENSHOTS")
    if folder:
        page.screenshot(path=Path(folder) / f"rudy-{width}.png")
    box.fill("在哪裡查看成本？")
    box.press("Enter")
    expect(panel.locator("article")).to_have_count(1)
    box.fill("如何新增 Workspace？")
    panel.get_by_role("link", name="前往 成本與預算").click()
    page.wait_for_url("**/#costs*")
    if width < 1100:
        expect(panel).to_be_hidden()
        entry.click()
    expect(box).to_have_value("如何新增 Workspace？")
    expect(panel.locator(".rudy-location")).to_contain_text("成本與預算")
    box.press("Enter")
    expect(panel.locator("article")).to_have_count(2)
    if folder:
        page.screenshot(path=Path(folder) / f"thread-{width}.png")
    panel.get_by_text("在這裡新增 Workspace").click()
    panel.locator('input[name=id]').fill("preview-test")
    panel.locator('input[name=name]').fill("測試工作區")
    assert "preview-test" not in page.url
    panel.get_by_text("確認建立 Workspace").click()
    page.wait_for_url("**/#projects*preview-test*")
    if width < 1100:
        entry.click()
    expect(panel.locator(".rudy-location")).to_contain_text("preview-test")
    expect(panel.locator("article")).to_have_count(0)
    box.fill("任務失敗怎麼辦？")
    box.press("Enter")
    expect(panel.locator("article")).to_have_count(1)
    box.press("Escape")
    expect(panel).to_be_hidden()
    assert not errors, errors
    page.close()


with sync_playwright() as runner:
    for engine in (runner.chromium, runner.webkit):
        browser = engine.launch()
        for width in (1440, 1100, 390):
            print(engine.name, width, flush=True)
            verify(browser, sys.argv[1], width)
        browser.close()
