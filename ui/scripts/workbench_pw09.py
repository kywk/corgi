"""Browser contract checks for the production admin bundle.

Run after npm run build with the Playwright environment in ui/README.md.
Only the browser's HTTP responses are recorded or synthesized here. An integrated
Gateway, PostgreSQL, and enterprise directory are covered by deployment acceptance.
"""
import argparse
import json
import mimetypes
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

ROOT = Path(__file__).resolve().parents[2]
DIST = ROOT / "ui/admin/dist"
FIXTURES = ROOT / "contracts/fixtures/project-workbench"
RBAC = json.loads((FIXTURES / "rbac/workbench.json").read_text())
STATS = json.loads((ROOT / "contracts/fixtures/admin-workbench/statistics.json").read_text())
ORIGIN = "http://pw09.test/admin/"
NOTES = "workspace_id=ws-notes&project_id=pr-notes"
RECORDS = "workspace_id=ws-records&project_id=pr-records"
PROJECT = "/workspaces/ws-notes/projects/pr-notes"
PUBLICATION = PROJECT + "/publication"
MODEL = {"provider_id": "atlas", "model_id": "summary-v1"}
SUMMARY = {"id": "summary", "name": "摘要", "enabled": True, "capability": "summarize", "revision": 2,
           "kind": "managed", "tools": [], "skills": [], "pricing": {"kind": "free"}, **MODEL}
ROLES = {
    "superadmin": "平台超級管理者",
    "ai manager": "AI 管理者",
    "workspace admin": "Workspace 管理者",
    "workspace manager": "Workspace 配置管理者",
    "business manager": "商務檢視者",
    "audit": "稽核人員",
}
WHEN = "2026-12-03T03:00:00Z"
PACKAGE = {
    "host_type": "claude_code", "entrypoint": "SKILL.md", "version": "1.0.0", "sha256": "c" * 64,
    "attachments": [
        {"path": "SKILL.md", "size_bytes": 5, "sha256": "a" * 64},
        {"path": "references/guide.md", "size_bytes": 5, "sha256": "b" * 64},
    ],
}
RESOURCE_SETTINGS = {
    "name": "歷史查閱技能", "slug": "history-skill", "description": "用於專案摘要。",
    "content_format": "skill_package", "text_body": "歷史版本本文", "required_tools": [], "package": PACKAGE,
}
TASK = {
    "task_id": "task-notes", "project_id": "pr-notes", "workspace_id": "ws-notes", "capability": "summarize",
    "user_id": "service-notes", "agent_id": "summary", "target": {"type": "group", "id": "chain"}, "effective_agent_id": "backup",
    "execution_kind": "production", "status": "failed", "reason_code": "execution_failed",
    "publication_revision": 3, "created_at": WHEN, "updated_at": WHEN, "policy_version": 2,
    "workflow_run_id": "workflow-notes", "workflow_step": 1,
}
WORKFLOW = {
    "run_id": "workflow-notes", "scope": {"project_id": "pr-notes", "workspace_id": "ws-notes"},
    "workflow_id": "summary", "workflow_version": 1, "parent_task_id": "task-notes", "policy_version": 2,
    "status": "waiting_approval", "approval": {"status": "waiting", "version": 1, "deadline": WHEN},
    "steps": [
        {"step": 1, "agent_id": "summary", "agent_revision": 1, "assignment_revision": 2,
         "status": "succeeded", "task_id": "task-notes", "attempt_id": "attempt-backup"},
        {"step": 2, "agent_id": "handoff", "agent_revision": 1, "assignment_revision": 1, "status": "undispatched"},
    ],
    "reconciliation": "not_dispatched", "created_at": WHEN, "updated_at": WHEN,
}
TRACE = {
    "task": TASK, "config": {"agent_revision": 1, "assignment_revision": 2}, "events": [],
    "attempts": [
        {"attempt_id": "attempt-first", "node_id": "worker", "lease_version": 1, "expires_at": WHEN,
         "effective_agent_id": "summary", "provider_id": "atlas", "model_id": "summary-v1",
         "model_route": "gateway", "outcome": "failed", "reason_code": "not_sent"},
        {"attempt_id": "attempt-backup", "node_id": "worker", "lease_version": 2, "expires_at": WHEN,
         "effective_agent_id": "backup", "provider_id": "boreal", "model_id": "summary-v1", "model_route": "gateway",
         "pending_reconciliation": True,
         "snapshot": {"publication_revision": 3, "agent_revision": 1, "assignment_revision": 2, "policy_version": 2,
                      "agent_resources": {"manifest_sha256": "d" * 64, "entries": [
                          {"kind": "skill", "source": "workbench_group_shared", "trust": "project", "required": False,
                           "text_sha256": "e" * 64, "text_size_bytes": 5,
                           "ref": {"resource_id": "history-skill", "revision": 1}, "package": PACKAGE}
                      ]}}},
    ],
}


def read_assignments(actor):
    groups = RBAC["groups_by_actor"].get(actor, [])
    return [
        {**entry, "revision": 1, "actions": RBAC["role_actions"][entry["role"]] + entry.get("permissions", [])}
        for entry in RBAC["assignments"]
        if entry.get("actor_id") == actor or entry.get("group_id") in groups
    ]


def session_for(actor, revoked):
    assignments = [entry for entry in read_assignments(actor) if entry["id"] not in revoked]
    workspaces = [
        {"id": workspace, "project_ids": info["project_ids"]}
        for workspace, info in RBAC["workspaces"].items()
        if any(entry["scope"].get("workspace_id", workspace) == workspace for entry in assignments)
    ]
    return None if not assignments else {
        "actor": {"kind": "human", "id": actor, "role": assignments[0]["role"]},
        "assignments": assignments, "workspaces": workspaces,
    }



class Contract:
    def __init__(self):
        self.actor = None
        self.revoked = set()
        self.granted = False
        self.assignments = [{"workspace_id": "ws-notes", "project_id": "pr-notes", "agent_id": "summary",
                             "agent": SUMMARY, "revision": 3, **MODEL}]
        self.draft = None
        self.conflict = True
        self.aborted = []
        self.requests = []
        self.acknowledged = False

    def current_session(self):
        return session_for(self.actor, self.revoked) if self.actor else None

    def handle(self, route):
        request = route.request
        address = urlsplit(request.url)
        path = address.path.removeprefix("/admin")
        query = parse_qs(address.query)
        method = request.method
        if not path.startswith("/v1/admin"):
            asset = DIST / (path.lstrip("/") or "index.html")
            if asset.is_file():
                route.fulfill(path=str(asset), content_type=mimetypes.guess_type(asset.name)[0])
            else:
                route.fulfill(status=404)
            return
        path = path.removeprefix("/v1/admin")
        body = request.post_data_json if request.post_data else None
        self.requests.append((method, path, query, body))

        def respond(payload, status=200):
            route.fulfill(status=status, json=payload)

        if path == "/session/ldap":
            assert method == "POST" and not query
            if body == {"username": "operator", "password": "invalid-password"}:
                respond({"error": {"code": "unauthenticated"}}, 401)
                return
            assert body == {"username": "operator", "password": "test-password"}
            self.actor = "pw01-admin"
            respond(self.current_session())
            return
        if path == "/session" and method == "DELETE":
            self.actor = None
            route.fulfill(status=204)
            return
        session = self.current_session()
        if not session:
            respond({"error": {"code": "unauthenticated"}}, 401)
            return
        if path == "/session":
            respond(session)
        elif path == "/workspaces":
            respond({"workspaces": [{"id": workspace["id"], "name": RBAC["workspaces"][workspace["id"]]["name"],
                                      "status": "active", "created_at": WHEN} for workspace in session["workspaces"]]})
        elif path == PROJECT + "/availability":
            respond({"projectId": "pr-notes", "revision": 1, "affectedAliases": [], "status": "active", "enabled": True})
        elif path == PROJECT:
            respond({"workspace_id": "ws-notes", "id": "pr-notes", "name": "筆記 Project", "status": "active",
                     "created_at": WHEN, "policy_version": 1, "policy": {"max_concurrency": 1}, "limits": {"max_concurrency": 1}})
        elif path == "/statistics":
            respond(STATS)
        elif path == "/tasks":
            respond({"tasks": [TASK]})
        elif path == "/tasks/task-notes/diagnostics":
            respond(TRACE)
        elif path == "/workflow-runs/workflow-notes":
            assert query.get("project_id") == ["pr-notes"]
            respond(WORKFLOW)
        elif path == "/role-assignments":
            respond({"assignments": [*read_assignments("pw01-owner"), *read_assignments("pw01-admin")]})
        elif path == "/providers":
            respond({"providers": [{"id": "atlas", "name": "Atlas", "kind": "openai_compatible", "enabled": True,
                                    "credential_configured": True, "available": True, "version": 1,
                                    "endpoint": "https://provider.invalid", "sync_status": "succeeded", "last_sync_success_at": WHEN}]})
        elif path == "/workspaces/ws-notes/provider-grants":
            respond({"grants": [{"workspace_id": "ws-notes", "provider_id": "atlas", "enabled": self.granted}]})
        elif path == "/workspaces/ws-notes/provider-grants/atlas" and method == "PUT":
            self.granted = body["enabled"]
            respond({"workspace_id": "ws-notes", "provider_id": "atlas", **body})
        elif path == "/workspaces/ws-notes/models":
            respond({"models": [MODEL]})
        elif path == PROJECT + "/agents" and method == "GET":
            respond({"assignments": self.assignments})
        elif path in (PROJECT + "/agent-resources", PROJECT + "/effective-agent-resources"):
            respond({"workspace_id": "ws-notes", "project_id": "pr-notes", "resources": []})
        elif path == PUBLICATION + "/revisions":
            respond({"governance_enabled": True, "revisions": []})
        elif path == PUBLICATION + "/drafts" and method == "POST":
            self.draft = {"draft_id": "draft-pw09", "draft_version": 1, "base_revision": body["base_revision"],
                          "settings": body["settings"], "change_reason_code": body["change_reason_code"],
                          "author_id": self.actor, "state": "draft", "updated_at": WHEN}
            respond(self.draft, 201)
        elif path == PUBLICATION + "/drafts":
            respond({"drafts": [self.draft] if self.draft else []})
        elif path == PUBLICATION + "/drafts/draft-pw09" and method == "PATCH":
            if self.conflict:
                self.conflict = False
                self.draft["draft_version"] += 1
                respond({"error": {"code": "version_conflict"}}, 409)
            else:
                assert body["expected_draft_version"] == self.draft["draft_version"]
                self.draft.update(settings=body["settings"], change_reason_code=body["change_reason_code"],
                                  draft_version=self.draft["draft_version"] + 1)
                respond(self.draft)
        elif path == PUBLICATION + "/drafts/draft-pw09":
            respond(self.draft)
        elif path == "/audit/events":
            respond({"events": []})
        elif path == "/audit/exports" and method == "POST":
            assert body["scope"] == {"workspace_id": "ws-notes", "project_id": "pr-notes"}
            respond({"checkpoint_id": "checkpoint-pw09", "cursor": "initial", **body}, 201)
        elif path == "/audit/exports/checkpoint-pw09":
            event = {"event_id": "event-pw09", "action": "provider.grant.write", "at": WHEN, "outcome": "ok",
                     "scope": {"workspace_id": "ws-notes", "project_id": "pr-notes"}}
            respond({"cursor": "initial", "delivery_cursor": "page-one", "events": [event]} if not self.acknowledged
                    else {"cursor": "page-one", "events": []})
        elif path == "/audit/exports/checkpoint-pw09/ack":
            assert body == {"cursor": "page-one"}
            self.acknowledged = True
            respond({"checkpoint_id": "checkpoint-pw09", "cursor": "page-one"})
        elif path == "/agent-resources":
            respond({"resources": [{"resource_id": "history-skill", "kind": "skill", "scope": "platform", "status": "active",
                                    "latest_revision": 2, "created_at": WHEN, **RESOURCE_SETTINGS}]})
        elif path == "/agent-resources/history-skill":
            respond({"resource_id": "history-skill", "kind": "skill", "scope": "platform", "status": "active",
                     "latest_revision": 2, "created_at": WHEN, **RESOURCE_SETTINGS})
        elif path in ("/agent-resources/history-skill/versions", "/agent-resources/history-skill/versions/1"):
            version = {"resource_id": "history-skill", "revision": 1, "previous_revision": 0, "draft_version": 1,
                       "status": "published", "author": session["actor"], "published_by": session["actor"], "published_at": WHEN,
                       "change_reason_code": "release", "text_sha256": "e" * 64, "text_size_bytes": 5,
                       "settings": RESOURCE_SETTINGS, **RESOURCE_SETTINGS}
            respond(version if path.endswith("/1") else {"versions": [version]})
        elif path == "/agent-resources/history-skill/usage":
            respond({"usage": [], "total": 0})
        elif path == "/agent-resources/history-skill/versions/1/attachments/" + "b" * 64:
            route.fulfill(body="guide", content_type="application/octet-stream")
        elif path in ("/release-governance", PROJECT + "/release-governance"):
            respond({"enabled": True})
        else:
            self.aborted.append((method, path, query))
            respond({"error": {"code": "not_found"}}, 404)


def navigate(page, contract, actor, fragment):
    contract.actor = actor
    page.goto(ORIGIN + fragment)
    page.reload()
    expect(page.get_by_role("link", name="Corgi 首頁")).to_be_visible()


def no_overflow(page, width):
    page.set_viewport_size({"width": width, "height": 1000})
    overflowing = page.evaluate("document.documentElement.scrollWidth > window.innerWidth")
    assert not overflowing, f"page overflows at {width}px: {page.url}"


def checked(page, fragment):
    assert page.url.endswith(fragment), page.url


def test(page, contract, screenshots, login_only):
    deep = "#tasks/task-notes?" + NOTES
    page.goto(ORIGIN + deep)
    login = page.get_by_role("button", name="使用企業帳號登入")
    expect(login).to_be_visible()
    if screenshots:
        page.screenshot(path=screenshots / "login-1440.png")
    no_overflow(page, 390)
    if screenshots:
        page.screenshot(path=screenshots / "login-390.png")
    no_overflow(page, 1440)
    page.locator('input[name="username"]').fill("operator")
    password = page.locator('input[name="password"]')
    password.fill("invalid-password")
    password.press("Enter")
    expect(page.get_by_role("alert")).to_contain_text("企業帳號或密碼錯誤")
    assert page.url == ORIGIN + deep
    password.fill("test-password")
    login.click()
    expect(page.get_by_role("heading", name="任務明細")).to_be_visible()
    checked(page, deep)
    if login_only:
        verify_session_end(page, contract)
        return
    page.get_by_text("查看當次執行快照").click()
    expect(page.get_by_text("references/guide.md", exact=True)).to_be_visible()
    expect(page.get_by_text("SKILL.md", exact=True).last).to_be_visible()
    expect(page.get_by_text("boreal", exact=True)).to_be_visible()
    expect(page.get_by_text("待對帳", exact=True)).to_be_visible()
    for width in (1440, 1280, 390, 1920):
        no_overflow(page, width)
    no_overflow(page, 390)
    if screenshots:
        page.screenshot(path=screenshots / "task-390.png", full_page=True)
    no_overflow(page, 1440)
    page.get_by_role("link", name="查看工作流程（步驟 1）").click()
    expect(page.get_by_role("heading", name="工作流程執行")).to_be_visible()
    page.reload()
    expect(page.get_by_role("heading", name="委派步驟")).to_be_visible()
    expect(page.get_by_role("link", name="task-notes").first).to_have_attribute("href", deep)

    for actor, role in [("pw01-owner", "superadmin"), ("pw01-provider", "ai manager"), ("pw01-admin", "workspace admin"),
                        ("pw01-builder", "workspace manager"), ("pw01-finance", "business manager"), ("pw01-audit-only", "audit")]:
        navigate(page, contract, actor, "#access?" + NOTES)
        table = page.get_by_role("table", name="我的有效角色與授權來源")
        expect(table.get_by_role("rowheader", name=ROLES[role])).to_be_visible()
    if screenshots:
        page.screenshot(path=screenshots / "identity-1440.png")
    contract.revoked.add("finance")
    navigate(page, contract, "pw01-builder", deep)
    expect(page.get_by_role("heading", name="目前無法存取這個頁面")).to_be_visible()
    contract.revoked.remove("finance")

    navigate(page, contract, "pw01-provider", "#providers?" + NOTES)
    expect(page.get_by_role("link", name="新增 Provider")).to_have_count(0)
    page.get_by_role("combobox", name="Provider", exact=True).select_option("atlas")
    page.get_by_role("button", name="授予使用權").click()
    expect(page.get_by_text("atlas 已授權。")).to_be_visible()
    page.reload()
    grants = page.get_by_role("table", name="Workspace 的 Provider 授權")
    expect(grants.get_by_text("已授權", exact=True)).to_be_visible()
    grants.get_by_role("button", name="撤回").click()
    page.get_by_role("button", name="確認撤回").click()
    expect(grants.get_by_text("已撤回", exact=True)).to_be_visible()
    assert not contract.granted

    navigate(page, contract, "pw01-admin", "#projects/pr-notes?workspace_id=ws-notes")
    expect(page.get_by_role("link", name="專案的 API Key")).to_have_attribute(
        "href", "#api-keys?workspace_id=ws-notes&project_id=pr-notes",
    )
    expect(page.get_by_role("heading", name="專案營運")).to_be_visible()
    if screenshots:
        page.screenshot(path=screenshots / "project-1440.png", full_page=True)
    page.get_by_role("link", name="新增發布草稿").click()
    page.get_by_label("異動原因代碼").fill("first_release")
    page.get_by_label("已分配的 Agent 與模型").select_option("summary")
    page.get_by_role("button", name="加入 Agent 版本").click()
    page.get_by_label("發布為直呼目標").check()
    page.get_by_role("button", name="加入 Group").click()
    page.get_by_label("Group ID").fill("chain")
    page.get_by_label("Group 成員", exact=True).select_option("summary")
    page.get_by_role("button", name="加入成員", exact=True).click()
    page.get_by_role("button", name="儲存草稿").click()
    expect(page.get_by_role("heading", name="專案發布草稿")).to_be_visible()
    assert contract.draft["settings"]["agents"]["summary"] == {"company_revision": 2, "assignment_revision": 3}
    assert contract.draft["settings"]["groups"]["chain"] == {"strategy": "ordered", "agent_ids": ["summary"]}
    page.reload()
    page.get_by_role("button", name="編輯草稿").click()
    page.get_by_label("異動原因代碼").fill("retained_after_conflict")
    page.get_by_role("button", name="儲存草稿").click()
    page.get_by_role("button", name="查閱伺服器版本").click()
    expect(page.get_by_label("異動原因代碼")).to_have_value("retained_after_conflict")
    page.get_by_role("button", name="用表單內容更新這個版本").click()
    page.get_by_role("button", name="儲存草稿").click()
    expect(page.get_by_label("異動原因代碼")).to_have_count(0)
    assert contract.draft["change_reason_code"] == "retained_after_conflict"

    marked_requests = len(contract.requests)
    page.goto(ORIGIN + "#tasks/task-other?" + RECORDS)
    expect(page.get_by_role("heading", name="目前無法存取這個頁面")).to_be_visible()
    assert not any("task-other" in path for _, path, _, _ in contract.requests[marked_requests:])
    expect(page.get_by_text("boreal", exact=True)).to_have_count(0)

    navigate(page, contract, "pw01-reviewer", "#audit?" + RECORDS)
    expect(page.get_by_role("heading", name="稽核紀錄")).to_be_visible()
    expect(page.get_by_role("button", name="建立目前條件的匯出")).to_have_count(0)
    page.goto(ORIGIN + "#audit?" + NOTES)
    page.get_by_role("button", name="建立目前條件的匯出").click()
    expect(page.get_by_role("heading", level=1, name="稽核匯出")).to_be_visible()
    page.reload()
    with page.expect_download() as download:
        page.get_by_role("button", name="下載本批 JSON").click()
    assert json.loads(download.value.path().read_text())[0]["event_id"] == "event-pw09"
    page.get_by_role("button", name="確認已收取").click()
    expect(page.get_by_text("已確認這批稽核紀錄。")).to_be_visible()
    assert contract.acknowledged

    navigate(page, contract, "pw01-owner", "#agent-resources?resource_id=history-skill&revision=1")
    expect(page.get_by_text("references/guide.md", exact=True)).to_be_visible()
    expect(page.get_by_text("歷史版本本文", exact=True)).to_be_visible()
    no_overflow(page, 390)
    with page.expect_download() as download:
        page.get_by_role("button", name="下載附件 v1 references/guide.md").click()
    assert download.value.path().read_text() == "guide"

    navigate(page, contract, "pw01-admin", deep)
    expect(page.get_by_role("heading", name="任務明細")).to_be_visible()
    verify_session_end(page, contract)


def verify_session_end(page, contract):
    contract.revoked.add("notes-admin")
    expect(page.get_by_role("heading", name="登入管理台")).to_be_visible(timeout=10000)
    expect(page.get_by_role("heading", name="任務明細")).to_have_count(0)
    contract.revoked.clear()
    page.locator('input[name="username"]').fill("operator")
    page.locator('input[name="password"]').fill("test-password")
    page.get_by_role("button", name="使用企業帳號登入").click()
    expect(page.get_by_role("heading", name="任務明細")).to_be_visible()
    page.locator(".admin-account > summary").press("Enter")
    page.get_by_role("button", name="登出").click()
    expect(page.get_by_role("heading", name="登入管理台")).to_be_visible()
    assert not urlsplit(page.url).fragment
    assert not contract.aborted, contract.aborted


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--screenshots", type=Path)
    parser.add_argument("--login-only", action="store_true", help="Check LDAP login, revocation and logout")
    parser.add_argument("--chromium-executable")
    parser.add_argument("--single-process", action="store_true")
    args = parser.parse_args()
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    if not (DIST / "index.html").is_file():
        parser.error("Run npm run build in ui first")
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=args.chromium_executable,
                                             args=["--single-process", "--no-zygote"] if args.single_process else [])
        page = browser.new_page(viewport={"width": 1440, "height": 1000})
        page.set_default_timeout(7000)
        page_errors = []
        page.on("pageerror", lambda error: page_errors.append(str(error)))
        contract = Contract()
        page.route(ORIGIN + "**", contract.handle)
        try:
            test(page, contract, args.screenshots, args.login_only)
            assert not page_errors, page_errors
        finally:
            browser.close()
    print("PW09 LDAP browser contracts passed" if args.login_only else "PW09 browser contracts passed")


if __name__ == "__main__":
    main()
