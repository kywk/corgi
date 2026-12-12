"""EG15 瀏覽器契約。建置 ui 後以 Playwright Python 執行，不需 Gateway 或 DB。"""
import json
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

from workbench_pw09 import Contract, DIST, ORIGIN, PROJECT, WHEN, no_overflow, session_for

CATALOG = "/company-agents"
REMOTE = CATALOG + "/upstream"
DIGEST = "a" * 64


class GatewayContract(Contract):
    def __init__(self):
        super().__init__()
        self.actor = "pw01-owner"
        self.approved = None
        self.summary = None

    def current_session(self):
        # 登錄與覆核由兩名同權限的管理者操作。
        session = session_for("pw01-owner", self.revoked)
        session["actor"]["id"] = self.actor
        return session

    def handle(self, route):
        req = route.request
        path = urlsplit(req.url).path.removeprefix("/admin/v1/admin")
        method = req.method
        body = req.post_data_json if req.post_data else None
        if path == CATALOG and method == "GET":
            route.fulfill(json={"agents": [self.summary] if self.summary else []})
        elif path == CATALOG and method == "POST":
            assert body["kind"] == "remote" and body["id"] == "upstream"
            assert body["remote"]["connection_mode"] == "connector" and "model_id" not in body
            remote = body.pop("remote")
            self.summary = dict(body, revision=1, pricing={"kind": "free"})
            self.agent = dict(self.summary, remote=remote)
            self.agent["remote"].update(health="unknown", sync_status="pending", credential_configured=False,
                                        incompatible=False, candidate=None, approved_revision=None)
            route.fulfill(status=201, json=self.agent)
        elif path == REMOTE and method == "GET":
            route.fulfill(json=self.agent)
        elif path == REMOTE + "/sync" and method == "POST":
            candidate = {"endpoint": "https://agent.example.invalid/http", "protocol_version": "1.0",
                         "digest": DIGEST, "card": {"name": "Notes"},
                         "diff": {"changes": ["name"], "submitted_by": self.actor}}
            self.agent["remote"].update(health="healthy", sync_status="succeeded", discovered_revision=1,
                                        last_success_at=WHEN, candidate=candidate)
            route.fulfill(status=202, json={"sync_status": "succeeded", "sync_id": "sync-1"})
        elif path == REMOTE + "/approve" and method == "POST":
            assert self.actor == "reviewer" and body["expected_revision"] == 1 and body["digest"] == DIGEST
            self.approved = body["contract"]
            result = {"approved_revision": 1, "approved_by": self.actor}
            self.agent["remote"].update(result)
            route.fulfill(json=result)
        elif path == "/workspaces/ws-notes/agent-grants/upstream" and method == "GET":
            route.fulfill(json={"workspace_id": "ws-notes", "agent_id": "upstream", "enabled": self.granted, "revision": int(self.granted)})
        elif path == "/workspaces/ws-notes/agent-grants/upstream" and method == "PUT":
            assert body == {"enabled": True, "expected_revision": 0, "reason": "checked"}
            self.granted = True
            route.fulfill(json={"enabled": True, "revision": 1})
        elif path == PROJECT + "/agents/upstream" and method == "PUT":
            assert self.granted and self.approved and body == {"remote_revision": 1}
            assignment = dict(body, workspace_id="ws-notes", project_id="pr-notes", agent_id="upstream",
                              revision=2, kind="remote", agent=self.summary, grant_enabled=True)
            self.assignments.append(assignment)
            route.fulfill(json=assignment)
        else:
            super().handle(route)


def measure(label, *controls):
    boxes = []
    for control in controls:
        expect(control).to_be_visible()
        boxes.append(control.bounding_box())
    heights = [box["height"] for box in boxes]
    print(label, heights, "px", flush=True)
    assert min(heights) > 0 and max(heights) - min(heights) <= 1
    for box in boxes[1:]:
        delta = abs(box["y"] - boxes[0]["y"])
        assert delta <= 1 or delta >= min(heights), (label, boxes)


def verify(page, fixture, width):
    def button(name):
        return page.get_by_role("button", name=name, exact=True)

    def menu(label):
        control = page.get_by_role("combobox", name=label, exact=True)
        expect(control).to_have_js_property("tagName", "SELECT")
        return control

    page.goto(ORIGIN + "#projects/pr-notes/agents?workspace_id=ws-notes")
    panel = page.get_by_text("遠端 Agent 登錄、覆核與分配", exact=True)
    panel.press("Enter")
    catalog = menu("公司遠端 Agent")
    register = button("登錄遠端 Agent")
    measure("目錄／登錄", catalog, register)
    register.press("Enter")
    mode = menu("連線模式")
    timeout = page.locator('input[name="timeout_seconds"]')
    measure("連線模式／逾時", mode, timeout)
    mode.focus()
    mode.select_option("connector")
    mode.press("Tab")
    expect(timeout).to_be_focused()
    for name, value in {"id": "upstream", "name": "Notes", "capability": "summarize",
                        "card_url": "https://agent.example.invalid/card", "cost_policy_id": "basic"}.items():
        page.locator(f'.remote-agent input[name="{name}"]').fill(value)
    button("確認登錄").click()
    button("同步名片").click()
    button("確認同步名片").click()
    expect(page.get_by_text("本次由你同步", exact=False)).to_be_visible()
    expect(button("核准候選版本")).to_be_disabled()
    fixture.actor = "reviewer"
    page.reload()
    panel.press("Enter")
    catalog.select_option("upstream")
    page.locator(".remote-agent summary").filter(has_text="name").click()
    expect(page.locator(".remote-agent pre").first).to_contain_text("Notes")
    button("核准候選版本").click()
    editor = page.locator('textarea[name="contract"]')
    template = editor.input_value()
    editor.fill("{")
    expect(page.get_by_text("請確認契約 JSON 格式。")).to_be_visible()
    expect(button("確認核准候選版本")).to_be_disabled()
    editor.fill(template)
    page.get_by_label("已核對名片差異與業務契約").check()
    page.locator('.remote-agent input[name="reason"]').fill("checked")
    button("確認核准候選版本").click()
    expect(page.get_by_text("此候選已核准。")).to_be_visible()
    button("授權 Workspace").click()
    page.locator('.remote-agent input[name="reason"]').fill("checked")
    button("確認授權 Workspace").click()
    button("分配至 Project").click()
    button("確認分配至 Project").click()
    expect(page.get_by_text("分配 v2 已固定遠端 v1", exact=False)).to_be_visible()
    no_overflow(page, width)

    page.goto(ORIGIN + "#projects/pr-notes?workspace_id=ws-notes&create=1")
    page.get_by_label("異動原因代碼").fill("remote_release")
    menu("已分配的 Agent 與模型").select_option("upstream")
    expect(button("加入 Agent 版本")).to_be_enabled()
    button("加入 Agent 版本").press("Enter")
    formal = page.get_by_label("使用正式別名發布 A2A 與 MCP")
    expect(formal).to_be_checked()
    expect(formal).to_be_disabled()
    page.get_by_label("成員契約（JSON）").fill(template)
    button("加入 Group").click()
    group = page.get_by_role("textbox", name="Group ID", exact=True)
    group.fill("chain")
    strategy = menu("調度策略")
    measure("Group／策略／狀態", group, strategy, menu("Group 調用狀態"))
    strategy.select_option("round_robin")
    menu("Group 成員").select_option("upstream")
    button("加入成員").click()
    page.get_by_label("發布別名").fill("notes")
    page.get_by_label("MCP 工具名稱").fill("notes.summary")
    no_overflow(page, width)
    assert page.locator(":invalid").count() == 0, page.locator(":invalid").evaluate_all("els=>els.map(e=>[e.name,e.validationMessage])")
    button("儲存草稿").click()
    expect(page.get_by_role("heading", name="專案發布草稿")).to_be_visible()
    settings = fixture.draft["settings"]
    assert settings["agents"]["upstream"] == {"remote_revision": 1, "assignment_revision": 2,
                                             "contract": json.loads(template)}
    assert settings["groups"]["chain"] == {"agent_ids": ["upstream"], "strategy": "round_robin"}
    assert settings["aliases"] == [{"target": {"type": "group", "id": "chain"}, "alias": "notes",
                                    "tool_name": "notes.summary", "contract": fixture.approved}]
    assert not fixture.aborted, fixture.aborted


if __name__ == "__main__":
    if not (DIST / "index.html").is_file():
        raise SystemExit("請先在 ui 執行 npm run build")
    with sync_playwright() as pw:
        for engine in (pw.chromium, pw.webkit):
            with engine.launch() as browser:
                for width in (1440, 390):
                    print(engine.name, width, flush=True)
                    with browser.new_context(viewport={"width": width, "height": 1000}) as context:
                        page = context.new_page()
                        page.set_default_timeout(7000)
                        errors = []
                        page.on("pageerror", lambda error: errors.append(str(error)))
                        fixture = GatewayContract()
                        page.route(ORIGIN + "**", fixture.handle)
                        verify(page, fixture, width)
                        assert not errors, errors
