"""Verify the release inbox against the local Gateway, LDAP and an empty test database."""

import argparse
import os
from pathlib import Path
from urllib.parse import parse_qs, urlsplit
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import assign_group, button, call, create_workspace, link, press, seed_model, sign_in
from enterprise_ldap_fixture import local_gateway


def seed(context, base, project):
    slug = project
    project, = create_workspace(context, base, "qa", [(project, "待審驗收 Project")])
    demo_id, = create_workspace(context, base, "demo", [(slug, "待審驗收 Project")])
    assign_group(context, base, "project", "workspace admin", "qa")
    provider, model = "inbox", "summary"
    seed_model(context, base, provider, model, ("qa", "demo"))
    policy = {"capabilities": ["work"], "tools": [], "resource_pools": [], "model_ids": [model],
              "max_concurrency": 2, "model_request_budget": 10}
    for workspace, current in (("qa", project), ("demo", demo_id)):
        call(context, base, "PUT", f"/admin/workspaces/{workspace}/projects/{current}/policy",
             {"expected_version": 1, "policy": policy, "limits": policy})
    agent = {"name": "會議紀錄摘要與待辦事項品質檢查", "enabled": True, "capability": "work",
             "model_route": "node_direct", "provider_id": provider, "model_id": model, "model_requests": 2, "harness": "",
             "tools": [], "skills": ["format", "review"], "pricing": {"kind": "free", "amount_minor": 0, "currency": ""}}
    for agent_id in ("qa-summary", "catalog-review"):
        call(context, base, "POST", "/admin/company-agents", {"id": agent_id, **agent}, status=201)
    qa = f"/admin/workspaces/qa/projects/{project}/agents/qa-summary"
    demo = f"/admin/workspaces/demo/projects/{demo_id}/agents/catalog-review"
    catalog = "/admin/company-agents/catalog-review"
    call(context, base, "PUT", qa, {"allow_project_customization": True})
    call(context, base, "PATCH", qa, {"skills": ["format"]})

    def submit(target, revision, reason, settings):
        draft = call(context, base, "POST", target + "/drafts", {
            "base_revision": revision, "change_reason_code": reason, "settings": settings,
        }, status=201)
        proof = call(context, base, "POST", f"{target}/drafts/{draft['draft_id']}/preflight",
                     {"expected_draft_version": draft["draft_version"]})
        assert proof["approval_required"] and not proof["blocked"]
        return draft["draft_id"]

    price = {**agent, "pricing": {"kind": "fixed", "amount_minor": 125, "currency": "TWD"}}
    for index in range(50):
        submit(catalog, 1, f"catalog-price-{index}", price)
    assignment = {"allow_project_customization": True,
                  "customization": {"skills": ["format", "review"], "domain_instructions": ""}}
    qa_draft = submit(qa, 2, "qa-skills", assignment)
    submit(qa, 2, "qa-skills-followup", assignment)
    submit(demo, 0, "demo-assignment", assignment)
    return project, qa_draft


def inbox_rows(page):
    return page.get_by_role("table", name="待核准草稿").locator("[data-inbox-draft]")


def expect_counts(page, total, shown):
    expect(page.get_by_role("status").filter(has_text="待審共")).to_have_text(f"待審共 {total} 筆，當頁 {shown} 筆")


def verify(browser, base, project, screenshots):
    errors = []

    def page(width):
        tab = browser.new_page(viewport={"width": width, "height": 900 if width > 390 else 844}, timezone_id="Asia/Taipei")
        tab.set_default_timeout(10000)
        tab.on("pageerror", lambda _: errors.append("JavaScript page error"))
        return tab

    platform, reviewer, scoped = page(1440), page(1440), page(390)
    sign_in(platform, base, "platform", "#release-inbox")
    expect_counts(platform, 0, 0)
    project, qa_draft = seed(platform.context, base, project)

    sign_in(reviewer, base, "reviewer", "#company-agents")
    summary = reviewer.locator(".release-inbox-summary")
    expect(summary.locator("dd")).to_have_text(["1", "53"])
    press(link(summary, "待審總數"))
    expect_counts(reviewer, 53, 50)
    first_ids = set(inbox_rows(reviewer).evaluate_all("links => links.map(link => link.dataset.inboxDraft)"))
    assert len(first_ids) == 50 and qa_draft in first_ids
    if screenshots:
        reviewer.screenshot(path=screenshots / "release-inbox-1440.png")

    press(link(reviewer, "下一頁"))
    expect_counts(reviewer, 53, 3)
    second_ids = inbox_rows(reviewer).evaluate_all("links => links.map(link => link.dataset.inboxDraft)")
    assert len(second_ids) == 3 and first_ids.isdisjoint(second_ids)
    cursor = parse_qs(urlsplit(reviewer.url).fragment.partition("?")[2])["cursor"]
    row = inbox_rows(reviewer).first
    draft_id = row.get_attribute("data-inbox-draft")
    press(row)
    expect(reviewer.get_by_role("heading", name=f"草稿 {draft_id}", exact=True)).to_be_focused()
    press(link(reviewer, "返回待審收件匣"))
    expect_counts(reviewer, 53, 3)
    assert parse_qs(urlsplit(reviewer.url).fragment.partition("?")[2])["cursor"] == cursor
    expect(row).to_be_focused()

    scoped_href = f"#release-inbox?project_id={project}&workspace_id=qa"
    scoped_actor = sign_in(scoped, base, "project", scoped_href)
    expect_counts(scoped, 2, 2)
    expect(scoped.get_by_label("目前 Workspace")).to_have_value("qa")
    expect(inbox_rows(scoped)).to_have_count(2)
    assert scoped.evaluate("document.documentElement.scrollWidth === window.innerWidth")
    assert scoped.locator(".release-inbox-table").evaluate("table => table.scrollWidth === table.clientWidth")
    if screenshots:
        scoped.screenshot(path=screenshots / "release-inbox-390.png")
    press(scoped.locator(f'[data-inbox-draft="{qa_draft}"]'))
    scoped.reload(wait_until="networkidle")
    expect(scoped.get_by_role("heading", name=f"草稿 {qa_draft}", exact=True)).to_be_focused()
    if screenshots:
        scoped.screenshot(path=screenshots / "release-inbox-draft-390.png")
    press(button(scoped, "核准草稿"))
    expect(scoped.get_by_text("已核准這個草稿版本。")).to_be_visible()
    press(link(scoped, "返回待審收件匣"))
    expect_counts(scoped, 1, 1)
    expect(scoped.locator(f'[data-inbox-draft="{qa_draft}"]')).to_have_count(0)
    reviewer.goto(base + "#company-agents")
    expect(summary.locator("dd")).to_have_text(["1", "52"])

    call(platform.context, base, "PUT", f"/admin/actors/{scoped_actor}/grant-revocations",
         {"permission": "release.publish", "scope": {"project_id": project, "workspace_id": "qa"}, "revoked": True, "reason": "browser-fixture"}, status=204)
    call(scoped.context, base, "GET", f"/admin/release-inbox?project_id={project}&workspace_id=qa", status=403)
    if button(scoped, "重新整理").count():
        button(scoped, "重新整理").click()
    expect(scoped.get_by_role("heading", name="登入管理台")).to_be_visible()
    expect(inbox_rows(scoped)).to_have_count(0)
    expect(link(scoped, "待審收件匣")).to_have_count(0)
    assert not errors, errors

    print("Release inbox live Gateway passed (/corgi/).")
    print("1440 px · 53 drafts across pages of 50 and 3 · catalog deep link and return focus")
    print("390 px · Workspace LDAP grant · reloadable assignment draft · approval changed 2 to 1 · revocation cleared the list")
    print("Company totals · 1 assignment · pending 53 to 52 after approval")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--admin-dir", type=Path, default=Path(__file__).resolve().parents[1] / "admin" / "dist")
    parser.add_argument("--browser-channel")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    database_url = os.getenv("GATEWAY_DATABASE_URL")
    if not database_url:
        parser.error("Set GATEWAY_DATABASE_URL to an empty local PostgreSQL test database or schema")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    project = "inbox-" + uuid4().hex[:10]
    with local_gateway(args.gateway_bin.resolve(), args.admin_dir.resolve(), database_url) as (base, _):
        with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
            verify(browser, base, project, args.screenshots)
