"""Check Agent bindings and customization against scoped Gateway APIs."""

import argparse
import os
from pathlib import Path
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright


def run(browser, base, credential, screenshots):
    suffix = uuid4().hex[:10]
    workspace, other = f"agents-{suffix}", f"review-{suffix}"
    project, provider, model, agent = "summary", workspace, "summary-v1", workspace
    workspace_path = f"/admin/workspaces/{workspace}"
    target = f"{workspace_path}/projects/{project}/agents/{agent}"
    with browser.new_context(viewport={"width": 390, "height": 844}) as context:
        def api(method, path, body=None, status=200):
            response = context.request.fetch(base + "/v1" + path, method=method, data=body)
            assert response.status == status, f"{method} {path}: HTTP {response.status}, expected {status}"
            return response.json() if status != 204 else None

        api("POST", "/admin/session", {"admin_token": credential})
        for ws in (workspace, other):
            api("POST", "/admin/workspaces", {"id": ws, "name": ws}, 201)
            api("POST", f"/admin/workspaces/{ws}/projects", {"id": project, "name": project}, 201)
        api("PUT", f"/admin/providers/{provider}", {
            "kind": "openai_compatible", "name": "合成 Provider", "endpoint": "https://example.invalid/v1",
            "enabled": True, "expected_version": 0,
        })
        api("PUT", f"/admin/providers/{provider}/models/{model}", {"enabled": True, "routes": ["node_direct"]})
        api("PUT", workspace_path + f"/provider-grants/{provider}", {"enabled": True})
        api("POST", "/admin/company-agents", {
            "id": agent, "name": "摘要與待辦事項檢查", "enabled": True, "capability": "summarize",
            "provider_id": provider, "model_id": model, "model_route": "node_direct", "model_requests": 1,
            "tools": [], "harness": "用條列整理輸入。", "skills": ["outline"],
            "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
        }, 201)
        delegation = {"harness_supplement": False, "select_approved_skills": False, "use_project_skills": False,
                      "write_domain_instructions": True, "write_manual_skills": False}
        api("PUT", target, {"allow_project_customization": True, "agent_resource_delegation": delegation})
        api("PATCH", target, {"domain_instructions": "優先列出未決事項。", "skills": []})
        assigned = api("GET", target)
        assert assigned["customization"] == {"domain_instructions": "優先列出未決事項。", "skills": []}
        assert (assigned["provider_id"], assigned["model_id"]) == (provider, model)

        page = context.new_page()
        page.goto(base + f"/#projects/{project}/agents?workspace_id={workspace}", wait_until="networkidle")
        table = page.get_by_role("table", name="Workspace 已分配的 Agent")
        expect(table.get_by_role("rowheader", name="摘要與待辦事項檢查")).to_be_visible()
        table.get_by_text("檢視設定", exact=True).press("Enter")
        expect(table.get_by_text("優先列出未決事項。", exact=True).first).to_be_visible()
        expect(table.get_by_text("明確選用零個 Skill", exact=True)).to_be_visible()
        assert page.evaluate("document.documentElement.scrollWidth === window.innerWidth")
        if screenshots:
            page.screenshot(path=screenshots / "agent-customization-390.png", full_page=True)

        page.get_by_role("button", name=f"設定 {agent} 的委派").click()
        page.get_by_text("資源分項委派", exact=True).click()
        domain_permission = page.get_by_role("checkbox", name="撰寫領域指示")
        expect(domain_permission).to_be_checked()
        domain_permission.uncheck()
        page.get_by_role("button", name="儲存委派設定").click()
        expect(page.get_by_text("已儲存「摘要與待辦事項檢查」的委派設定。", exact=True)).to_be_visible()
        assigned = api("GET", target)
        assert assigned["allow_project_customization"]
        assert not assigned["agent_resource_delegation"]["write_domain_instructions"]
        assert assigned["customization"] == {"domain_instructions": "", "skills": []}

        page.get_by_role("button", name=f"編輯 {agent} 的專案自訂").click()
        expect(page.get_by_role("textbox", name="領域指示")).to_have_count(0)
        page.get_by_role("button", name="儲存專案自訂").click()
        expect(page.get_by_text("已儲存「摘要與待辦事項檢查」的專案自訂。", exact=True)).to_be_visible()

        page.goto(base + f"/#projects/{project}/agents?workspace_id={other}", wait_until="networkidle")
        expect(page.get_by_role("heading", name="這個 Workspace 尚未分配 Agent")).to_be_visible()
        api("PUT", target, {"allow_project_customization": False,
                            "agent_resource_delegation": dict(delegation, write_domain_instructions=False)})
        assert api("GET", target)["customization"] == {"domain_instructions": "", "skills": None}
        api("DELETE", target, status=204)
        api("GET", target, status=404)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:4174")
    parser.add_argument("--token-file", type=Path)
    parser.add_argument("--browser-channel")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    credential = args.token_file.read_text().strip() if args.token_file else os.environ.get("GATEWAY_BOOTSTRAP_TOKEN")
    if not credential:
        parser.error("Set GATEWAY_BOOTSTRAP_TOKEN or supply --token-file for the isolated service")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright, playwright.chromium.launch(headless=True, channel=args.browser_channel) as browser:
        run(browser, args.url.rstrip("/"), credential, args.screenshots)
    print("Company Agent scope and customization passed")


if __name__ == "__main__":
    main()
