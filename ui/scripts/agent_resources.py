"""Verify the resource library against an isolated Gateway and real browser."""
import argparse
import os
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


def run(browser, url, token):
    project_id = f"resource-ui-{uuid4().hex[:10]}"
    name = f"Browser QA Harness {project_id[-6:]}"
    body = "先讀問題，再提供三行摘要。"
    context = browser.new_context(viewport={"width": 1440, "height": 900})
    page = context.new_page()
    workspace = project_id
    scope = f"/v1/admin/workspaces/{workspace}"
    login = context.request.post(url + "/v1/admin/session", data={"admin_token": token})
    assert login.status == 200
    response = context.request.post(url + "/v1/admin/workspaces", data={"id": workspace, "name": "資源驗收 Workspace"})
    assert response.status == 201
    response = context.request.post(url + scope + "/projects", data={"id": project_id, "name": "資源驗收專案"})
    assert response.status == 201

    page.goto(url + "/#agent-resources")
    page.get_by_role("button", name="新增資源").press("Enter")
    page.locator("input[name=name]").fill(name)
    page.locator("input[name=slug]").fill("browser-qa-harness")
    page.get_by_label("純文字正文").fill(body)
    page.get_by_label("變更原因代碼").fill("browser-qa")
    page.get_by_role("button", name="建立資源與草稿").press("Enter")
    expect(page.get_by_role("heading", name=name, exact=True)).to_be_visible()
    page.get_by_role("button", name="發布 v1").press("Enter")
    expect(page.get_by_role("heading", name=f"{name} · 版本 v1", exact=True)).to_be_visible()
    page.get_by_role("link", name="返回資源清單").click()
    page.get_by_role("link", name=name, exact=True).click()
    content = page.get_by_text(body, exact=True)
    expect(content).to_be_visible()
    for width in (1440, 390):
        page.set_viewport_size({"width": width, "height": 844})
        page.evaluate("window.scrollTo(0, 0)")
        assert 0 <= content.bounding_box()["y"] < 844, "正文應從首屏開始"
        assert page.locator("html").evaluate("(element) => element.scrollWidth") <= width

    page.set_viewport_size({"width": 390, "height": 844})
    page.goto(f"{url}/#projects/{project_id}/agent-resources?workspace_id={workspace}&library=own")
    expect(page.get_by_role("heading", name="資源清單")).to_be_visible()
    expect(page.get_by_text("尚未建立資源", exact=True)).to_be_visible()
    expect(page.get_by_role("link", name=name, exact=True)).to_have_count(0)
    assert page.locator("html").evaluate("(element) => element.scrollWidth") <= 390

    context.close()
    print(f"Agent resource browser smoke passed for {project_id}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", required=True)
    parser.add_argument("--browser-channel")
    args = parser.parse_args()
    token = os.environ.get("GATEWAY_BOOTSTRAP_TOKEN")
    if not token:
        parser.error("Set the isolated service's GATEWAY_BOOTSTRAP_TOKEN")
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, channel=args.browser_channel)
        try:
            run(browser, args.url.rstrip("/"), token)
        finally:
            browser.close()


if __name__ == "__main__":
    main()
