"""Ask Rudy from saved drafts before they have any execution evidence."""

import os
import sys

from playwright.sync_api import expect, sync_playwright


base, gateway, skill, harness, project_id = sys.argv[1:]

with sync_playwright() as playwright:
    browser = playwright.chromium.launch(
        headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE")
    )
    page = browser.new_page()
    page.set_default_timeout(8000)
    try:
        page.goto(f"{base}/#rudy", wait_until="networkidle")
        page.locator('input[name="username"]').fill("operator")
        page.locator('input[name="password"]').fill("test-password")
        page.get_by_role("button", name="使用企業帳號登入").click()
        drafts = (
            ("rudy", {}, {"gateway_draft_id": gateway}, gateway, "gateway"),
            (f"projects/{project_id}/agent-resources?workspace_id=ws-notes&resource_id={skill}",
             {"workspace_id": "ws-notes", "project_id": project_id}, {"resource_id": skill}, skill, "skill"),
            (f"agent-resources?resource_id={harness}", {}, {"resource_id": harness}, harness, "harness"),
        )
        for route, scope, reference, resource, kind in drafts:
            page.goto(f"{base}/#{route}")
            if kind == "gateway":
                page.get_by_text("接入新的 OpenAI 相容 Gateway").click()
            page.get_by_role("button", name="用 Rudy 詢問草稿").click()
            panel = page.get_by_role("dialog", name="Rudy", exact=True)
            panel.get_by_label("詢問 Rudy").fill(f"如何驗證這份 {kind} 草稿？")
            with page.expect_response(lambda reply: reply.request.method == "POST" and reply.url.endswith("/rudy/chat/turns")) as sent:
                panel.get_by_role("button", name="取得固定導引").press("Enter")
            response = sent.value
            assert response.status == 201, response.text()
            submitted = response.request.post_data_json
            assert submitted["scope"] == scope, submitted["scope"]
            if scope:
                assert response.json()["conversation_id"] == submitted["conversation_id"]
            context = submitted["context"]
            assert context == {**reference, "draft_version": 1, "page": "rudy" if kind == "gateway" else "agent-resources"}, context
            assert response.json()["references"]["draft"] == {"kind": kind, "resource_id": resource, "draft_version": 1}
            receipt = panel.get_by_role("article", name="客服工作").last
            receipt.get_by_text("Gateway 引用與客服選路", exact=True).click()
            used = receipt.locator('[aria-label="本次使用資料"]')
            expect(used.get_by_text(resource, exact=True)).to_be_visible()
            expect(used.get_by_text("v1", exact=True)).to_be_visible()
            page.keyboard.press("Escape")
    finally:
        browser.close()
