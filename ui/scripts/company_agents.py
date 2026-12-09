"""Exercise company Agent administration against an isolated Gateway HTTP v1 service."""

import argparse
import os
from pathlib import Path
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


def button(page, name):
    return page.get_by_role("button", name=name, exact=True)


def link(page, name):
    return page.get_by_role("link", name=name, exact=True)


def submit(page, name, method, path, status):
    with page.expect_response(lambda r: r.url.endswith(path) and r.request.method == method) as result:
        button(page, name).click()
    response = result.value
    assert response.status == status, f"{method} {path}: expected {status}, got {response.status}"
    return response


def login(page, url, token, role):
    page.goto(url)
    page.get_by_label("登入身分").select_option(role)
    page.locator("input[name=admin_token]").fill(token)
    method = "POST" if role == "platform_admin" else "GET"
    response = submit(page, "登入管理台", method, "/admin/session", 200)
    assert response.json()["role"] == role
    expect(page.get_by_role("heading", name="Projects", exact=True)).to_be_visible()


def open_assignments(page, project_name, workspace):
    if button(page, "導覽").is_visible():
        button(page, "導覽").click()
    link(page, "Projects").click()
    link(page, project_name).click()
    link(page, "Agent 分配").click()
    page.get_by_role("combobox", name="Workspace", exact=True).select_option(workspace)


def run(browser, url, admin_token, screenshots):
    project_id = f"ui-company-{uuid4().hex[:10]}"
    project_name = "Company Agent 測試 Project"
    agent_id = f"{project_id}-agent"
    catalog = "/admin/company-agents"
    agent_path = f"{catalog}/{agent_id}"
    project_path = f"/admin/projects/{project_id}"
    workspace_path = f"{project_path}/workspaces"
    primary = f"{workspace_path}/qa/agents/{agent_id}"
    secondary = f"{workspace_path}/review/agents/{agent_id}"
    platform_context = browser.new_context(viewport={"width": 1260, "height": 900})
    project_context = browser.new_context(viewport={"width": 390, "height": 844})
    api = platform_context.request

    def call(method, path, *, data=None, status=200, token=admin_token):
        response = api.fetch(f"{url}/v1{path}", method=method, data=data, headers={"Authorization": f"Bearer {token}"})
        assert response.status == status, f"{method} {path}: expected {status}, got {response.status}"
        return response

    call("POST", "/admin/projects", data={"id": project_id, "name": project_name}, status=201)
    for workspace, name in (("qa", "驗測 Workspace"), ("review", "複核 Workspace")):
        call("PUT", f"{workspace_path}/{workspace}", data={"name": name, "enabled": True})
    key = call("POST", f"{project_path}/keys", status=201, data={
        "name": "Company Agent delegated editor", "role": "project_admin", "workspace_ids": [],
    }).json()["token"]

    platform = platform_context.new_page()
    project = project_context.new_page()
    errors = []
    for page in (platform, project):
        page.on("pageerror", lambda error: errors.append(str(error)))

    login(platform, url, admin_token, "platform_admin")
    link(platform, "公司 Agent").click()
    button(platform, "新增公司 Agent").click()
    create = platform.get_by_role("form", name="新增公司 Agent 設定")
    create.get_by_label("Agent ID").fill(agent_id)
    create.get_by_label("名稱").fill("Company Agent smoke")
    create.get_by_label("能力").fill("summarize")
    create.get_by_label("模型路由").select_option("gateway")
    create.get_by_label("模型 ID").fill("sample-model")
    create.get_by_label("每件任務模型請求上限").fill("2")
    create.get_by_label("工具白名單").fill("directory.search\nrecords.read")
    create.get_by_label("平台 Harness").fill("Follow the platform workflow.")
    create.get_by_label("核准 Skill").fill("screen, summarize")
    create.get_by_label("計價方式").select_option("fixed")
    create.get_by_label("金額（最小貨幣單位）").fill("9007199254740993")
    create.get_by_label("幣別").fill("twd")
    created = submit(platform, "儲存公司 Agent", "POST", catalog, 201)
    assert created.json() == created.request.post_data_json == {
        "id": agent_id, "name": "Company Agent smoke", "enabled": True, "capability": "summarize",
        "model_id": "sample-model", "model_route": "gateway", "model_requests": 2,
        "tools": ["directory.search", "records.read"], "harness": "Follow the platform workflow.",
        "skills": ["screen", "summarize"], "pricing": {"kind": "fixed", "amount_minor": 9007199254740993, "currency": "TWD"},
    }
    catalog_row = platform.get_by_role("row").filter(has_text=agent_id)
    expect(catalog_row).to_contain_text("TWD 9,007,199,254,740,993")
    if screenshots:
        platform.screenshot(path=screenshots / "company-agent-catalog.png", full_page=True)

    catalog_link = link(catalog_row, "Company Agent smoke")
    catalog_link.press("Enter")
    detail = platform.get_by_role("region", name="Company Agent smoke", exact=True)
    expect(detail.get_by_role("heading", name="Company Agent smoke")).to_be_focused()
    for value in ("Gateway 代理", "sample-model", "2 次", "TWD 90,071,992,547,409.93", "records.read", "screen"):
        expect(detail.get_by_text(value, exact=True)).to_be_visible()
    instructions = detail.get_by_text("Follow the platform workflow.", exact=True)
    expect(instructions).to_be_hidden()
    detail.locator("summary", has_text="檢視平台 Harness").press("Enter")
    expect(instructions).to_be_visible()
    if screenshots:
        platform.screenshot(path=screenshots / "company-agent-detail.png", full_page=True)
    link(detail, "返回 Agent 清單").click()
    expect(catalog_link).to_be_focused()

    button(platform, f"編輯公司 Agent {agent_id}").click()
    edit = platform.get_by_role("form", name=f"編輯 {agent_id}", exact=True)
    expect(edit.get_by_label("Agent ID")).not_to_be_editable()
    expect(edit.get_by_label("金額（最小貨幣單位）")).to_have_value("9007199254740993")
    edit.get_by_label("模型路由").select_option("external")
    expect(edit.get_by_label("模型 ID")).not_to_be_visible()
    edit.get_by_label("計價方式").select_option("free")
    expect(edit.get_by_label("幣別")).not_to_be_visible()
    updated = submit(platform, "儲存公司 Agent", "PATCH", agent_path, 200)
    assert updated.request.post_data_json == {
        "model_id": "", "model_route": "external", "model_requests": 0,
        "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
    }
    expect(catalog_row).to_contain_text("免費")

    platform.set_viewport_size({"width": 390, "height": 844})
    catalog_link.click()
    expect(detail.get_by_text("外部模型", exact=True)).to_be_visible()
    expect(detail.get_by_text("免費", exact=True)).to_be_visible()
    expect(detail.get_by_text("每件任務模型請求上限", exact=True)).to_have_count(0)
    expect(catalog_row).not_to_be_visible()
    if screenshots:
        platform.screenshot(path=screenshots / "company-agent-detail-mobile.png", full_page=True)
    link(detail, "返回 Agent 清單").click()
    expect(catalog_link).to_be_focused()
    platform.set_viewport_size({"width": 1260, "height": 900})

    def assign(path):
        button(platform, "分配公司 Agent").click()
        platform.get_by_role("form", name="新增 Workspace 分配").get_by_label("公司 Agent").select_option(agent_id)
        response = submit(platform, "儲存分配", "PUT", path, 200)
        assert response.request.post_data_json == {"allow_project_customization": False}
        assert response.json()["customization"] == {"domain_instructions": "", "skills": None}

    open_assignments(platform, project_name, "qa")
    project_header = platform.locator(".admin-topbar .project-page-header")
    expect(project_header.get_by_role("heading", name=project_name)).to_be_visible()
    expect(project_header.locator("code")).to_have_text(project_id)
    expect(platform.locator(".ag-console-content .project-page-header")).to_have_count(0)
    if screenshots:
        platform.screenshot(path=screenshots / "project-header.png")
    link(project_header, "返回 Project 清單").press("Enter")
    expect(platform.get_by_role("heading", name="Projects", exact=True)).to_be_visible()
    open_assignments(platform, project_name, "qa")
    assign(primary)
    platform_row = platform.get_by_role("row").filter(has_text=agent_id)
    expect(platform_row).to_contain_text("平台設定")

    login(project, url, key, "project_admin")
    expect(link(project, "公司 Agent")).to_have_count(0)
    project.evaluate("location.hash = '#company-agents'")
    expect(project.get_by_role("heading", name="Projects", exact=True)).to_be_visible()
    open_assignments(project, project_name, "review")
    expect(project.get_by_text("這個 Workspace 尚未分配 Agent", exact=True)).to_be_visible()
    project.get_by_role("combobox", name="Workspace", exact=True).select_option("qa")
    project_row = project.get_by_role("row").filter(has_text=agent_id)
    expect(project_row).to_contain_text("平台設定")
    customize_button = f"編輯 {agent_id} 的專案自訂"
    delegation_button = f"設定 {agent_id} 的委派"
    expect(button(project, customize_button)).to_have_count(0)
    expect(button(project, delegation_button)).to_have_count(0)
    expect(button(project, "分配公司 Agent")).to_have_count(0)
    call("GET", catalog, token=key, status=403)
    call("PUT", primary, token=key, status=403, data={"allow_project_customization": True})
    call("DELETE", primary, token=key, status=403)
    call("PATCH", primary, token=key, status=403, data={"domain_instructions": "Not delegated"})

    def set_delegation(allow):
        button(platform, delegation_button).click()
        platform.get_by_label("允許 Project 自訂").set_checked(allow)
        return submit(platform, "儲存委派設定", "PUT", primary, 200).json()

    assert set_delegation(True)["allow_project_customization"]
    button(project, "重新整理").click()
    call("PATCH", primary, token=key, status=403, data={"skills": ["unapproved"]})

    def edit_customization():
        button(project, customize_button).click()
        return project.get_by_role("form", name=customize_button, exact=True)

    for domain, skills in [("Use project terminology.", ["screen"]), ("", None), ("Temporary instructions.", [])]:
        editor = edit_customization()
        editor.get_by_label("領域指示").fill(domain)
        editor.get_by_label("Skill 設定").select_option("inherit" if skills is None else "select")
        if skills is not None:
            editor.get_by_role("checkbox", name="screen", exact=True).set_checked("screen" in skills)
            expect(editor.get_by_role("checkbox", name="summarize", exact=True)).not_to_be_checked()
        result = submit(project, "儲存專案自訂", "PATCH", primary, 200)
        assert result.json()["customization"] == result.request.post_data_json == {"domain_instructions": domain, "skills": skills}
        expect(project.get_by_role("status").filter(has_text="的專案自訂。")).to_be_visible()

    stale = edit_customization()
    expect(stale.get_by_label("領域指示")).to_have_value("Temporary instructions.")
    expect(stale.get_by_label("Skill 設定")).to_have_value("select")
    expect(stale.get_by_role("checkbox", name="screen", exact=True)).not_to_be_checked()
    assert project.evaluate("document.documentElement.scrollWidth === innerWidth")
    if screenshots:
        project.screenshot(path=screenshots / "company-agent-customization-mobile.png", full_page=True)
    assert set_delegation(False)["customization"] == {"domain_instructions": "", "skills": None}
    stale.get_by_label("領域指示").fill("Delegation has been removed.")
    submit(project, "儲存專案自訂", "PATCH", primary, 403)
    expect(stale.get_by_role("alert")).to_contain_text("目前身分無權")
    button(project, "取消").click()
    button(project, "重新整理").click()
    expect(project_row).to_contain_text("平台設定")
    expect(button(project, customize_button)).to_have_count(0)
    project_row.get_by_text("檢視設定", exact=True).click()
    skill_sources = project_row.get_by_role("region", name="Skill", exact=True)
    expect(skill_sources.get_by_text("委派已關閉", exact=True)).to_be_visible()
    effective = skill_sources.locator("dt").filter(has_text="目前生效").locator("+ dd")
    expect(effective.get_by_role("listitem")).to_have_text(["screen", "summarize"])
    expect(project_row.get_by_text("Follow the platform workflow.", exact=True)).to_be_visible()

    link(platform, "公司 Agent").click()
    button(platform, f"編輯公司 Agent {agent_id}").click()
    platform.get_by_label("啟用 Agent").uncheck()
    disabled = submit(platform, "儲存公司 Agent", "PATCH", agent_path, 200)
    assert disabled.request.post_data_json == {"enabled": False}
    expect(catalog_row).to_contain_text("已停用")
    open_assignments(platform, project_name, "qa")
    expect(platform_row).to_contain_text("已停用")
    button(platform, f"撤銷 {agent_id} 的分配").click()
    submit(platform, "確認撤銷分配", "DELETE", primary, 204)
    expect(platform.get_by_text("這個 Workspace 尚未分配 Agent", exact=True)).to_be_visible()
    call("GET", primary, status=404)

    platform.get_by_role("combobox", name="Workspace", exact=True).select_option("review")
    assign(secondary)
    expect(platform_row).to_contain_text("已停用")
    link(platform, "公司 Agent").click()
    button(platform, f"刪除公司 Agent {agent_id}").click()
    expect(platform.get_by_role("form", name="刪除公司 Agent")).to_contain_text("永久保留此 ID")
    submit(platform, "確認刪除公司 Agent", "DELETE", agent_path, 204)
    expect(catalog_row).to_have_count(0)
    call("GET", secondary, status=404)
    call("POST", catalog, data=created.request.post_data_json, status=409)

    assert not project_context.cookies(), "Project management Key should stay in page memory"
    assert project.evaluate("localStorage.length === 0 && sessionStorage.length === 0")
    project.reload()
    expect(project.get_by_role("heading", name="登入 Corgi")).to_be_visible()
    assert not errors, f"Browser raised JavaScript errors: {errors}"
    print(f"Company Agent UI smoke passed for {project_id}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:4174", help="Corgi admin URL with a same-origin Gateway v1 API")
    parser.add_argument("--token-file", type=Path, help="Read the isolated Gateway admin token from a local file")
    parser.add_argument("--browser-channel", help="Use an installed browser channel such as chrome")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    token = args.token_file.read_text().strip() if args.token_file else os.environ.get("GATEWAY_BOOTSTRAP_TOKEN")
    if not token:
        parser.error("Set GATEWAY_BOOTSTRAP_TOKEN or supply --token-file for the isolated service")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, channel=args.browser_channel)
        try:
            run(browser, args.url.rstrip("/"), token, args.screenshots)
        finally:
            browser.close()


if __name__ == "__main__":
    main()
