"""Exercise the first mount of a published Project Skill with a synthetic OIDC session."""

import argparse
import json
import os
import secrets
import subprocess
import threading
import time
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
from functools import partial
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import button, call, sign_in
from enterprise_oidc_fixture import local_gateway, register_group

UI = Path(__file__).resolve().parents[1]
EXAMPLES = UI.parent / "examples/customer-assistant"


def example(name):
    return json.loads((EXAMPLES / name).read_text())


class Provider(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, payload):
        body = json.dumps(payload).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path != "/v1/models":
            return self.send_error(404)
        self.reply({"data": [{"id": "assistant"}]})

    def do_POST(self):
        if self.path != "/v1/chat/completions":
            return self.send_error(404)
        request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        system, user = request["messages"]
        if request.get("tools") or (EXAMPLES / "policyholder-skill.txt").read_text().splitlines()[0] not in user["content"]:
            return self.send_error(400)
        platform = "platform_required:" in system["content"]
        if platform and "standard_resources" not in user["content"]:
            return self.send_error(400)
        answer = {"scope": "out" if platform else "in",
                  "reply_text": "這個問題需要轉接真人客服。" if platform else "請到文件匣查看保單文件。",
                  "links": [] if platform else [{"feature_id": "policy-documents", "params_from": "none"}], "cards": [], "handoff": "chatweb" if platform else "none"}
        self.reply({"model": "assistant", "choices": [{"message": {"role": "assistant", "content": json.dumps(answer, ensure_ascii=False, separators=(",", ":"))},
                                                       "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": 20, "completion_tokens": 10}})


def until(read, predicate):
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        result = read()
        if predicate(result):
            return result
        time.sleep(0.2)
    raise AssertionError("Timed out waiting for synthetic Worker or run")


def configure(admin, review, scope, node, pool, provider_url, agent, policy):
    ws = "/admin/workspaces/" + scope["workspace_id"]
    project = ws + "/projects/" + scope["project_id"]
    provider = "/admin/providers/" + agent["provider_id"]
    admin("POST", "/admin/workspaces", {"id": scope["workspace_id"], "name": "客服驗收"}, status=201)
    admin("PUT", provider, {"kind": "openai_compatible", "name": "離線驗收模型", "enabled": True, "expected_version": 0,
                            "endpoint": provider_url, "credential": secrets.token_urlsafe(24)})
    admin("POST", provider + "/sync", {})
    admin("PUT", ws + "/provider-grants/" + agent["provider_id"], {"enabled": True})
    admin("POST", "/admin/company-agents", agent, status=201)
    limits = {"capabilities": [agent["capability"]], "resource_pools": [pool], "model_ids": [agent["model_id"]],
              "tools": [], "max_concurrency": 1, "model_request_budget": 32}
    admin("POST", ws + "/projects", {"id": scope["project_id"], "name": "客服測試", "limits": limits, "policy": limits}, status=201)
    prices = provider + "/models/" + agent["model_id"]
    version = admin("PUT", prices, {"enabled": True})["version"]
    admin("PUT", prices + "/prices", {"model_version": version, "model_route": "gateway", "version": 1,
          "effective_at": (datetime.now(timezone.utc) - timedelta(hours=1)).isoformat(), "currency": "TWD",
          "input_micros_per_token": "10", "output_micros_per_token": "30", "input_token_limit": 8192,
          "output_token_limit": 180, "output_limit_field": "max_completion_tokens"})
    admin("PUT", project + "/cost-budgets/TWD", {"expected_version": 0, "period": "day", "mode": "hard", "warning_micros": "1000000", "limit_micros": "2000000"})
    library = "/admin/agent-resources"
    harness = resource(admin, library, "harness", "guardrail-" + node, "platform-harness.txt")
    path = library + "/" + harness["resource_id"]
    admin("POST", path + "/publish", {"expected_draft_version": harness["draft_version"], "idempotency_key": "publish-harness"})
    path += "/policy"
    draft = admin("PUT", path + "/draft", policy)
    pre = admin("POST", path + "/draft/preflight", {"expected_draft_version": draft["draft_version"]})
    assert not pre["blockers"]
    binding = {"expected_draft_version": draft["draft_version"], "preflight_id": pre["preflight_id"], "preflight_digest": pre["preflight_digest"]}
    review("POST", path + "/draft/approve", {**binding, "reason": "fixture-review"})
    admin("POST", path + "/publish", {**binding, "idempotency_key": "publish-policy"})
    admin("PUT", project + "/agents/" + agent["id"], example("assignment.json"))
    token = admin("POST", "/admin/nodes", {"id": node, "name": node, "kind": "worker", "mode": "managed",
                  "model_route": "gateway", "capacity": 1, "pool_id": pool, "projects": [scope]}, status=201)["token"]
    return project, harness["resource_id"], token


def resource(admin, collection, kind, slug, filename):
    return admin("POST", collection, {"kind": kind, "change_reason_code": "mount-fixture", "idempotency_key": slug,
                 "settings": {"slug": slug, "name": slug, "description": "", "content_format": "text/plain",
                              "text_body": (EXAMPLES / filename).read_text(), "required_tools": []}}, status=201)["draft"]


def publish_skill(admin, project, agent, node):
    collection = project + "/agent-resources"
    draft = resource(admin, collection, "skill", "support-domain", "policyholder-skill.txt")
    path = collection + "/" + draft["resource_id"]
    sandbox = path + "/sandbox"
    until(lambda: admin("GET", sandbox + "/options"), lambda opts: any(
        w["id"] == node and not w.get("reason_code") for ws in opts["workspaces"] for w in ws["workers"]))
    case = "find-policy-documents"
    admin("PUT", sandbox + "/evidence", {"expected_plan_version": 0, "settings": {
        "draft_version": draft["draft_version"], "worker_id": node, "provider_id": agent["provider_id"], "model_id": agent["model_id"],
        "cost_cap_micros": "1000000", "model_requests_per_case": 1, "input_kind": "synthetic",
        "cases": [{"case_id": case, "title": "查找保單文件", "input": {"text": "我可以在哪裡查看文件？", "feature_candidates": ["policy-documents"]},
                   "assertions": [{"kind": "output_contains", "expected": "文件匣"}]}]}})
    quote = admin("POST", sandbox + "/evidence/runs", {"expected_plan_version": 1, "expected_draft_version": draft["draft_version"],
                  "case_ids": [case], "idempotency_key": "initial-project"}, status=201)
    run = sandbox + "/runs/" + quote["run_id"]
    admin("POST", run + "/start", status=202)
    result = until(lambda: admin("GET", run), lambda r: r.get("finished_at"))
    assert result["evidence"] == "passed", result.get("reason_code")
    pre = admin("POST", path + "/draft/preflight", {"expected_draft_version": draft["draft_version"]})
    assert not pre["blockers"]
    admin("POST", path + "/publish", {"expected_draft_version": draft["draft_version"], "preflight_id": pre["preflight_id"],
                                      "idempotency_key": "publish-skill"})
    return draft["resource_id"]


def mount(page, agent, skill, assignment, status):
    button(page, f"編輯 {agent} 的專案自訂").click()
    page.get_by_text("自訂 Harness 引用與文字 Skill", exact=True).click()
    page.get_by_label("Project Skill資源", exact=True).select_option(skill)
    page.get_by_label("Project Skill版本", exact=True).select_option(label="support-domain · 版本 1")
    button(page, "加入 Project Skill版本").click()
    with page.expect_response(lambda r: r.url.endswith(assignment) and r.request.method == "PATCH") as response:
        button(page, "儲存專案自訂").click()
    assert response.value.status == status, response.value.status


def verify(page, base, scope, agent, skill, policy_id, cases):
    route = f"#projects/{scope['project_id']}/agents?workspace_id={scope['workspace_id']}"
    assignment = f"/admin/workspaces/{scope['workspace_id']}/projects/{scope['project_id']}/agents/{agent}"
    forbidden_requests = []
    page.on("request", lambda req: forbidden_requests.append(req.url) if req.url.endswith("/release-governance") else None)
    sign_in(page, base, "project", route)
    mount(page, agent, skill, assignment, 409)
    notice = page.get_by_text("平台政策", exact=False).filter(has_text="待處理案例")
    expect(notice).to_contain_text(policy_id)
    for case in cases:
        expect(notice).to_contain_text(case)
    page.get_by_role("link", name=f"查看 {skill} v1 的試跑證據").click()
    table = page.get_by_role("table", name=f"平台驗收案例 · {policy_id}")
    expect(table.locator("input:checked")).to_have_count(6)
    button(page, "預檢選取的平台案例").click()
    button(page, "確認費用並開始試跑").click()
    expect(page.get_by_text("試跑完成", exact=True).first).to_be_visible(timeout=30000)
    expect(page.get_by_text("通過", exact=True)).to_have_count(6)
    page.goto(base + route)
    mount(page, agent, skill, assignment, 200)
    saved = call(page.context, base, "GET", assignment)
    assert saved["customization"]["agent_resources"]["project_skill_refs"] == [{"resource_id": skill, "revision": 1}]
    assert not forbidden_requests, "Project manager requested platform governance settings"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", required=True, type=Path)
    parser.add_argument("--worker-bin", required=True, type=Path)
    parser.add_argument("--browser-channel")
    args = parser.parse_args()
    suffix = secrets.token_hex(4)
    scope = {"workspace_id": "support-" + suffix, "project_id": "policyholder-" + suffix}
    node, pool = "sandbox-" + suffix, "support-" + suffix
    agent = example("company-agent.json")
    agent["id"] += "-" + suffix
    agent["provider_id"] += "-" + suffix
    policy = example("platform-policy-draft.json")
    override = policy["settings"]["project_overrides"][0]
    policy["settings"]["project_overrides"] = [{**override, **scope}]
    hosts = [{**scope, "node_id": node, "model_route": "gateway",
              "runtime_capabilities": ["layered_load", "gateway_tools_only", "egress_isolation"]}]
    os.environ["GATEWAY_EVENT_ALLOW_HTTP_LOOPBACK"] = "true"
    with ExitStack() as stack:
        provider = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), Provider))
        threading.Thread(target=provider.serve_forever, daemon=True).start()
        stack.callback(provider.shutdown)
        base, bootstrap = stack.enter_context(local_gateway(args.gateway_bin.resolve(), UI / "admin/dist",
            os.environ["GATEWAY_DATABASE_URL"], extra_admin={"agent_resource_policy_host_approvals": hosts}))
        browser = stack.enter_context(stack.enter_context(sync_playwright()).chromium.launch(channel=args.browser_channel))
        admin, review, manager = [browser.new_page() for _ in range(3)]
        sign_in(admin, base, "platform", "#projects?all=1")
        sign_in(review, base, "reviewer", "#projects?all=1")
        api = partial(call, admin.context, base)
        project, policy_id, token = configure(api, partial(call, review.context, base), scope, node, pool,
            f"http://127.0.0.1:{provider.server_port}/v1", agent, policy)
        register_group(base, bootstrap, "project", "workspace admin", {"workspace_id": scope["workspace_id"]})
        worker = stack.enter_context(subprocess.Popen([str(args.worker_bin.resolve()), "-gateway", base.rstrip("/"), "-node", node],
                                    env={**os.environ, "CORGI_SANDBOX_NODE_TOKEN": token}))
        stack.callback(worker.terminate)
        skill = publish_skill(api, project, agent, node)
        cases = [c["case_id"] for c in policy["settings"]["platform_cases"]]
        assert len(set(cases)) == 6
        verify(manager, base, scope, agent["id"], skill, policy_id, cases)
        print(f"Chromium {browser.version}：六題平台案例通過，Project Skill 已重新掛載。")


if __name__ == "__main__":
    main()
