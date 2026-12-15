"""Check the built management console against an isolated single-track Gateway."""

import argparse
import json
import os
import sys
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit
from uuid import uuid4

from playwright.sync_api import Error as PlaywrightError, expect, sync_playwright

if sys.flags.isolated:
    sys.path.append(str(Path(__file__).resolve().parent))

from enterprise_ldap_fixture import submit_login
from gateway_fixture import delegate, publication_settings


@contextmanager
def model_catalog(model):
    class Catalog(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path != "/v1/models":
                self.send_error(404)
                return
            body = json.dumps({"data": [{"id": model}]}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Catalog) as server:
        worker = Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}/v1"
        finally:
            server.shutdown()
            worker.join()


def run(browser, base, admin_token, screenshots, ldap_account=None, ldap_reviewer=None, fixture_id=None):
    suffix = fixture_id or uuid4().hex[:8]
    workspace = f"smoke-{suffix}"
    sibling = f"sibling-{suffix}"
    slug = "notes"
    provider = f"provider-{suffix}"
    model = "summary"
    agent = f"summary-{suffix}"
    scope = ""
    browser_errors = []
    failed_reads = []
    requests = []

    with browser.new_context(viewport={"width": 1440, "height": 900}) as context:
        page = context.new_page()
        page.set_default_timeout(8000)
        page.on("pageerror", lambda error: browser_errors.append(type(error).__name__))
        page.on("request", lambda request: requests.append(request) if "/v1/" in request.url else None)

        def response_failed(response):
            path = urlsplit(response.url).path
            if "/v1/admin/" in path and response.status >= 400 and response.request.method == "GET":
                if path.endswith(scope + "/publication") and response.status == 404:
                    return  # 首次核發 Key 時，尚未發布任何版本。
                if not path.endswith(("/session", "/draft")):
                    failed_reads.append((path, response.status))

        page.on("response", response_failed)

        def api(method, path, body=None, status=200, *, client=context.request, credential=None):
            headers = {"Authorization": f"Bearer {credential}"} if credential else {}
            response = client.fetch(base + "/v1" + path, method=method, data=body, headers=headers)
            if response.status != status:
                content_type = response.headers.get("content-type", "")
                code = response.json().get("error", {}).get("code") if "application/json" in content_type else None
                raise AssertionError(f"{method} {path}: expected HTTP {status}, got {response.status} ({code})")
            return response.json() if status != 204 else None

        def action(name, role="button"):
            return page.get_by_role(role, name=name, exact=True)

        def open_page(fragment):
            page.goto(base + "/#" + fragment)
            page.get_by_role("main").wait_for()
            page.wait_for_load_state("networkidle")

        def no_overflow():
            assert page.evaluate("document.documentElement.scrollWidth === document.documentElement.clientWidth")

        def response_for(path, method):
            return lambda response: urlsplit(response.url).path.endswith("/v1" + path) and response.request.method == method

        def check_response(response, status):
            assert response.status == status, f"{response.request.method} {urlsplit(response.url).path}: HTTP {response.status}"
            return response.json()

        api("GET", "/admin/workspaces", status=401)
        open_page("projects")
        expect(action("登入管理台", "heading")).to_be_visible()
        page.get_by_text("使用管理權杖或緊急登入", exact=True).click()
        page.locator("input[name=token]").fill("invalid-synthetic-login")
        with page.expect_response(response_for("/admin/session", "POST")) as bad_login:
            action("以管理權杖登入").press("Enter")
        assert bad_login.value.status == 401
        expect(page.get_by_role("alert")).to_be_visible()
        if ldap_account:
            submit_login(page, ldap_account)
        else:
            try:
                page.locator("input[name=token]").fill(admin_token)
            except PlaywrightError:
                raise RuntimeError("Unable to enter the isolated management credential") from None
            with page.expect_response(response_for("/admin/session", "POST")) as login:
                action("以管理權杖登入").press("Enter")
            check_response(login.value, 200)
        expect(action("新增 Workspace")).to_be_visible()
        cookie = next(item for item in context.cookies() if item["name"] == "gateway_admin_session")
        assert cookie["httpOnly"] and cookie["sameSite"] == "Strict" and cookie["path"].endswith("/v1/admin")
        session = api("GET", "/admin/session")
        assert any(row["role"] == "superadmin" and row["scope"] == {} for row in session["assignments"])

        action("新增 Workspace").press("Enter")
        form = page.get_by_role("form", name="Workspace 基本資料")
        form.get_by_label("Workspace ID").fill(workspace)
        form.get_by_label("名稱").fill("管理台部署驗證工作區")
        form.get_by_role("button", name="建立 Workspace").press("Enter")
        action("新增 Project").press("Enter")
        form = page.get_by_role("form", name="Project 基本資料")
        form.get_by_label("Slug").fill(slug)
        form.get_by_label("名稱").fill("管理台部署驗證專案")
        form.get_by_role("button", name="查看建立摘要").press("Enter")
        form = page.get_by_role("form", name="建立摘要")
        with page.expect_response(response_for(f"/admin/workspaces/{workspace}/projects", "POST")) as created:
            form.get_by_role("button", name="建立 Project").press("Enter")
        result = check_response(created.value, 201)
        assert result["workspace_id"] == workspace and result["slug"] == slug
        project = result["id"]
        scope = f"/admin/workspaces/{workspace}/projects/{project}"
        expect(action("專案的 API Key", "link")).to_be_visible()
        api("POST", "/admin/workspaces", {"id": sibling, "name": "同名專案所在的工作區"}, status=201)
        peer = api("POST", f"/admin/workspaces/{sibling}/projects", {"slug": slug, "name": "同名專案"}, status=201)["id"]
        assert peer != project

        action("專案的 API Key", "link").press("Enter")
        page.set_viewport_size({"width": 390, "height": 844})
        issue = action("核發 Key")
        expect(issue).to_be_enabled()
        issue.press("Enter")
        key_form = page.get_by_role("form", name="核發 API Key")
        name = key_form.locator("[name=name]")
        expect(key_form.get_by_role("heading", name="核發 API Key")).to_be_focused()
        page.keyboard.press("Tab")
        expect(name).to_be_focused()
        name.fill("管理台驗證 Key")
        page.keyboard.press("Tab")
        environment = key_form.get_by_label("環境")
        expect(environment).to_be_focused()
        page.keyboard.press("Space")
        page.keyboard.press("ArrowUp")
        page.keyboard.press("Enter")
        expect(environment).to_have_value("non_prod")
        for label, value in [("負責人 ID", "smoke-owner"), ("所屬團隊", "smoke-team"), ("用途說明", "驗證專案範圍")]:
            page.keyboard.press("Tab")
            control = key_form.get_by_label(label)
            expect(control).to_be_focused()
            control.fill(value)
        key_form.get_by_label("允許存取 管理台部署驗證專案").press("Space")
        no_overflow()
        keys_path = f"/admin/workspaces/{workspace}/api-keys"
        with page.expect_response(response_for(keys_path, "POST")) as issued:
            key_form.get_by_role("button", name="核發", exact=True).press("Enter")
        payload = check_response(issued.value, 201)
        assert payload["key"]["workspaceId"] == workspace
        assert [g["projectId"] for g in payload["key"]["grants"]] == [project]
        expect(action("已核發 API Key", "heading")).to_be_focused()
        if page.locator(".admin-token-value").text_content() != payload["token"]:
            raise AssertionError("The one-time key differs from the Gateway response")
        page.keyboard.press("Tab")
        expect(action("複製憑證")).to_be_focused()
        page.keyboard.press("Tab")
        expect(action("關閉憑證")).to_be_focused()
        page.keyboard.press("Enter")
        expect(issue).to_be_focused()
        expect(page.locator(".admin-token-value")).to_have_count(0)
        assert not api("GET", f"/admin/workspaces/{sibling}/api-keys")["items"]
        with browser.new_context() as consumer:
            api("GET", "/admin/workspaces", status=403, client=consumer.request, credential=payload["token"])
        if screenshots:
            page.screenshot(path=screenshots / "project-keys-390.png", full_page=True)

        # The menu can be opened, traversed, and dismissed with the keyboard.
        page.reload(wait_until="networkidle")
        account = page.get_by_label(f"工作環境與帳戶 · {workspace}")
        account.press("Enter")
        workspace_control = page.get_by_label("目前 Workspace")
        expect(workspace_control).to_have_value(workspace)
        page.keyboard.press("Tab")
        expect(workspace_control).to_be_focused()
        page.keyboard.press("Escape")
        expect(account).to_be_focused()
        expect(workspace_control).to_be_hidden()

        nav = action("導覽")
        nav.press("Enter")
        expect(nav).to_have_attribute("aria-expanded", "true")
        action("事件訂閱", "link").press("Enter")
        expect(nav).to_have_attribute("aria-expanded", "false")
        no_overflow()
        subscription = f"subscription-{suffix}"
        page.get_by_label("訂閱 ID").fill(subscription)
        page.get_by_label("Webhook URL").fill("https://example.invalid/events")
        page.get_by_label("Project ID").fill(project)
        page.get_by_role("checkbox", name="key.revoked", exact=True).press("Space")
        save = action("儲存訂閱")
        save.press("Enter")
        expect(page.get_by_label("Workspace ID")).to_be_focused()
        page.get_by_label("Workspace ID").fill(workspace)
        path = f"/admin/event-subscriptions/{subscription}"
        with page.expect_response(response_for(path, "PUT")) as subscribed:
            save.press("Enter")
        receipt = check_response(subscribed.value, 200)
        assert (receipt["workspace_id"], receipt["project_id"]) == (workspace, project)
        expect(action("簽章金鑰", "heading")).to_be_focused()
        action("關閉憑證").press("Enter")
        expect(save).to_be_focused()
        action("查看投遞紀錄", "link").press("Enter")
        expect(action("投遞紀錄", "heading")).to_be_focused()
        expect(action("目前沒有投遞紀錄", "heading")).to_be_visible()
        no_overflow()

        with model_catalog(model) as endpoint:
            api("PUT", f"/admin/providers/{provider}", {
                "kind": "openai_compatible", "name": "驗證供應商", "endpoint": endpoint,
                "enabled": True, "expected_version": 0, "credential": uuid4().hex,
            })
            synced = api("POST", f"/admin/providers/{provider}/sync")
            assert synced["sync_status"] == "succeeded"
        gateway_model = api("PUT", f"/admin/providers/{provider}/models/{model}", {"enabled": True, "routes": ["gateway"]})
        direct_model = "summary-direct"
        api("PUT", f"/admin/providers/{provider}/models/{direct_model}", {"enabled": True, "routes": ["node_direct"]})
        api("PUT", f"/admin/workspaces/{workspace}/provider-grants/{provider}", {"enabled": True})
        company_settings = {
            "name": "管理台驗證摘要 Agent", "enabled": True, "capability": "summarize",
            "provider_id": provider, "model_id": model, "model_route": "gateway", "model_requests": 2,
            "harness": "", "tools": [], "skills": [], "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
        }
        api("POST", "/admin/company-agents", {"id": agent, **company_settings}, status=201)
        policy = {
            "capabilities": ["summarize"], "tools": [], "resource_pools": [project],
            "model_ids": [model], "max_concurrency": 1, "model_request_budget": 10,
        }
        api("PUT", scope + "/policy", {"expected_version": 1, "policy": policy, "limits": policy})
        assignment = api("PUT", scope + f"/agents/{agent}", {"allow_project_customization": False})
        assert (assignment["provider_id"], assignment["model_id"]) == (provider, model)
        api("PUT", f"/admin/workspaces/{sibling}/projects/{peer}/agents/{agent}",
            {"allow_project_customization": False}, status=403)

        open_page(f"projects/{project}/agents?workspace_id={workspace}&agent_id={agent}")
        expect(page.get_by_role("rowheader", name=company_settings["name"])).to_be_visible()
        page.get_by_text("檢視設定", exact=True).press("Enter")
        no_overflow()
        preview = api("POST", scope + f"/agents/{agent}/agent-resources/preview",
                      {"agent_revision": assignment["agent"]["revision"], "assignment_revision": assignment["revision"]})
        assert not preview["blockers"], [item["code"] for item in preview["blockers"]]
        assert preview["policy_resolution"]["resolution"]["manifest_version"] == 2
        page.get_by_text("生效順序預覽", exact=True).press("Enter")
        action("讀取生效順序").press("Enter")
        expect(page.get_by_text("Manifest v2", exact=True)).to_be_visible()

        if ldap_account:
            publication = scope + "/publication"
            settings = publication_settings(agent, assignment)
            release = api("POST", publication + "/drafts", {
                "base_revision": 0, "change_reason_code": "smoke_release", "settings": settings,
            }, status=201)
            draft_path = publication + "/drafts/" + release["draft_id"]
            expected = {"expected_draft_version": release["draft_version"]}
            preflight = api("POST", draft_path + "/preflight", expected)
            assert not preflight["blocked"], [check["reason_code"] for check in preflight.get("target_checks", [])]
            if preflight["approval_required"]:
                with browser.new_context() as reviewer:
                    review = reviewer.new_page()
                    review.goto(base + "/#scope")
                    submit_login(review, ldap_reviewer)
                    expect(review.get_by_role("button", name="Rudy", exact=True)).to_be_visible()
                    api("POST", draft_path + "/approve", expected, client=reviewer.request)
            api("POST", draft_path + "/publish", expected)
            task_id = delegate(browser, base, agent, payload, suffix, "合成資料")
            if fixture_id:
                node = f"worker-{suffix}"
                node_path = f"/nodes/{node}"
                node_token = api("POST", "/admin/nodes", {
                    "id": node, "name": "合成資源載入 Worker", "kind": "worker", "mode": "managed",
                    "model_route": "gateway", "capacity": 1, "pool_id": project,
                    "projects": [{"workspace_id": workspace, "project_id": project}],
                }, status=201)["token"]
                with browser.new_context() as worker:
                    api("POST", node_path + "/register", {
                        "kind": "worker", "model_route": "gateway", "capabilities": ["summarize"], "ready_model_ids": [model],
                        "agent_resource_capabilities": {
                            "manifest_versions": [2], "content_formats": ["text/plain"],
                            "max_resolved_text_bytes": 131072, "runtime_capabilities": ["layered_load"],
                        },
                    }, client=worker.request, credential=node_token)
                    assignment_received = api("POST", node_path + "/claim", {
                        "task_id": task_id, "request_id": "smoke-claim",
                    }, client=worker.request, credential=node_token)["assignment"]
                    manifest = assignment_received["agent_resources"]
                    assert manifest["manifest_version"] == 2
                    attempt = assignment_received["attempt_id"]
                    api("POST", f"{node_path}/attempts/{attempt}/agent-resources/loaded", {
                        "lease_version": assignment_received["lease_version"], "event_id": "smoke-loaded", "status": "loaded",
                        "manifest_sha256": manifest["manifest_sha256"], "policy_snapshot_digest": manifest["policy_snapshot_digest"],
                    }, client=worker.request, credential=node_token)
            task_path = f"{task_id}/agent-configuration?workspace_id={workspace}&project_id={project}"
            open_page(f"tasks/{task_path}")
            comparison = page.get_by_role("table", name="目前配置與任務快照", exact=True)
            binding = comparison.get_by_role("row").filter(has_text="Provider／Model")
            expect(binding.get_by_text(f"{provider}／{model}", exact=True)).to_have_count(2)
            if fixture_id:
                expect(page.get_by_role("table", name="政策執行紀錄").get_by_text("宿主回報已載入")).to_be_visible()
            no_overflow()
            if screenshots:
                page.screenshot(path=screenshots / "task-comparison-390.png", full_page=True)

            if fixture_id:
                api("PUT", f"/admin/providers/{provider}/models/{model}/prices", {
                    "version": 1, "model_version": gateway_model["version"], "model_route": "gateway",
                    "effective_at": "2026-01-01T00:00:00Z", "currency": "TWD", "input_micros_per_token": "1",
                    "output_micros_per_token": "2", "input_token_limit": 4096, "output_token_limit": 256,
                    "output_limit_field": "max_completion_tokens",
                })
                evaluation = publication + f"/agents/{agent}/evaluation"
                api("PUT", evaluation + "/suite", {"expected_suite_revision": 0, "cases": [
                    {"case_id": "sample", "title": "摘要案例", "input_kind": "synthetic",
                     "input": {"messages": [{"role": "user", "content": "合成資料"}]},
                     "match": "contains", "expected": "摘要"},
                ]})
                candidate = api("POST", publication + "/drafts", {
                    "base_revision": 1, "change_reason_code": "smoke_evaluation", "settings": settings,
                }, status=201)
                open_page(f"projects/{project}/evaluation?workspace_id={workspace}&agent_id={agent}"
                          f"&target_type=agent&target_id={agent}")
                expect(page.get_by_text("已儲存測試集第 1 版", exact=False)).to_be_visible()
                with page.expect_response(response_for(evaluation + "/quotes", "POST")) as quote:
                    action("預估試跑費用").press("Enter")
                estimate = check_response(quote.value, 200)
                assert estimate["workbench_target"] == {"id": agent, "type": "agent"}
                assert estimate["candidate"]["draft_id"] == candidate["draft_id"]
                assert estimate["baseline"]["provider_id"] == estimate["candidate"]["provider_id"] == provider
                expect(action("確認試跑規格與費用", "heading")).to_be_focused()
                expect(page.get_by_text(f"{provider}／{model}", exact=False)).to_have_count(2)
                no_overflow()

            open_page("company-agents?create=1")
            page.get_by_role("textbox", name="Agent ID", exact=True).fill(f"draft-{suffix}")
            page.get_by_role("textbox", name="名稱", exact=True).fill("含供應商與模型的驗證草稿")
            page.get_by_role("textbox", name="能力", exact=True).fill("summarize")
            page.get_by_label("變更原因代碼").fill("smoke_test")
            page.get_by_label("Provider ID").fill(provider)
            page.get_by_label("模型 ID").fill(direct_model)
            page.get_by_label("模型路由").press("Space")
            page.keyboard.press("ArrowDown")
            page.keyboard.press("Enter")
            expect(page.get_by_label("模型路由")).to_have_value("node_direct")
            page.get_by_label("每件任務模型請求上限").fill("2")
            page.get_by_label("計價方式").press("Space")
            page.keyboard.press("ArrowDown")
            page.keyboard.press("Enter")
            page.get_by_label("幣別").fill("TWD")
            page.get_by_label("金額").fill("2.50")
            with page.expect_response(response_for(f"/admin/company-agents/draft-{suffix}/drafts", "POST")) as draft:
                action("儲存草稿").press("Enter")
            saved = check_response(draft.value, 201)["settings"]
            assert (saved["provider_id"], saved["model_id"], saved["model_requests"]) == (provider, direct_model, 2)
            assert saved["pricing"] == {"kind": "fixed", "currency": "TWD", "amount_minor": 250}
            no_overflow()

        if ldap_account:
            resource = api("POST", "/admin/agent-resources", {
                "kind": "skill", "change_reason_code": "smoke_policy", "idempotency_key": suffix,
                "settings": {"slug": f"smoke-{suffix}", "name": "摘要驗證指示", "description": "驗證政策例外",
                             "content_format": "text/plain", "text_body": "使用合成資料。", "required_tools": []},
            }, status=201)
            resource_id = resource["resource"]["resource_id"]
            resource_path = f"/admin/agent-resources/{resource_id}"
            api("POST", resource_path + "/publish", {
                "expected_draft_version": resource["draft"]["draft_version"], "idempotency_key": suffix,
            })
            open_page(f"agent-resources?resource_id={resource_id}&policy=1")
            labels = [(workspace, "管理台部署驗證專案"), (sibling, "同名專案")]
            for (ws, name), state in zip(labels, ("optional", "required"), strict=True):
                page.get_by_role("combobox", name=f"開放方式 · {ws}／{name}", exact=True).select_option(state)
            page.get_by_label("變更原因代碼").fill("smoke_override")
            with page.expect_response(response_for(resource_path + "/policy/draft", "PUT")) as policy_write:
                action("儲存政策草稿").press("Enter")
            overrides = check_response(policy_write.value, 200)["settings"]["project_overrides"]
            assert {(row["workspace_id"], row["project_id"], row["rule"]["state"]) for row in overrides} == {
                (workspace, project, "optional"), (sibling, peer, "required"),
            }

            action("緊急停用").press("Enter")
            dialog = page.get_by_role("dialog")
            dialog.get_by_role("combobox", name="封鎖範圍", exact=True).select_option("projects")
            for ws, pid in [(workspace, project), (sibling, peer)]:
                dialog.get_by_label("加入 Project").select_option(f"{ws}/{pid}")
                dialog.get_by_role("button", name="加入", exact=True).press("Enter")
            dialog.get_by_label("停用原因代碼").fill("smoke_disable")
            with page.expect_response(response_for(resource_path + "/policy/emergency-disable", "POST")) as disable:
                dialog.get_by_role("button", name="確認緊急停用").press("Enter")
            disabled_scope = check_response(disable.value, 202)["scope"]
            assert disabled_scope["kind"] == "projects"
            assert {(row["workspace_id"], row["project_id"]) for row in disabled_scope["projects"]} == {
                (workspace, project), (sibling, peer),
            }
            expect(dialog).to_be_hidden()
            no_overflow()

        # 封存其中一個專案後，共用譜系仍保有另一個專案的授權。
        second = api("POST", f"/admin/workspaces/{workspace}/projects", {"name": "封存驗證"}, status=201)["id"]
        lineage = payload["key"]["lineageId"]
        current = api("GET", keys_path)
        grant = payload["key"]["grants"][0]
        api("PATCH", f"{keys_path}/{lineage}", {"revision": current["revision"],
            "grants": [grant, {**grant, "projectId": second}]})
        open_page(f"projects/{second}?workspace_id={workspace}")
        action("封存 Project").press("Enter")
        archive = page.get_by_role("dialog")
        expect(archive).to_contain_text("共用 Key 在其他專案的授權不受影響")
        archive.get_by_label("變更原因").fill("驗證封存範圍")
        archive.get_by_role("button", name="繼續封存").press("Enter")
        archive.get_by_role("button", name="確認封存").press("Enter")
        expect(page.get_by_text("此 Project 已封存，僅供查閱。")).to_be_visible()
        saved = api("GET", f"{keys_path}/{lineage}")
        assert saved["status"] == "active" and [g["projectId"] for g in saved["grants"] if g["enabled"]] == [project]

        open_page("audit")
        expect(action("稽核紀錄", "heading")).to_be_visible()
        events = api("GET", f"/admin/audit/events?workspace_id={workspace}&project_id={project}")
        assert events["events"]
        assert "error" not in events
        page.get_by_label("Workspace 與帳戶", exact=True).press("Enter")
        action("登出").press("Enter")
        expect(action("登入管理台", "heading")).to_be_visible()
        assert all(item["name"] != "gateway_admin_session" for item in context.cookies())
        assert all("/v1/admin/" in request.url and not request.header_value("authorization") for request in requests)
        assert not failed_reads, f"Gateway browser reads failed: {failed_reads}"
        assert not browser_errors, "Browser raised a JavaScript error"
        print("Gateway UI smoke passed (390px and keyboard included)")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:4174", help="Built console served by the local Gateway")
    parser.add_argument("--token-file", type=Path, help="Read the isolated management credential from a local file")
    parser.add_argument("--ldap-account", help="Synthetic username in the isolated LDAP fixture")
    parser.add_argument("--ldap-reviewer", default="reviewer", help="Second synthetic account for release review")
    parser.add_argument("--fixture-id", help="Run ID shared with the isolated Gateway host approval fixture")
    parser.add_argument("--browser-channel", help="Use an installed browser channel such as chrome")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    token = args.token_file.read_text().strip() if args.token_file else os.environ.get("GATEWAY_BOOTSTRAP_TOKEN")
    if not token and not args.ldap_account:
        parser.error("Set GATEWAY_BOOTSTRAP_TOKEN, supply --token-file, or use the synthetic LDAP fixture")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright:
        with playwright.chromium.launch(headless=True, channel=args.browser_channel) as browser:
            run(browser, args.url.rstrip("/"), token, args.screenshots, args.ldap_account, args.ldap_reviewer, args.fixture_id)


if __name__ == "__main__":
    main()
