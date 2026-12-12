import os
import sys

from playwright.sync_api import sync_playwright


base, deep_link = sys.argv[1:]
admin = "./v1/admin/session"
with sync_playwright() as playwright:
    browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
    page = browser.new_page()
    try:
        page.goto(f"{base}/{deep_link}")
        status = page.evaluate("""async path => (await fetch(path + "/ldap", {
            method: "POST", headers: {"Content-Type": "application/json"},
            body: JSON.stringify({username: "operator", password: "test-password"})
        })).status""", admin)
        assert status == 200 and page.url == f"{base}/{deep_link}"
        expect_session = """async path => {
            const response = await fetch(path);
            return [response.status, await response.json()];
        }"""
        status, session = page.evaluate(expect_session, admin)
        assert status == 200 and session["actor"]["kind"] == "human", (status, session)
        status, menu = page.evaluate(expect_session, "./v1/admin/workspaces?view=menu")
        assert status == 200 and menu["workspaces"] == [{"id": "notes-project", "name": "notes-project"}], (status, menu)
        denied = page.evaluate(expect_session, "./v1/admin/workspaces/records-project")
        missing = page.evaluate(expect_session, "./v1/admin/workspaces/missing")
        assert denied[0] == 404 and denied == missing
        assert any(cookie["name"] == "gateway_admin_session" and cookie["httpOnly"]
                   and cookie["sameSite"] == "Strict" for cookie in page.context.cookies())
        assert page.evaluate("async path => (await fetch(path, {method: 'DELETE'})).status", admin) == 204
        assert page.evaluate(expect_session, admin)[0] == 401
        print("Chromium verified LDAP login, scoped deep link, Workspace menu and logout.")
    finally:
        browser.close()
