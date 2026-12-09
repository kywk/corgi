"""Run EA8 in Chrome against a local E1/E2/E3 Gateway and an isolated PostgreSQL schema."""

import argparse
import hashlib
import os
import re
from pathlib import Path
from time import monotonic
from urllib.parse import parse_qs, urlsplit
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright

from enterprise_oidc_fixture import ACCOUNTS, local_gateway
from smoke import model_catalog


CAPABILITY = "notes.summarize"
MODEL = "ea8-assistant"
PROVIDER = "ea8-provider"
TOOL = "notes.read"
SECRET_MARKER = "ea8-input-excluded-from-diagnostics"
ROLE = {"platform": "superadmin", "reviewer": "superadmin", "project": "workspace admin",
        "operator": "business manager", "auditor": "audit"}


def button(page, name):
    return page.get_by_role("button", name=name, exact=True)


def link(page, name):
    return page.get_by_role("link", name=name, exact=True)


def textbox(page, name):
    return page.get_by_role("textbox", name=name, exact=True)


def press(control, key="Enter"):
    expect(control).to_be_enabled()
    control.press(key)


def call(context, base, method, path, data=None, *, status=200, token=None):
    headers = {"Authorization": f"Bearer {token}", "X-Gateway-User-ID": "synthetic-host-user"} if token else {}
    response = context.request.fetch(base + "v1" + path, method=method, data=data, headers=headers)
    if response.status != status:
        code = response.json().get("error", {}).get("code") if "application/json" in response.headers.get("content-type", "") else None
        raise AssertionError(f"{method} {path}: expected HTTP {status}, got {response.status} ({code or 'unknown error'})")
    return response.json() if status != 204 else None


def sign_in(page, base, account, fragment):
    page.goto(base + fragment, wait_until="networkidle")
    press(link(page, "使用企業帳號登入"))
    press(button(page, ACCOUNTS[account]))
    expect(page).to_have_url(base + fragment)
    session = call(page.context, base, "GET", "/admin/session")
    assert session["actor"]["kind"] == "human"
    assert any(grant["role"] == ROLE[account] for grant in session["assignments"])
    return session["actor"]["id"]


def save_draft(page):
    press(button(page, "儲存草稿"))
    expect(page.get_by_role("heading", name=re.compile(r"^草稿 "))).to_be_visible()
    return parse_qs(urlsplit(page.url).fragment.partition("?")[2])["draft_id"][0]


def preflight(page):
    press(button(page, "預檢差異"))
    expect(page.get_by_role("heading", name="預檢差異", exact=True)).to_be_visible()


def publish(page):
    press(button(page, "發布草稿"))
    expect(page.get_by_text(re.compile(r"^版本 \d+ 已發布。$"))).to_be_visible()


def review_and_publish(author, reviewer, base):
    if not button(author, "發布草稿").count():
        fragment = "#" + urlsplit(author.url).fragment
        reviewer.goto(base + fragment, wait_until="networkidle")
        if link(reviewer, "使用企業帳號登入").count():
            sign_in(reviewer, base, "reviewer", fragment)
        preflight(reviewer)
        press(button(reviewer, "核准草稿"))
        expect(reviewer.get_by_text("已核准這個草稿版本。")).to_be_visible()
        publish(reviewer)
        author.reload(wait_until="networkidle")
    else:
        publish(author)


def create_workspace(context, base, workspace, projects):
    workspaces = call(context, base, "GET", "/admin/workspaces")["workspaces"]
    if not any(row["id"] == workspace for row in workspaces):
        call(context, base, "POST", "/admin/workspaces", {"id": workspace, "name": workspace}, status=201)
    for project, name in projects:
        call(context, base, "POST", f"/admin/workspaces/{workspace}/projects", {"id": project, "name": name}, status=201)


def assign_group(context, base, group, role, workspace, permissions=()):
    return call(context, base, "PUT", f"/admin/role-assignments/{group}-{uuid4().hex[:10]}", {
        "group_id": group, "role": role, "scope": {"workspace_id": workspace},
        "reason": "browser-fixture", "permissions": list(permissions),
    }, status=201)


def seed_model(context, base, provider, model, workspaces):
    call(context, base, "PUT", f"/admin/providers/{provider}", {
        "kind": "openai_compatible", "name": "合成測試 Provider", "endpoint": "https://example.invalid/v1",
        "enabled": True, "expected_version": 0,
    })
    call(context, base, "PUT", f"/admin/providers/{provider}/models/{model}", {"enabled": True, "routes": ["node_direct"]})
    for workspace in workspaces:
        call(context, base, "PUT", f"/admin/workspaces/{workspace}/provider-grants/{provider}", {"enabled": True})


def create_projects(platform, base, project, other, *, managed_route="node_direct"):
    context = platform.context
    create_workspace(context, base, "qa", [(project, "EA8 筆記 Project")])
    create_workspace(context, base, "demo", [(project, "EA8 第二工作區 Project")])
    create_workspace(context, base, "records", [(other, "EA8 紀錄 Project")])
    workspaces = ("qa", "demo", "records")
    if managed_route == "gateway":
        with model_catalog(MODEL) as endpoint:
            call(context, base, "PUT", f"/admin/providers/{PROVIDER}", {
                "kind": "openai_compatible", "name": "合成測試 Provider", "endpoint": endpoint,
                "enabled": True, "expected_version": 0, "credential": uuid4().hex,
            })
            assert call(context, base, "POST", f"/admin/providers/{PROVIDER}/sync")["sync_status"] == "succeeded"
        call(context, base, "PUT", f"/admin/providers/{PROVIDER}/models/{MODEL}", {"enabled": True, "routes": ["gateway"]})
        for workspace in workspaces:
            call(context, base, "PUT", f"/admin/workspaces/{workspace}/provider-grants/{PROVIDER}", {"enabled": True})
    else:
        seed_model(context, base, PROVIDER, MODEL, workspaces)
    for workspace, current in (("qa", project), ("demo", project), ("records", other)):
        path = f"/admin/workspaces/{workspace}/projects/{current}"
        policy = {
            "capabilities": [CAPABILITY], "tools": [TOOL], "resource_pools": [project],
            "model_ids": [MODEL], "max_concurrency": 2, "model_request_budget": 10,
        }
        call(context, base, "PUT", f"{path}/policy", {"expected_version": 1, "policy": policy, "limits": policy})
    for group in ("project", "operator", "auditor"):
        assign_group(context, base, group, ROLE[group], "qa")
    assign_group(context, base, "operator", ROLE["operator"], "demo")
    call(context, base, "PUT", "/admin/release-governance", {"enabled": True})
    call(context, base, "PUT", f"/admin/workspaces/qa/projects/{project}/release-governance", {"enabled": True})


def release_agent(platform, reviewer, base, project, agent):
    platform.goto(base + "#company-agents")
    press(link(platform, "建立 Agent 草稿"))
    textbox(platform, "Agent ID").fill(agent)
    textbox(platform, "名稱").fill("EA8 筆記摘要")
    textbox(platform, "能力").fill(CAPABILITY)
    textbox(platform, "變更原因代碼").fill("ea8_initial_release")
    platform.get_by_role("combobox", name="模型路由").select_option("gateway")
    textbox(platform, "Provider ID").fill(PROVIDER)
    textbox(platform, "模型 ID").fill(MODEL)
    textbox(platform, "每件任務模型請求上限").fill("2")
    textbox(platform, "工具白名單").fill(TOOL)
    save_draft(platform)
    preflight(platform)
    expect(platform.get_by_role("table", name="草稿結構化差異")).to_contain_text(TOOL)
    expect(button(platform, "核准草稿")).to_have_count(0)
    review_and_publish(platform, reviewer, base)
    stored = call(platform.context, base, "GET", f"/admin/company-agents/{agent}")
    assert stored["enabled"] and stored["tools"] == [TOOL] and stored["model_route"] == "gateway"

    fragment = f"#projects/{project}/agents?workspace_id=qa"
    platform.goto(base + fragment)
    press(button(platform, "分配公司 Agent"))
    textbox(platform, "公司 Agent ID").fill(agent)
    press(button(platform, "開啟分配草稿"))
    press(button(platform, "建立變更草稿"))
    textbox(platform, "變更原因代碼").fill("ea8_workspace_rollout")
    press(platform.get_by_role("checkbox", name="允許 Project 自訂"), "Space")
    save_draft(platform)
    preflight(platform)
    review_and_publish(platform, reviewer, base)
    press(link(platform, "返回 Agent 設定"))
    expect(platform.get_by_role("heading", name="生效分配")).to_be_visible()
    return fragment + "&agent_id=" + agent


def verify_release_conflict(platform, reviewer, base, agent):
    platform.goto(base + f"#company-agents/{agent}")
    press(button(platform, "建立變更草稿"))
    textbox(platform, "名稱").fill("EA8 版本更新")
    textbox(platform, "變更原因代碼").fill("ea8_version_update")
    draft = save_draft(platform)
    press(button(platform, "編輯草稿"))
    local_name = textbox(platform, "名稱")
    local_name.fill("EA8 保留的本機編輯")
    path = f"/admin/company-agents/{agent}/drafts/{draft}"
    changed = call(platform.context, base, "PATCH", path, {
        "expected_draft_version": 1, "change_reason_code": "ea8_concurrent_edit",
    })
    assert changed["draft_version"] == 2
    with platform.expect_response(lambda response: response.url == base + "v1" + path and
                                  response.request.method == "PATCH") as stale:
        press(button(platform, "儲存草稿"))
    assert stale.value.status == 409 and stale.value.json()["error"]["code"] == "version_conflict"
    expect(platform.get_by_role("alert")).to_contain_text("版本已變更")
    expect(local_name).to_have_value("EA8 保留的本機編輯")
    press(button(platform, "重新讀取發布狀態"))
    expect(platform.get_by_text("已讀取 Gateway 的最新發布狀態。")).to_be_visible()
    expect(local_name).to_have_value("EA8 保留的本機編輯")
    with platform.expect_response(lambda response: response.url == base + "v1" + path and
                                  response.request.method == "PATCH") as retried:
        press(button(platform, "儲存草稿"))
    assert retried.value.status == 200 and retried.value.json()["draft_version"] == 3
    preflight(platform)
    review_and_publish(platform, reviewer, base)

    press(button(platform, "從版本 1 建立回復草稿"))
    expect(platform.get_by_text("回復自版本 1，發布後會取得新的版本。", exact=True)).to_be_visible()
    preflight(platform)
    review_and_publish(platform, reviewer, base)
    revisions = call(platform.context, base, "GET", f"/admin/company-agents/{agent}/revisions")["revisions"]
    latest = max(revisions, key=lambda revision: revision["revision"])
    assert latest["revision"] == 3 and latest["restored_from_revision"] == 1
    assert latest["settings"]["name"] == "EA8 筆記摘要"


def verify_project(page, base, project, other, fragment, agent):
    sign_in(page, base, "project", fragment)
    effective = page.get_by_role("region", name="生效分配")
    expect(effective).to_contain_text(TOOL)
    expect(effective).to_contain_text("Project 可自訂")
    expect(link(page, "公司 Agent")).to_have_count(0)
    expect(link(page, "執行節點")).to_have_count(0)
    expect(link(page, "政策與配額")).to_have_count(0)
    expect(link(page, "API Keys")).to_have_count(0)
    expect(button(page, "分配公司 Agent")).to_have_count(0)
    path = f"/admin/workspaces/qa/projects/{project}/agents/{agent}"
    assignment = call(page.context, base, "GET", path)
    assert assignment["allow_project_customization"]
    assert assignment["agent"]["tools"] == [TOOL]
    page.reload(wait_until="networkidle")
    expect(page.get_by_label("目前 Project")).to_have_value(project)
    expect(page.get_by_label("目前 Workspace")).to_have_value("qa")
    expect(effective).to_contain_text(TOOL)
    page.goto(base + f"#projects/{other}/agents?workspace_id=records&agent_id={agent}")
    expect(page).to_have_url(base + "#scope")
    expect(page.get_by_role("heading", name="選擇授權範圍")).to_be_visible()
    expect(effective).to_have_count(0)
    call(page.context, base, "GET", f"/admin/workspaces/records/projects/{other}/agents", status=404)
    page.goto(base + f"#projects/{project}/keys?workspace_id=qa")
    expect(page).to_have_url(base + "#scope")
    call(page.context, base, "GET", f"/admin/workspaces/qa/projects/{project}/keys", status=404)


def publish_target(author, reviewer, base, workspace, project, agent):
    context = author.context
    scope = f"/admin/workspaces/{workspace}/projects/{project}"
    company = call(context, base, "GET", f"/admin/company-agents/{agent}")
    assignment = call(context, base, "GET", f"{scope}/agents/{agent}")
    publication = f"{scope}/publication"
    revisions = call(context, base, "GET", publication + "/revisions")["revisions"]
    settings = {"direct_agent_ids": [agent], "groups": {}, "agents": {
        agent: {"company_revision": company["revision"], "assignment_revision": assignment["revision"]},
    }}
    draft = call(context, base, "POST", publication + "/drafts", {
        "base_revision": revisions[0]["revision"] if revisions else 0, "change_reason_code": "browser-fixture", "settings": settings,
    }, status=201)
    action = f"{publication}/drafts/{draft['draft_id']}"
    expected = {"expected_draft_version": draft["draft_version"]}
    proof = call(context, base, "POST", action + "/preflight", expected)
    assert not proof["blocked"]
    if proof["approval_required"]:
        call(reviewer.context, base, "POST", action + "/approve", expected)
    return call(context, base, "POST", action + "/publish", expected)


def fixture_queue(platform, base, project, other, agent, node):
    context = platform.context
    keys = []
    for workspace, current in (("qa", project), ("records", other)):
        key = call(context, base, "POST", f"/admin/workspaces/{workspace}/projects/{current}/keys",
                   {"name": "EA8 合成消費端", "environment": "non_prod", "owner_actor_id": "fixture-owner",
                    "owning_team": "fixture", "description": "驗證任務範圍"}, status=201)
        keys.append(key["token"])
    node_token = call(context, base, "POST", "/admin/nodes", {
        "id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": "gateway",
        "pool_id": project, "capacity": 1, "projects": [{"workspace_id": "qa", "project_id": project}],
    }, status=201)["token"]
    call(context, base, "POST", f"/nodes/{node}/register", {
        "kind": "worker", "model_route": "gateway", "capabilities": [CAPABILITY], "ready_model_ids": [],
    }, token=node_token)
    task = call(context, base, "POST", "/tasks", {
        "target": {"type": "agent", "id": agent}, "input": {"text": SECRET_MARKER}, "idempotency_key": "ea8-notes-1",
    }, status=202, token=keys[0])
    other_task = call(context, base, "POST", "/tasks", {
        "target": {"type": "agent", "id": agent}, "input": {"text": SECRET_MARKER}, "idempotency_key": "ea8-records-1",
    }, status=202, token=keys[1])
    return task["task_id"], other_task["task_id"], node_token


def seed_other_assignment(platform, reviewer, base, other, agent):
    authority = platform.context
    path = f"/admin/workspaces/records/projects/{other}/agents/{agent}/drafts"
    draft = call(authority, base, "POST", path, {
        "base_revision": 0, "change_reason_code": "ea8_other_scope",
        "settings": {"allow_project_customization": False, "customization": {"domain_instructions": "", "skills": None}},
    }, status=201)
    action = f"{path}/{draft['draft_id']}"
    expected = {"expected_draft_version": draft["draft_version"]}
    proof = call(authority, base, "POST", action + "/preflight", expected)
    if proof["approval_required"]:
        if not reviewer.url.startswith(base):
            sign_in(reviewer, base, "reviewer", "#scope")
        call(reviewer.context, base, "POST", action + "/approve", expected)
    call(authority, base, "POST", action + "/publish", expected)


def fail_attempt(context, base, project, node, node_token, task_id):
    call(context, base, "POST", f"/nodes/{node}/register", {"kind": "worker", "model_route": "gateway", "capabilities": [CAPABILITY], "ready_model_ids": [MODEL]}, token=node_token)
    claimed = call(context, base, "POST", f"/nodes/{node}/claim", {"request_id": "ea8-claim"}, token=node_token)["assignment"]
    assert claimed["task_id"] == task_id
    attempt = f"/nodes/{node}/attempts/{claimed['attempt_id']}"
    request_id = "ea8-partial-receipt"
    receipt = {"lease_version": claimed["lease_version"], "request_id": request_id}
    reservation = call(context, base, "POST", attempt + "/model/reserve",
                       {**receipt, "request_sha256": hashlib.sha256(SECRET_MARKER.encode()).hexdigest()}, token=node_token)
    assert reservation["dispatch"]
    call(context, base, "POST", attempt + "/model/settle", {**receipt, "status": "unknown"}, token=node_token)
    call(context, base, "POST", attempt + "/finish",
         {"lease_version": claimed["lease_version"], "status": "failed", "reclaimed": True}, token=node_token)
    return claimed["attempt_id"]


def verify_operator(page, platform, base, project, task, other_task, node, node_token):
    actor = sign_in(page, base, "operator", f"#tasks?project_id={project}&workspace_id=qa&reason_code=model_not_ready")
    expect(link(page, "公司 Agent")).to_have_count(0)
    expect(link(page, "稽核紀錄")).to_have_count(0)
    row = page.get_by_role("row").filter(has_text=task).get_by_role("link")
    with page.expect_response(lambda response: f"/v1/admin/tasks/{task}/diagnostics?" in response.url) as result:
        press(row)
    assert result.value.status == 200
    diagnostic = result.value.json()
    assert diagnostic["queue"]["reason_code"] == "model_not_ready"
    assert diagnostic["queue"]["readiness"]["node_id"] == node
    assert diagnostic["config"]["agent_revision"] >= 1
    expect(page.get_by_role("heading", name="任務明細")).to_be_focused()
    expect(page.get_by_text("節點就緒狀態", exact=True)).to_be_visible()
    expect(page.get_by_text(node, exact=True).first).to_be_visible()
    shared = page.url
    page.reload(wait_until="networkidle")
    expect(page).to_have_url(shared)
    expect(page.get_by_label("目前 Workspace")).to_have_value("qa")

    attempt = fail_attempt(platform.context, base, project, node, node_token, task)
    expect(page.get_by_text("execution_failed", exact=True).first).to_be_visible(timeout=10000)
    expect(page.get_by_role("heading", name=f"Attempt {attempt}")).to_be_visible()
    expect(link(page, "查看 Project 政策")).to_have_count(0)
    page.get_by_text("模型收據與用量", exact=True).press("Enter")
    expect(page.get_by_text("部分用量未回報")).to_be_visible()
    assert SECRET_MARKER not in page.locator("main").inner_text()
    assert node_token not in page.locator("main").inner_text() and node_token not in page.url
    cross = call(page.context, base, "GET", f"/admin/tasks/{other_task}/diagnostics", status=404)
    assert cross["error"]["code"] == "not_found"

    page.context.set_offline(True)
    press(button(page, "重新整理診斷"))
    expect(page.get_by_role("alert")).to_contain_text("無法連線至 Gateway")
    expect(page.get_by_text("顯示最近一次成功取得的資料。", exact=False)).to_be_visible()
    page.context.set_offline(False)
    press(button(page, "重試"))
    expect(page.get_by_role("alert")).to_have_count(0)
    assert page.locator("main").evaluate("(main) => main.scrollWidth === main.clientWidth")

    call(platform.context, base, "PUT", f"/admin/actors/{actor}/grant-revocations", {
        "permission": "settings.read", "scope": {"project_id": project, "workspace_id": "qa"}, "revoked": True, "reason": "browser-fixture",
    }, status=204)
    expect(page).to_have_url(base + "#scope", timeout=10000)
    expect(page.get_by_text(task, exact=True)).to_have_count(0)
    assert not page.get_by_label("目前 Workspace").locator("option[value=qa]").count()
    page.get_by_label("目前 Workspace").select_option("demo")
    press(button(page, "導覽"))
    press(page.get_by_role("navigation", name="主要導覽").get_by_role("link", name="Agent 任務"))
    expect(page.get_by_role("heading", name="此範圍尚無任務")).to_be_visible()


def verify_auditor(page, base, project, task, agent):
    sign_in(page, base, "auditor", f"#audit?project_id={project}&workspace_id=qa")
    search = page.get_by_role("searchbox", name="搜尋事件")
    search.fill(task)
    with page.expect_response(lambda response: "/v1/admin/audit/events?" in response.url and
                              parse_qs(urlsplit(response.url).query).get("q") == [task]) as result:
        search.press("Enter")
    assert result.value.status == 200
    events = result.value.json()["events"]
    assert events and all(event["scope"] == {"project_id": project, "workspace_id": "qa"} for event in events)
    assert SECRET_MARKER not in result.value.text()
    expect(page.get_by_role("table", name="伺服器稽核事件")).to_be_visible()
    expect(link(page, "Agent 任務")).to_have_count(0)
    page.reload(wait_until="networkidle")
    expect(search).to_have_value(task)
    page.goto(base + f"#audit?project_id={project}&workspace_id=qa&action=revision.publish&q={agent}")
    row = page.get_by_role("table", name="伺服器稽核事件").get_by_role("row").filter(has_text="發布版本").first
    press(row.get_by_text("查看關聯資料", exact=True))
    press(link(row, "版本 1"))
    expect(page.get_by_role("heading", name="發布版本 1")).to_be_visible()
    expect(page.get_by_role("region", name="發布紀錄")).to_contain_text("ea8_workspace_rollout")


def verify_lifecycle(author, reader, base, project, evidence):
    agent = f"{project}-agent"
    release_fragment = f"#company-agents/{agent}"
    detail_fragment = f"#company-agents?agent_id={agent}"
    path = f"/admin/company-agents/{agent}"
    purpose = "彙整測試筆記並保留版本依據。"
    actor = sign_in(author, base, "platform", "#company-agents?create=1")
    owner = sign_in(reader, base, "reviewer", release_fragment)
    textbox(author, "Agent ID").fill(agent)
    textbox(author, "名稱").fill("生命週期測試 Agent")
    textbox(author, "能力").fill(CAPABILITY)
    seed_model(author.context, base, PROVIDER, MODEL, ())
    textbox(author, "Provider ID").fill(PROVIDER)
    textbox(author, "模型 ID").fill(MODEL)
    author.get_by_role("combobox", name="模型路由").select_option("node_direct")
    textbox(author, "變更原因代碼").fill("lifecycle_baseline")
    save_draft(author)
    preflight(author)
    review_and_publish(author, reader, base)

    author.goto(base + detail_fragment)
    fields = author.get_by_role("region", name="Agent 生命週期")
    expect(fields.get_by_text("未設定", exact=True)).to_have_count(2)
    press(link(author, "查看版本與草稿"))
    press(button(author, "建立變更草稿"))
    textbox(author, "變更原因代碼").fill("lifecycle_owner_and_purpose")
    textbox(author, "責任人識別碼").fill(owner)
    textbox(author, "用途").fill(purpose)
    if evidence:
        author.get_by_role("group", name="責任人與用途").screenshot(path=evidence / "lifecycle-draft.png")
    save_draft(author)
    preflight(author)
    difference = author.get_by_role("table", name="草稿結構化差異")
    expect(difference).to_contain_text(owner)
    expect(difference).to_contain_text(purpose)
    publish(author)
    assert call(author.context, base, "GET", path)["revision"] == 2

    reader.goto(base + detail_fragment)
    expect(reader.get_by_role("region", name="Agent 生命週期")).to_contain_text(purpose)

    author.get_by_text("帳戶", exact=True).click()
    press(button(author, "登出"))
    expect(link(author, "使用企業帳號登入")).to_be_visible()
    author.set_viewport_size({"width": 390, "height": 844})
    assert sign_in(author, base, "platform", detail_fragment) == actor
    expect(fields).to_contain_text(owner)
    expect(fields).to_contain_text(purpose)
    assert call(author.context, base, "GET", path)["lifecycle"] == {"owner_actor_id": owner, "purpose": purpose}
    assert author.evaluate("document.documentElement.scrollWidth === innerWidth")
    if evidence:
        fields.screenshot(path=evidence / "lifecycle-published-mobile.png")

    author.set_viewport_size({"width": 1280, "height": 900})
    author.goto(base + f"#audit?all=1&q={agent}&action=revision.publish")
    row = author.get_by_role("row").filter(has_text="lifecycle_owner_and_purpose")
    press(row.get_by_text("查看關聯資料", exact=True))
    expect(row).to_contain_text(purpose)
    expect(row).to_contain_text(owner)
    if evidence:
        row.screenshot(path=evidence / "lifecycle-audit.png")



def run(browser, base, project, auditor):
    other, agent, node = f"{project}-other", f"{project}-agent", f"{project}-node"
    contexts = []
    errors = []
    unexpected_requests = []
    completed = {}

    def page(width):
        context = browser.new_context(viewport={"width": width, "height": 900 if width > 390 else 844})
        contexts.append(context)
        tab = context.new_page()
        tab.set_default_timeout(7000)
        tab.on("pageerror", lambda error: errors.append(str(error)))

        def check_request(request):
            path = urlsplit(request.url).path
            if "/v1/" in path and (not path.startswith(urlsplit(base).path + "v1/admin/") or
                                  request.header_value("authorization")):
                unexpected_requests.append(path)

        tab.on("request", check_request)
        return tab

    try:
        start = monotonic()
        platform, reviewer = page(1280), page(1280)
        sign_in(platform, base, "platform", "#projects?all=1")
        with platform.expect_response(lambda response: urlsplit(response.url).path.endswith("/v1/admin/statistics")) as statistics:
            platform.goto(base + "#overview")
        assert statistics.value.status == 200
        expect(platform.get_by_role("heading", name="任務使用趨勢", exact=True)).to_be_visible()
        platform.goto(base + "#projects?all=1")
        create_projects(platform, base, project, other, managed_route="gateway")
        fragment = release_agent(platform, reviewer, base, project, agent)
        verify_release_conflict(platform, reviewer, base, agent)
        completed["平台上架與分配"] = monotonic() - start

        start = monotonic()
        verify_project(page(390), base, project, other, fragment, agent)
        completed["Project 生效與限域"] = monotonic() - start

        start = monotonic()
        seed_other_assignment(platform, reviewer, base, other, agent)
        publish_target(platform, reviewer, base, "qa", project, agent)
        publish_target(platform, reviewer, base, "records", other, agent)
        task, other_task, node_token = fixture_queue(platform, base, project, other, agent, node)
        verify_operator(page(390), platform, base, project, task, other_task, node, node_token)
        completed["值班診斷與撤權"] = monotonic() - start

        if auditor:
            start = monotonic()
            verify_auditor(page(1280), base, project, task, agent)
            completed["稽核搜尋"] = monotonic() - start

        assert not errors, "瀏覽器出現 JavaScript 錯誤"
        assert not unexpected_requests, "管理台請求離開 /corgi/v1/admin/ 或帶有 Bearer 標頭"
    finally:
        for context in contexts:
            context.close()
    print("EA8 live Gateway passed (/corgi/).")
    for label, seconds in completed.items():
        print(f"{label} · {seconds:.2f}s")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True, help="Integrated E1/E2/E3 Gateway executable")
    parser.add_argument("--admin-dir", type=Path, default=Path(__file__).resolve().parents[1] / "admin" / "dist")
    parser.add_argument("--browser-channel")
    parser.add_argument("--auditor", action="store_true")
    parser.add_argument("--lifecycle", action="store_true", help="Run only company Agent owner and purpose acceptance")
    parser.add_argument("--evidence-dir", type=Path, help="Save lifecycle screenshots in this directory")
    args = parser.parse_args()
    database_url = os.getenv("GATEWAY_DATABASE_URL")
    if not database_url:
        parser.error("Set GATEWAY_DATABASE_URL to an isolated local PostgreSQL database or schema")
    project = "ea8-" + uuid4().hex[:10]
    with local_gateway(args.gateway_bin.resolve(), args.admin_dir.resolve(), database_url) as (base, _):
        with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
            if args.lifecycle:
                if args.evidence_dir:
                    args.evidence_dir.mkdir(parents=True, exist_ok=True)
                def lifecycle_page():
                    page = browser.new_page(viewport={"width": 1280, "height": 900})
                    page.set_default_timeout(10000)
                    return page
                verify_lifecycle(lifecycle_page(), lifecycle_page(), base, project, args.evidence_dir)
            else:
                run(browser, base, project, args.auditor)
