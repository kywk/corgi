"""Exercise the real admin leak report at 390px by keyboard."""

import os
import sys
import uuid

from playwright.sync_api import expect, sync_playwright


def focus_by_tab(page, target):
    for _ in range(80):
        if target.count() == 1 and target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard did not reach the expected control")


def activate(page, target):
    focus_by_tab(page, target)
    page.keyboard.press("Enter")


def assert_width(page, width):
    assert page.evaluate("width => innerWidth === width && document.documentElement.scrollWidth <= width", width)


def report(page, key_field, source_field, submit, candidate):
    focus_by_tab(page, key_field)
    page.keyboard.insert_text(candidate)
    page.keyboard.press("Tab")
    expect(source_field).to_be_focused()
    page.keyboard.insert_text("synthetic-scan")
    with page.expect_response(lambda response: response.request.method == "POST" and
                              response.url.endswith("/security/leaked-tokens")) as posted:
        activate(page, submit)
    response = posted.value
    assert response.ok and candidate not in response.text()
    assert key_field.evaluate("node => node.value === ''")
    assert source_field.evaluate("node => node.value === ''")
    expect(submit).to_be_focused()
    return response.json()


base, key_id, lineage = sys.argv[1:]
credential = sys.stdin.read()
step = "launch the browser"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            credential_in_console = []
            page.on("console", lambda message: credential_in_console.append(credential in message.text))
            page.goto(base)
            page.wait_for_load_state("networkidle")

            step = "open the report with the mobile keyboard menu"
            nav_button = page.get_by_role("button", name="導覽", exact=True)
            activate(page, nav_button)
            activate(page, page.get_by_role("link", name="外洩通報", exact=True))
            expect(page.get_by_role("heading", name="外洩通報", exact=True)).to_be_visible()
            assert_width(page, 390)
            form = page.locator(".key-leak-report")
            key_field = form.get_by_label("疑似外洩的 Workspace API Key")
            source_field = form.get_by_label("通報來源")
            submit = form.get_by_role("button", name="送出外洩通報", exact=True)
            assert key_field.get_attribute("type") == "password"
            for control in (key_field, source_field, submit):
                assert control.bounding_box()["height"] >= 44

            step = "submit an unmatched report"
            assert report(page, key_field, source_field, submit, uuid.uuid4().hex) == {"matched": False}
            status = form.get_by_role("status")
            expect(status).to_contain_text("查無相符的 Workspace API Key")

            step = "submit a matched report and inspect the result"
            assert report(page, key_field, source_field, submit, credential) == {
                "matched": True, "keyId": key_id, "lineageId": lineage,
            }
            expect(status).to_contain_text("已撤銷 Key")
            expect(status.get_by_text(key_id, exact=True)).to_be_visible()
            expect(status.get_by_text(lineage, exact=True)).to_be_visible()
            assert_width(page, 390)
            assert not any(credential_in_console)
            assert page.evaluate("""candidate => !document.documentElement.outerHTML.includes(candidate)
                && !location.href.includes(candidate)
                && !JSON.stringify([localStorage, sessionStorage]).includes(candidate)""", credential)

            step = "leave the page and return with the keyboard"
            activate(page, nav_button)
            activate(page, page.get_by_role("link", name="事件訂閱", exact=True))
            expect(form).to_have_count(0)
            activate(page, nav_button)
            activate(page, page.get_by_role("link", name="外洩通報", exact=True))
            expect(key_field).to_be_visible()
            assert key_field.evaluate("node => node.value === ''")
            assert status.text_content() == ""
            page.set_viewport_size({"width": 1440, "height": 900})
            assert_width(page, 1440)
        finally:
            browser.close()
except Exception as error:
    print(f"FAIL {step} ({type(error).__name__})", file=sys.stderr)
    sys.exit(1)

print("PASS GA9 admin keyboard, masked input, cleared fields, 390px and 1440px")
