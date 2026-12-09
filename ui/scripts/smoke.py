"""Exercise the built admin browser against an isolated Gateway HTTP v1 service."""

import argparse
import os
from pathlib import Path
import re
from urllib.parse import parse_qs, urlsplit
from uuid import uuid4

from playwright.sync_api import Error as PlaywrightError, expect, sync_playwright


def run(browser, url, admin_token, screenshots):
    project_id = f"ui-smoke-{uuid4().hex[:10]}"
    node_id = f"{project_id}-worker"
    model_secret = f"synthetic-{uuid4().hex}"
    context = browser.new_context(viewport={"width": 1260, "height": 900})
    context.set_default_timeout(9000)
    page = context.new_page()
    runtime = browser.new_context().request
    browser_requests = []
    errors = []

    def check_browser_request(request):
        if "/v1/" in request.url:
            browser_requests.append(request)

    page.on("request", check_browser_request)
    page.on("pageerror", lambda error: errors.append(error))

    def button(name):
        return page.get_by_role("button", name=name, exact=True)

    def link(name):
        return page.get_by_role("link", name=name, exact=True)

    def form(name):
        return page.get_by_role("form", name=name, exact=True)

    def api_response(response, path, method="GET"):
        return response.request.method == method and urlsplit(response.url).path.endswith(f"/v1{path}")

    def search_response(response, path, keyword):
        return api_response(response, path) and parse_qs(urlsplit(response.url).query).get("q") == [keyword]

    def issue_token(trigger, path, *, keyboard=False):
        with page.expect_response(lambda response: api_response(response, path, "POST")) as result:
            if keyboard:
                expect(trigger).to_be_focused()
                page.keyboard.press("Enter")
            else:
                trigger.click()
        assert result.value.status == 201, f"Expected one-time issuance, got HTTP {result.value.status}"
        payload = result.value.json()
        if page.locator(".admin-token-value").text_content() != payload["token"]:
            raise AssertionError("Issued credential did not match the one-time display")
        if keyboard:
            expect(page.get_by_role("heading", name="已核發 API Key")).to_be_focused()
            page.keyboard.press("Tab")
            expect(button("複製憑證")).to_be_focused()
            page.keyboard.press("Tab")
            expect(button("關閉憑證")).to_be_focused()
            page.keyboard.press("Enter")
        else:
            button("關閉憑證").click()
        expect(page.locator(".admin-token-value")).to_have_count(0)
        return payload

    def call(method, path, token=None, body=None, *, status=200, user_id="ui-smoke-user"):
        headers = {"Authorization": f"Bearer {token}", "X-Gateway-User-ID": user_id} if token else {}
        try:
            response = runtime.fetch(f"{url}/v1{path}", method=method, data=body, headers=headers)
        except PlaywrightError:
            raise RuntimeError(f"Unable to reach {method} {path}") from None
        assert response.status == status, f"{method} {path}: expected {status}, got {response.status}"
        return response

    call("GET", "/admin/projects", status=401)
    page.goto(url)
    expect(page.get_by_role("heading", name="登入 Corgi")).to_be_visible()
    page.locator("input[name=admin_token]").fill("invalid-synthetic-login")
    button("登入管理台").click()
    expect(page.get_by_role("alert")).to_contain_text("管理身分無效")
    try:
        page.locator("input[name=admin_token]").fill(admin_token)
    except PlaywrightError:
        raise RuntimeError("Unable to enter the isolated admin token") from None
    with page.expect_response(lambda response: api_response(response, "/admin/session", "POST")) as session:
        button("登入管理台").click()
    assert session.value.status == 200, f"Login returned HTTP {session.value.status}"
    cookie = next(item for item in context.cookies() if item["name"] == "gateway_admin_session")
    assert cookie["httpOnly"] and cookie["sameSite"] == "Strict" and cookie["path"] == "/v1/admin"

    home = page.get_by_role("heading", name="專案工作台", exact=True)
    expect(home).to_be_visible()
    # The Projects entry serves v1 Projects whose scopes have not been mapped.
    link("Projects").click()
    button("新增 Project").click()
    create = form("Project 基本資料")
    create.get_by_label("Project ID").fill(project_id)
    create.get_by_label("名稱").fill(project_id)
    create.get_by_role("button", name="建立 Project").click()
    expect(page.get_by_role("heading", name=project_id, exact=True)).to_be_visible()

    button("綁定 Workspace").click()
    workspace = form("綁定新 Workspace")
    workspace.get_by_label("Workspace ID").fill("qa")
    workspace.get_by_label("名稱").fill("驗測 Workspace")
    workspace.get_by_role("button", name="儲存 Workspace").click()
    expect(page.get_by_text("已儲存 Workspace「驗測 Workspace」。")).to_be_visible()

    link("政策與配額").click()
    for section in ("平台上限", "啟用政策"):
        for label, value in {
            "Workspace ID": "qa", "能力": "summarize", "資源池 ID": project_id,
            "模型 ID": "sample-model", "併行上限": "1", "模型請求額度": "2",
        }.items():
            page.get_by_label(f"{section} · {label}").fill(value)
    button("儲存政策").click()
    expect(page.get_by_role("status").filter(has_text="已儲存政策版本 2")).to_be_visible()
    if screenshots:
        page.screenshot(path=screenshots / "gateway-policy.png", full_page=True)

    link("模型").click()
    button("新增模型").click()
    model = form("新增模型設定")
    model.get_by_label("模型 ID").fill("sample-model")
    model.get_by_role("textbox", name="名稱", exact=True).fill("Sample Model")
    model.get_by_label("供應商模型名稱").fill("sample")
    model.get_by_label("Chat Completions URL").fill("https://example.invalid/v1/chat/completions")
    model.get_by_label("供應商憑證").fill(model_secret)
    model.get_by_role("button", name="儲存模型").click()
    expect(page.get_by_role("row").filter(has_text="Sample Model")).to_contain_text("已設定")

    link("API Keys").click()
    page.set_viewport_size({"width": 390, "height": 844})
    issue_button = button("核發 Key")
    expect(issue_button).to_be_enabled()
    issue_button.focus()
    page.keyboard.press("Enter")
    expect(page.get_by_role("heading", name="核發 API Key")).to_be_focused()
    issue = form("核發 API Key")
    page.keyboard.press("Tab")
    name = issue.get_by_label("名稱")
    expect(name).to_be_focused()
    name.fill("Smoke consumer")
    issue.get_by_role("combobox", name="環境", exact=True).select_option("non_prod")
    issue.get_by_role("textbox", name="負責人 ID", exact=True).fill("smoke-owner")
    issue.get_by_role("textbox", name="所屬團隊", exact=True).fill("smoke-team")
    issue.get_by_role("textbox", name="用途說明", exact=True).fill("Browser acceptance")
    workspace_grant = issue.get_by_role("checkbox", name=re.compile("驗測 Workspace"))
    workspace_grant.focus()
    page.keyboard.press("Space")
    expect(workspace_grant).to_be_checked()
    page.keyboard.press("Tab")
    keys_path = f"/admin/projects/{project_id}/keys"
    old = issue_token(issue.get_by_role("button", name="核發", exact=True), keys_path, keyboard=True)

    key_table = page.get_by_role("region", name="已核發的 API Keys", exact=True)

    def key_row(key_id):
        id_cell = page.locator('th[scope="row"] > code').filter(has_text=re.compile(f"^{re.escape(key_id)}$"))
        return key_table.get_by_role("row").filter(has=id_cell)

    old_row = key_row(old["key"]["id"])
    rotate = old_row.get_by_role("button", name="輪替 Smoke consumer")
    expect(rotate).to_be_enabled()
    assert rotate.bounding_box()["height"] >= 44
    rotate.focus()
    page.keyboard.press("Enter")
    rotation = page.get_by_role("dialog", name="輪替 Key", exact=True)
    expect(rotation.get_by_role("spinbutton", name="重疊期（天）", exact=True)).to_be_focused()
    page.keyboard.press("Tab")
    page.keyboard.press("Tab")
    current = issue_token(button("確認輪替"), f"{keys_path}/{old['key']['id']}/rotate", keyboard=True)
    assert old["key"]["id"] != current["key"]["id"]
    assert old["key"]["id"] == current["key"]["lineage_id"]
    expect(page.get_by_role("heading", name="API Keys", exact=True)).to_be_focused()
    current_row = key_row(current["key"]["id"])
    lineage = current_row.locator("th > span").filter(has_text="譜系 ID").locator("code")
    expect(lineage).to_have_text(old["key"]["id"])
    expect(current_row).to_contain_text("有效期限")
    expect(current_row.locator(f'time[datetime="{current["key"]["expires_at"]}"]')).to_be_visible()
    expect(current_row).to_contain_text("最後使用")
    expect(current_row).to_contain_text("尚未使用")
    assert page.evaluate("document.documentElement.scrollWidth === document.documentElement.clientWidth")
    assert key_table.evaluate("el => el.scrollWidth === el.clientWidth")
    if screenshots:
        key_table.screenshot(path=screenshots / "gateway-keys-mobile.png")

    revoke = old_row.get_by_role("button", name="撤銷 Smoke consumer")
    revoke.focus()
    page.keyboard.press("Enter")
    expect(page.get_by_role("heading", name="撤銷 Key", exact=True)).to_be_focused()
    page.keyboard.press("Tab")
    expect(button("確認撤銷")).to_be_focused()
    page.keyboard.press("Enter")
    expect(old_row).to_contain_text("已撤銷")
    call("GET", "/agents?workspace_id=qa", current["token"])
    page.set_viewport_size({"width": 1260, "height": 900})
    call("GET", "/agents?workspace_id=qa", old["token"], status=401)
    call("GET", "/admin/projects", current["token"], status=403)
    with page.expect_response(lambda response: api_response(response, "/admin/session")) as restored:
        page.reload()
    expect(page.get_by_role("heading", name="API Keys", exact=True)).to_be_visible()
    assert page.locator(".admin-token-value").count() == 0
    expect(current_row.locator("time")).to_have_count(3)
    expect(current_row.get_by_text("尚未使用")).to_have_count(0)
    assert restored.value.status == 200
    identity = restored.value.json()
    assert identity["actor"]["kind"] == "system"
    assert any(grant["role"] == "platform_admin" and grant["scope"] == {} for grant in identity["grants"])
    mapped_projects = {mapping["legacy_scope"]["project_id"]
                       for workspace in identity["workbench"]["workspaces"] for mapping in workspace["legacy_scopes"]}
    assert project_id not in mapped_projects, "Expected the smoke Project to stay unmapped"

    link("執行節點").click()
    button("登錄節點").click()
    node = form("新增節點設定")
    node.get_by_label("節點 ID").fill(node_id)
    node.get_by_label("名稱").fill(node_id)
    node.get_by_label("資源池 ID").fill(project_id)
    node.get_by_label("席位總數").fill("2")
    node.get_by_label("授權 Project ID").fill(project_id)
    registered = issue_token(node.get_by_role("button", name="登錄並核發憑證"), "/admin/nodes")
    node_token = registered["token"]
    agent_id = f"{project_id}-assistant"
    call("POST", "/admin/company-agents", admin_token, {
        "id": agent_id, "name": "Smoke assistant", "enabled": True,
        "capability": "summarize", "model_route": "gateway",
        "model_id": "sample-model", "model_requests": 1,
        "tools": [], "skills": [], "harness": "",
        "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
    }, status=201)
    call("PUT", f"/admin/projects/{project_id}/workspaces/qa/agents/{agent_id}",
         admin_token, {"allow_project_customization": False})
    assert call("GET", "/agents?workspace_id=qa", current["token"]).json()["agents"] == [
        {"id": agent_id, "name": "Smoke assistant"},
    ]
    submission = {
        "workspace_id": "qa", "agent_id": agent_id, "input": {"text": "synthetic"},
        "idempotency_key": f"{project_id}-first",
    }
    task_id = call("POST", "/tasks", current["token"], submission, status=202).json()["task_id"]
    task_path = f"/tasks/{task_id}"
    assert call("POST", "/tasks", current["token"], submission, status=202).json()["task_id"] == task_id
    call("GET", task_path, current["token"], status=404, user_id="ui-smoke-other-user")

    target = re.compile(rf"^(Agent · )?{re.escape(agent_id)}$")
    task_summary = page.get_by_role("region", name=target)

    def open_task(status):
        link("Agent 任務").click()
        filters = form("任務篩選")
        filters.get_by_label("搜尋任務").fill(task_id)
        with page.expect_response(lambda response: search_response(response, "/admin/tasks", task_id)) as result:
            filters.get_by_role("button", name="套用篩選").click()
        assert result.value.status == 200, f"Task search returned HTTP {result.value.status}"
        table = page.get_by_role("table", name="Agent 任務清單", exact=True)
        row = table.get_by_role("row").filter(has=page.get_by_text(task_id, exact=True))
        expect(row.get_by_text(project_id, exact=True)).to_be_visible()
        expect(row.get_by_text(status, exact=True)).to_be_visible()
        row.get_by_role("link", name=target).click()
        expect(page.get_by_role("heading", name="任務明細", exact=True)).to_be_visible()
        expect(task_summary.get_by_text(task_id, exact=True)).to_be_visible()
        expect(task_summary.get_by_text(status, exact=True)).to_be_visible()

    open_task("排隊中")
    call("POST", f"/nodes/{node_id}/register", node_token, {
        "capabilities": ["summarize"], "ready_model_ids": ["sample-model"],
    })

    link("執行節點").click()
    pool_path = f"/admin/resource-pools/{project_id}"
    pool_panel = page.get_by_role("region", name="實體資源池")
    node_row = page.get_by_role("row").filter(has_text=node_id)

    def lookup_pool():
        lookup = form("查詢資源池")
        lookup.get_by_label("資源池 ID").fill(project_id)
        with page.expect_response(lambda response: api_response(response, pool_path)) as result:
            lookup.get_by_role("button", name="查詢資源池").click()
        assert result.value.status == 200
        return result.value.json()

    def save_pool(capacity):
        editor = form("設定池總容量")
        editor.get_by_role("spinbutton", name="池總容量").fill("" if capacity is None else str(capacity))
        with page.expect_response(lambda response: api_response(response, pool_path, "PUT")) as result:
            editor.get_by_role("button", name="儲存容量").click()
        assert result.value.status == 200
        assert result.value.request.post_data_json == {"capacity": capacity}
        return result.value.json()

    def expect_pool_stats(capacity, occupied, available):
        for label, value in {"池總容量": capacity, "已用席位": occupied, "池內可用席位": available}.items():
            item = pool_panel.locator("dl > div").filter(has_text=label)
            expect(item.locator("dd")).to_have_text(value, timeout=8000)

    default_pool = {"pool_id": project_id, "capacity": None, "occupied_slots": 0, "available_slots": None}
    pool = lookup_pool()
    assert pool == default_pool
    expect_pool_stats("未設上限", "0", "依節點及 Project 限制")
    expect(node_row.get_by_role("cell", name="2／2")).to_be_visible()

    pool = save_pool(0)
    assert pool == {**default_pool, "capacity": 0, "available_slots": 0}
    expect_pool_stats("0", "0", "0")
    expect(pool_panel.get_by_text("暫停新派工", exact=True)).to_be_visible()
    expect(node_row.get_by_role("cell", name="0／2")).to_be_visible()
    call("POST", f"/nodes/{node_id}/claim", node_token, {"request_id": f"{project_id}-paused"}, status=204)
    waiting = call("GET", task_path, current["token"]).json()
    assert (waiting["status"], waiting["reason_code"]) == ("queued", "capacity_exhausted")

    pool = save_pool(2)
    assert pool == {**default_pool, "capacity": 2, "available_slots": 2}
    expect_pool_stats("2", "0", "2")
    expect(pool_panel.get_by_text("暫停新派工", exact=True)).to_have_count(0)
    assignment = call("POST", f"/nodes/{node_id}/claim", node_token, {"request_id": f"{project_id}-claim"}).json()["assignment"]
    assert assignment["task_id"] == task_id
    expect_pool_stats("2", "1", "1")
    expect(node_row.get_by_role("cell", name="1／2")).to_be_visible()
    if screenshots:
        pool_panel.screenshot(path=screenshots / "gateway-resource-pool.png")

    unlimited_with_lease = {**default_pool, "occupied_slots": 1}
    pool = save_pool(None)
    assert pool == unlimited_with_lease
    expect_pool_stats("未設上限", "1", "依節點及 Project 限制")
    pool = lookup_pool()
    assert pool == unlimited_with_lease

    open_task("執行中")
    timeline = page.get_by_role("region", name="任務時間線", exact=True)
    attempt = timeline.get_by_role("heading", name=f"Attempt {assignment['attempt_id']}", exact=True)
    expect(attempt).to_be_visible()
    call("POST", f"/nodes/{node_id}/attempts/{assignment['attempt_id']}/finish", node_token, {
        "lease_version": assignment["lease_version"], "status": "failed", "reclaimed": True,
    })
    expect(task_summary.get_by_text("失敗", exact=True)).to_be_visible(timeout=8000)
    expect(task_summary).to_contain_text("節點回報執行失敗")
    expect(attempt).to_be_visible()
    finished = call("GET", task_path, current["token"]).json()
    assert (finished["project_id"], finished["workspace_id"], finished["user_id"], finished["agent_id"]) == (
        project_id, "qa", "ui-smoke-user", agent_id,
    )
    assert (finished["status"], finished["reason_code"]) == ("failed", "execution_failed")

    page.set_viewport_size({"width": 390, "height": 844})
    assert page.evaluate("document.documentElement.scrollWidth === document.documentElement.clientWidth")
    if screenshots:
        page.screenshot(path=screenshots / "gateway-task-mobile.png", full_page=True)

    audit_path = "/admin/audit/events"

    def check_audit(response):
        assert response.status == 200, f"Audit returned HTTP {response.status}"
        content = response.text()
        if any(secret in content for secret in (model_secret, old["token"], current["token"], node_token)):
            raise AssertionError("Credential appeared in audit response")

    nav_toggle = button("導覽")
    nav_toggle.press("Enter")
    expect(nav_toggle).to_have_attribute("aria-expanded", "true")
    with page.expect_response(lambda response: api_response(response, audit_path)) as audit:
        link("稽核紀錄").click()
    check_audit(audit.value)
    expect(nav_toggle).to_have_attribute("aria-expanded", "false")

    search = form("稽核搜尋")
    search.get_by_label("搜尋事件").fill(project_id)
    with page.expect_response(lambda response: search_response(response, audit_path, project_id)) as filtered:
        search.get_by_role("button", name="搜尋", exact=True).click()
    check_audit(filtered.value)
    events = page.get_by_role("table", name="伺服器稽核事件", exact=True)
    creation = events.get_by_role("row").filter(has_text="project.create")
    expect(creation.get_by_text(project_id, exact=True)).to_be_visible()

    link("Corgi 首頁").click()
    expect(home).to_be_visible()
    page.get_by_label("Workspace 與帳戶", exact=True).press("Enter")
    expect(page.get_by_role("group", name="工作環境")).to_contain_text("平台管理者")
    button("登出").click()
    expect(page.get_by_role("heading", name="登入 Corgi")).to_be_visible()
    assert not any(item["name"] == "gateway_admin_session" for item in context.cookies())
    assert page.evaluate("localStorage.length === 0 && sessionStorage.length === 0")
    assert all("/v1/admin/" in request.url and not request.header_value("authorization")
               for request in browser_requests), "Browser used an unauthorized consumer transport"
    assert not errors, "Browser raised a JavaScript error"
    print(f"Gateway UI smoke passed for {project_id}, task {task_id}, attempt {assignment['attempt_id']}")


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
