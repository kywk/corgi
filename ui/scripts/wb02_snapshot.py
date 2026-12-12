"""Verify WB-02 against the built admin, local LDAP, real Gateway and PostgreSQL."""

import argparse
import json
import os
from datetime import datetime
from functools import partial
from pathlib import Path
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import (
    CAPABILITY, MODEL, PROVIDER, TOOL, button, call, create_projects, link, preflight, press, publish, publish_target, save_draft, sign_in, textbox,
)
from enterprise_ldap_fixture import local_gateway
from gateway_fixture import delegate
from workbench_acceptance import capture, heading


NAME = "WB-02 企業文件摘要與跨部門營運品質驗收工作台"
SKILLS = ["notes.format", "notes.review"]
DOMAIN = "WB-02 合成領域指示"
HARNESS = "WB-02 合成平台指示"
COMPARE = "比對目前配置與任務快照"


def publish_draft(page, reviewer, base, target, draft_id):
    preflight(page)
    path = f"{target}/drafts/{draft_id}"
    draft = call(page.context, base, "GET", path)
    proof = draft["preflight"]
    assert not proof["blocked"]
    version = {"expected_draft_version": draft["draft_version"]}
    if proof["approval_required"]:
        if not reviewer.url.startswith(base):
            sign_in(reviewer, base, "reviewer", "#scope")
        call(page.context, base, "POST", path + "/approve", version, status=403)
        call(reviewer.context, base, "POST", path + "/approve", version)
        page.reload(wait_until="networkidle")
    publish(page)
    revision = call(page.context, base, "GET", path)["published_revision"]
    return call(reviewer.context if proof["approval_required"] else page.context, base, "GET", f"{target}/revisions/{revision}")


def publish_settings(page, reviewer, base, path, settings, base_revision=0):
    draft = call(page.context, base, "POST", path + "/drafts", {
        "base_revision": base_revision, "change_reason_code": "wb02_fixture", "settings": settings,
    }, status=201)
    action = f"{path}/drafts/{draft['draft_id']}"
    expected = {"expected_draft_version": draft["draft_version"]}
    proof = call(page.context, base, "POST", action + "/preflight", expected)
    assert not proof["blocked"]
    if proof["approval_required"]:
        call(reviewer.context, base, "POST", action + "/approve", expected)
    return call(page.context, base, "POST", action + "/publish", expected)


def first_company_draft(platform, reviewer, base, agent, evidence):
    target = f"/admin/company-agents/{agent}"
    platform.goto(base + "#company-agents")
    expect(heading(platform, "尚無已發布的公司 Agent")).to_be_visible()
    press(link(platform, "建立 Agent 草稿"))
    for field, value in (("Agent ID", agent), ("名稱", NAME), ("能力", CAPABILITY), ("變更原因代碼", "wb02_initial"),
                         ("工具白名單", TOOL), ("平台 Harness", HARNESS), ("核准 Skill", "\n".join(SKILLS))):
        textbox(platform, field).fill(value)
    platform.get_by_role("combobox", name="模型路由").select_option("gateway")
    textbox(platform, "Provider ID").fill(PROVIDER)
    textbox(platform, "模型 ID").fill(MODEL)
    textbox(platform, "每件任務模型請求上限").fill("2")
    platform.get_by_role("combobox", name="計價方式").select_option("fixed")
    textbox(platform, "幣別").fill("usd")
    expect(textbox(platform, "幣別")).to_have_value("USD")
    textbox(platform, "金額（主要貨幣單位）").fill("12.34")
    draft_id = save_draft(platform)
    draft = call(platform.context, base, "GET", f"{target}/drafts/{draft_id}")
    assert draft["base_revision"] == 0 and draft["state"] == "draft"
    assert draft["settings"]["pricing"] == {"kind": "fixed", "currency": "USD", "amount_minor": 1234}
    call(platform.context, base, "GET", target, status=404)
    platform.reload(wait_until="networkidle")
    expect(platform.get_by_text("USD 12.34", exact=True)).to_be_visible()
    capture(platform, evidence, "new-draft", 1440)
    published = publish_draft(platform, reviewer, base, target, draft_id)
    assert published["revision"] == 1 and published["review"]["actor_id"] != published["published_by"]
    return published


def verify_catalog(page, base, agent, width, evidence):
    page.goto(base + "#company-agents")
    page.reload(wait_until="networkidle")
    search = page.get_by_role("searchbox", name="搜尋目錄 Agent", exact=True)
    search.fill("無相符的 WB-02 Agent")
    press(button(page, "清除條件"))
    expect(search).to_be_focused()
    search.fill("WB-02")
    press(button(page, "生效版本"))
    sort_header = page.get_by_role("columnheader", name="生效版本")
    expect(sort_header).to_have_attribute("aria-sort", "ascending")
    row = link(page, NAME)
    scrollport = page.locator(".agent-workbench-scroll")
    expect(scrollport.locator("tbody > tr")).to_have_count(17)
    scroll = scrollport.evaluate("""element => {
        element.scrollTop = element.scrollHeight;
        return element.scrollTop;
    }""")
    assert scroll > 0, f"Agent list did not scroll at {width}px"
    row.evaluate("element => element.focus({ preventScroll: true })")
    page.keyboard.press("Enter")
    expect(page.locator(".admin-topbar").get_by_role("heading", level=1)).to_be_focused()
    expect(link(page, "查看任務快照")).to_be_visible()
    press(link(page, "查看版本與草稿"))
    expect(heading(page, "發布歷程")).to_be_visible()
    press(link(page, "返回 Agent 設定"))
    press(link(page, "返回公司 Agent 目錄"))
    expect(search).to_have_value("WB-02")
    expect(row).to_have_attribute("aria-current", "true")
    expect(row).to_be_focused()
    expect(sort_header).to_have_attribute("aria-sort", "ascending")
    assert abs(scrollport.evaluate("element => element.scrollTop") - scroll) <= 1
    page.goto(base + f"#company-agents?agent_id={agent}")
    page.reload(wait_until="networkidle")
    expect(link(page, "查看版本與草稿")).to_be_visible()
    capture(page, evidence, "catalog", width)


def source_cell(page, title, label):
    return page.get_by_role("region", name=title, exact=True).locator("dl > div").filter(
        has=page.get_by_text(label, exact=True)).locator("dd")


def update_skills(page, reviewer, base, target, href, skills):
    page.goto(base + href)
    press(link(page, "查看版本與草稿"))
    press(button(page, "建立變更草稿"))
    textbox(page, "變更原因代碼").fill("wb02_skill_selection")
    textbox(page, "領域指示").fill(DOMAIN)
    page.get_by_role("combobox", name="Skill 設定").select_option("select")
    for skill in skills:
        page.get_by_role("checkbox", name=skill).check()
    draft_id = save_draft(page)
    version = publish_draft(page, reviewer, base, target, draft_id)
    page.goto(base + href)
    page.reload(wait_until="networkidle")
    selected = call(page.context, base, "GET", target)
    assert selected["customization"]["skills"] == skills and selected["revision"] == version["revision"]
    return version


def close_delegation(platform, reviewer, base, target, href):
    platform.goto(base + href)
    press(link(platform, "查看版本與草稿"))
    press(button(platform, "建立變更草稿"))
    textbox(platform, "變更原因代碼").fill("wb02_disable_delegation")
    platform.get_by_role("checkbox", name="允許 Project 自訂").uncheck()
    expect(platform.get_by_text("發布這份草稿後，會清除 Workspace 的領域指示和 Skill 覆寫，並恢復沿用公司 Skill。", exact=True)).to_be_visible()
    draft_id = save_draft(platform)
    return publish_draft(platform, reviewer, base, target, draft_id)


def change_price(platform, reviewer, base, agent, evidence):
    platform.goto(base + f"#company-agents/{agent}")
    press(button(platform, "建立變更草稿"))
    textbox(platform, "變更原因代碼").fill("wb02_change_currency")
    amount = textbox(platform, "金額（主要貨幣單位）")
    expect(amount).to_have_value("12.34")
    textbox(platform, "幣別").fill("JPY")
    assert amount.evaluate("element => element.validity.patternMismatch")
    amount.fill("780")
    draft = save_draft(platform)
    target = f"/admin/company-agents/{agent}"
    candidate = call(platform.context, base, "GET", f"{target}/drafts/{draft}")
    assert candidate["settings"]["pricing"] == {"kind": "fixed", "currency": "JPY", "amount_minor": 780}
    pricing = platform.get_by_role("region", name="每筆成功任務費率")
    expect(pricing.get_by_text("USD 12.34", exact=True)).to_be_visible()
    expect(pricing.get_by_text("JPY 780", exact=True)).to_be_visible()
    capture(platform, evidence, "currency-change", 1440)
    return publish_draft(platform, reviewer, base, target, draft)


def submit(page, base, project, workspace, agent):
    key = call(page.context, base, "POST", f"/admin/workspaces/{workspace}/projects/{project}/keys", {
        "name": "WB-02 synthetic client", "environment": "non_prod", "owner_actor_id": "fixture-owner",
        "owning_team": "fixture", "description": "驗證配置快照",
    }, status=201)
    return delegate(page.context.browser, base, f"{workspace}-{agent}", key, f"wb02-{workspace}",
                    "WB-02 SYNTHETIC TASK INPUT", partial(call, page.context, base))


def compare_from_workbench(page, task, width, evidence):
    press(link(page, "查看任務快照"))
    row = page.get_by_role("table", name="Agent 任務清單").get_by_role("row").filter(has=page.get_by_text(task, exact=True))
    press(row.get_by_role("link"))
    press(link(page, COMPARE))
    expect(heading(page, COMPARE)).to_be_focused()
    table = page.get_by_role("table", name="目前配置與任務快照")
    expect(table).to_contain_text("USD 12.34")
    expect(table).to_contain_text("JPY 780")
    expect(table).to_contain_text("UTC")
    expect(table).not_to_contain_text(HARNESS)
    expect(table).not_to_contain_text(DOMAIN)
    assert table.get_by_role("cell").get_by_text("目前配置", exact=True).first.is_visible() == (width == 390)
    capture(page, evidence, "snapshot-comparison", width)
    deep_link = page.url
    page.reload(wait_until="networkidle")
    expect(table).to_contain_text("USD 12.34")
    press(link(page, "返回任務明細"))
    press(link(page, "返回任務清單"))
    expect(row).to_be_visible()
    return deep_link


def run(browser, base, project, evidence):
    other, agent = f"{project}-other", f"{project}-archive-notes-with-review-and-permission-setting"
    scope_query = f"project_id={project}&workspace_id=qa"
    href = f"#projects/{project}/agents?workspace_id=qa&agent_id={agent}"
    assignment_path = f"/admin/workspaces/qa/projects/{project}/agents/{agent}"
    contexts = []
    errors = []

    def page(width, record=False):
        context = browser.new_context(viewport={"width": width, "height": 900 if width > 390 else 844},
                                      record_video_dir=evidence if record else None)
        contexts.append(context)
        tab = context.new_page()
        tab.set_default_timeout(8000)
        tab.on("pageerror", lambda error: errors.append(str(error)))
        return tab

    try:
        platform, reviewer, scoped = page(1440), page(1440), page(390)
        sign_in(platform, base, "platform", "#projects?all=1")
        create_projects(platform, base, project, other, managed_route="gateway")
        original_company = first_company_draft(platform, reviewer, base, agent, evidence)

        assignment_settings = {
            "allow_project_customization": True,
            "agent_resource_delegation": {
                "harness_supplement": False, "select_approved_skills": False, "use_project_skills": False,
                "write_domain_instructions": True, "write_manual_skills": False,
            },
            "customization": {"skills": None, "domain_instructions": ""},
        }
        for current, workspace in ((project, "qa"), (project, "demo"), (other, "records")):
            target = f"/admin/workspaces/{workspace}/projects/{current}/agents/{agent}"
            publish_settings(platform, reviewer, base, target, assignment_settings)
        actor = sign_in(scoped, base, "project", href)
        expect(source_cell(scoped, "Skill", "Workspace 覆寫")).to_have_text("沿用平台 Skill")
        expect(source_cell(scoped, "Skill", "目前生效")).to_contain_text(SKILLS[1])
        press(link(scoped, "查看公司版本"))
        expect(heading(scoped, "發布版本 1")).to_be_visible()
        empty = update_skills(scoped, reviewer, base, assignment_path, href, [])
        assert empty["revision"] == 2
        expect(source_cell(scoped, "Skill", "Workspace 覆寫")).to_have_text("明確選用零個 Skill")
        expect(source_cell(scoped, "Skill", "目前生效")).to_have_text("零個 Skill")
        subset = update_skills(scoped, reviewer, base, assignment_path, href, [SKILLS[0]])
        expect(source_cell(scoped, "Skill", "目前生效")).to_have_text(SKILLS[0])
        expect(source_cell(scoped, "領域指示", "目前生效")).to_have_text(DOMAIN)
        # 發布時固定分配版本，待 QA 完成 Skill 子集設定再發布。
        for current, workspace in ((project, "qa"), (project, "demo"), (other, "records")):
            publish_target(platform, reviewer, base, workspace, current, agent)
        task = submit(platform, base, project, "qa", agent)
        same_project_task = submit(platform, base, project, "demo", agent)
        other_task = submit(platform, base, other, "records", agent)
        current_assignment = close_delegation(platform, reviewer, base, assignment_path, href)
        current_company = change_price(platform, reviewer, base, agent, evidence)
        scoped.reload(wait_until="networkidle")
        expect(source_cell(scoped, "Skill", "Workspace 覆寫")).to_have_text("委派已關閉")
        expect(source_cell(scoped, "Skill", "目前生效")).to_contain_text(SKILLS[1])
        expect(source_cell(scoped, "領域指示", "目前生效")).to_have_text("無領域指示")
        saved = call(scoped.context, base, "GET", assignment_path)
        assert not saved["allow_project_customization"] and saved["customization"] == {"domain_instructions": "", "skills": None}
        capture(scoped, evidence, "assignment-sources", 390)

        for index in range(16):
            settings = {**original_company["settings"], "name": f"WB-02 Catalog {index:02}", "enabled": False,
                        "pricing": {"kind": "free", "currency": "", "amount_minor": 0}}
            publish_settings(platform, reviewer, base, f"/admin/company-agents/{project}-extra-{index:02}", settings)
        mobile_platform = page(390)
        sign_in(mobile_platform, base, "platform", "#company-agents")
        verify_catalog(platform, base, agent, 1440, evidence)
        verify_catalog(mobile_platform, base, agent, 390, evidence)

        compare_from_workbench(platform, task, 1440, evidence)
        recorded = page(390, record=True)
        sign_in(recorded, base, "project", href)
        deep_link = compare_from_workbench(recorded, task, 390, evidence)
        recorded.goto(deep_link)
        table = recorded.get_by_role("table", name="目前配置與任務快照")
        expect(table).to_be_visible()

        api = f"/admin/tasks/{task}/agent-configuration"
        comparison = call(recorded.context, base, "GET", api + "?" + scope_query)
        meta = call(platform.context, base, "GET", f"/admin/tasks/{task}")
        current, snapshot = comparison["current"], comparison["snapshot"]
        assert current["agent_revision"] == current_company["revision"] and current["assignment_revision"] == current_assignment["revision"]
        assert current["agent_published_at"] == current_company["published_at"] and current["assignment_published_at"] == current_assignment["published_at"]
        assert current["pricing"]["currency"] == "JPY" and current["skills"] == SKILLS
        assert snapshot["agent_revision"] == 1 and snapshot["assignment_revision"] == subset["revision"]
        assert snapshot["pricing"]["currency"] == "USD" and snapshot["skills"] == [SKILLS[0]]
        assert comparison["submitted_at"] == meta["created_at"]
        assert datetime.fromisoformat(comparison["observed_at"]) > datetime.fromisoformat(comparison["submitted_at"])
        assert "harness" not in snapshot and "domain_instructions" not in snapshot
        (evidence / "gateway-comparison.json").write_text(json.dumps(comparison, indent=2) + "\n", encoding="utf-8")

        for denied_id in (same_project_task, other_task):
            call(scoped.context, base, "GET", f"/admin/tasks/{denied_id}/agent-configuration", status=404)
        scoped.goto(base + f"#tasks/{other_task}/agent-configuration?{scope_query}")
        expect(scoped).to_have_url(base + "#scope")
        expect(scoped.get_by_role("table", name="目前配置與任務快照")).to_have_count(0)

        operator, auditor = page(1440), page(1440)
        sign_in(operator, base, "operator", f"#tasks/{task}?{scope_query}")
        expect(operator.get_by_text(task, exact=True)).to_be_visible()
        expect(link(operator, COMPARE)).to_have_count(0)
        sign_in(auditor, base, "auditor", "#audit?" + scope_query)
        for read_only in (operator, auditor):
            call(read_only.context, base, "GET", api, status=403)
            read_only.goto(deep_link)
            expect(read_only).to_have_url(base + "#scope")

        call(platform.context, base, "PUT", f"/admin/actors/{actor}/grant-revocations", {
            "permission": "settings.read", "scope": {"project_id": project, "workspace_id": "qa"}, "revoked": True, "reason": "browser-fixture",
        }, status=204)
        expect(recorded).to_have_url(base + "#scope", timeout=12000)
        expect(table).to_have_count(0)
        expect(recorded.get_by_text("USD 12.34", exact=True)).to_have_count(0)
        call(recorded.context, base, "GET", api, status=403)
        capture(recorded, evidence, "scope-revoked", 390)
        recorded.context.close()
        recorded.video.save_as(evidence / "workspace-admin-390.webm")
        recorded.video.delete()
        assert not errors, errors
    finally:
        for context in contexts:
            context.close()
    print(f"WB-02 live Gateway passed (/corgi/), project={project}, task={task}.")
    print("AC-02 1440/390 px keyboard, scroll, sorting and reload passed.")
    print("AC-03 inherit, zero, subset, delegation removal and reload passed.")
    print("Named draft, dual review, USD/JPY, version/time projection, cross-scope and revocation passed.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--admin-dir", type=Path, default=Path(__file__).resolve().parents[1] / "admin" / "dist")
    parser.add_argument("--browser-channel")
    parser.add_argument("--evidence", type=Path, required=True)
    args = parser.parse_args()
    database_url = os.getenv("GATEWAY_DATABASE_URL")
    if not database_url:
        parser.error("Set GATEWAY_DATABASE_URL to a fresh isolated PostgreSQL database or schema")
    args.evidence.mkdir(parents=True, exist_ok=True)
    project = "wb02-" + uuid4().hex[:10]
    with local_gateway(args.gateway_bin.resolve(), args.admin_dir.resolve(), database_url) as (base, _):
        with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
            run(browser, base, project, args.evidence)
