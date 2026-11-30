import os
import sys
from urllib.parse import urlencode

from playwright.sync_api import sync_playwright


base, deep_link = sys.argv[1:]
admin = "./v1/admin/session"
with sync_playwright() as playwright:
    browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
    page = browser.new_page()
    try:
        page.goto(f"{base}/v1/admin/session/oidc?{urlencode({'return_to': deep_link})}")
        page.wait_for_url(f"{base}/{deep_link}")
        expect_session = """async path => {
            const response = await fetch(path);
            return [response.status, await response.json()];
        }"""
        status, session = page.evaluate(expect_session, admin)
        assert status == 200 and session["actor"]["kind"] == "human", (status, session)
        status, menu = page.evaluate(expect_session, "./v1/admin/projects/notes-project/workspaces?view=menu")
        assert status == 200 and menu["workspaces"] == [{"id": "qa", "name": "qa", "project_id": "notes-project"}]
        denied = page.evaluate(expect_session, "./v1/admin/projects/records-project/workspaces?view=menu")
        missing = page.evaluate(expect_session, "./v1/admin/projects/missing/workspaces?view=menu")
        assert denied[0] == 404 and denied == missing
        assert any(cookie["name"] == "gateway_admin_session" and cookie["httpOnly"]
                   and cookie["sameSite"] == "Strict" for cookie in page.context.cookies())
        assert not any(cookie["name"] == "gateway_oidc_browser" for cookie in page.context.cookies())
        assert page.evaluate("async path => (await fetch(path, {method: 'DELETE'})).status", admin) == 204
        assert page.evaluate(expect_session, admin)[0] == 401
        print(f"Chromium verified cross-site callback, deep link, scoped menu and logout at {page.url.split('#')[0]}")
    finally:
        browser.close()
