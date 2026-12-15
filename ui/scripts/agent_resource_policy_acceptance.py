"""Run the P5 policy UI against a real local Gateway, LDAPS directory and isolated PostgreSQL."""

import argparse
import json
import os
import re
from contextlib import ExitStack
from pathlib import Path
from urllib.parse import urlsplit
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import assign_group, button, call, create_workspace, link, press, sign_in, textbox
from enterprise_ldap_fixture import local_gateway


WIDTHS = (1280, 1440)
PROJECTS_ENTRY = "#projects?all=1"
RESOURCE_LIBRARY = "/admin/agent-resources"
RULE_LABELS = {"required": "強制啟用", "optional": "可選用"}
SELECTION_LABELS = {"on": "整案啟用", "off": "整案停用", "inherit": "繼承"}


def seed_resource(context, base, collection, *, run_id, slug, name, kind, revisions=1):
    settings = {
        "slug": slug, "name": name, "description": f"{name} · 資源 v1 用途",
        "content_format": "text/plain", "text_body": "以條列格式整理合成資料。", "required_tools": [],
    }
    created = call(context, base, "POST", collection, {
        "kind": kind, "settings": settings, "change_reason_code": "p5_fixture",
        "idempotency_key": f"{run_id}-{slug}-create",
    }, status=201)
    resource_id = created["resource"]["resource_id"]
    path = f"{collection}/{resource_id}"
    draft = created["draft"]
    for revision in range(1, revisions + 1):
        if revision > 1:
            draft = call(context, base, "PUT", path + "/draft", {
                "base_revision": revision - 1, "expected_draft_version": 0, "change_reason_code": "p5_fixture",
                "settings": {**settings, "description": f"{name} · 資源 v{revision} 用途",
                             "text_body": "以編號格式整理合成資料。"},
            })
        published = call(context, base, "POST", path + "/publish", {
            "expected_draft_version": draft["draft_version"], "idempotency_key": f"{run_id}-{slug}-v{revision}",
        })
        assert published["revision"] == revision, f"B1 fixture version mismatch for {slug}"
    return resource_id


def open_page(lifetime, browser, base, width, faults, admin_requests):
    context = lifetime.enter_context(browser.new_context(viewport={"width": width, "height": 900}))
    page = context.new_page()
    page.set_default_timeout(10000)
    gateway = urlsplit(base)

    def check_request(request):
        url = urlsplit(request.url)
        if "/v1/" in url.path:
            if url.netloc != gateway.netloc or not url.path.startswith(gateway.path + "v1/admin/"):
                faults.append(f"API request outside the admin route: {url.path}")
            else:
                admin_requests.append(request)

    page.on("request", check_request)
    page.on("pageerror", lambda _: faults.append("Unexpected JavaScript error"))
    return page


def wait_for_api(page, base, method, path):
    return page.expect_response(lambda response: response.url == base + "v1" + path
                                and response.request.method == method)


def read_response(response):
    payload = response.json() if "application/json" in response.headers.get("content-type", "") else {}
    error = payload.get("error", {})
    assert response.status == 200, (
        f"{response.request.method} {urlsplit(response.url).path}: "
        f"HTTP {response.status} ({error.get('code', 'unknown error')}, {error.get('details', {}).get('field', '')})"
    )
    return payload


def submit(page, base, method, path, control):
    with wait_for_api(page, base, method, path) as result:
        press(control)
    return read_response(result.value)


def capture(page, landmark, evidence, label):
    width = page.viewport_size["width"]
    assert page.evaluate("window.innerWidth") == width
    assert page.locator(".ag-console-content").evaluate("node => node.scrollWidth <= node.clientWidth"), (
        f"{label}: main content overflows at {width}px"
    )
    if evidence:
        landmark.scroll_into_view_if_needed()
        page.screenshot(path=evidence / f"{label}-{width}.png", animations="disabled")


def publish_policy(author, reviewer, base, resource_id, name, overrides, *, actors, evidence=None, advanced=False):
    path = f"{RESOURCE_LIBRARY}/{resource_id}/policy"
    nav = author.get_by_role("navigation", name="主要導覽", exact=True)
    press(link(nav, "Harness 與 Skill"))
    library = author.get_by_role("table", name="Harness 與 Skill 資源", exact=True)
    press(link(library, name))
    press(link(author, "適用 Project"))
    scope = author.get_by_role("region", name="預設規則", exact=True)
    expect(scope.get_by_text("尚未發布政策", exact=True)).to_be_visible()
    default = scope.get_by_role("combobox", name="預設開放方式", exact=True)
    expect(default).to_have_value("blocked")
    if advanced:
        press(button(scope, "進階設定"))
        form = author.get_by_role("form", name="編輯政策草稿", exact=True)
        for workspace, project_id, project_name, state, pin in overrides:
            form.get_by_label("選擇 Project", exact=True).select_option(f"{workspace}/{project_id}")
            press(button(form, "新增例外"))
            rule = form.get_by_role("group", name=f"{project_name} 的規則", exact=True)
            rule.get_by_role("radio", name=re.compile(r"^" + RULE_LABELS[state])).check()
            rule.get_by_role("combobox", name="固定資源版本", exact=True).select_option(str(pin))
    else:
        form = scope.get_by_role("form", name="儲存 Project 開放範圍", exact=True)
        default.select_option("default_on")
        expect(form).to_be_visible()
        inherited = resource_row(scope.get_by_role("table", name="可見 Project 設定範圍"), overrides[0][2])
        expect(inherited.get_by_role("cell", name="v2", exact=True)).to_be_visible()
        press(button(form, "取消變更"))
        expect(default).to_have_value("blocked")
        expect(form).to_have_count(0)
        for _, _, project_name, state, pin in overrides:
            choice = scope.get_by_role("combobox", name=f"開放方式 · {project_name}", exact=True)
            expect(choice).to_have_value("inherit")
            choice.select_option(state)
            scope.get_by_role("combobox", name=f"固定資源版本 · {project_name}", exact=True).select_option(str(pin))
        assert call(author.context, base, "GET", path + "/draft", status=404)["error"]["code"] == "not_found"
        if evidence:
            capture(author, scope, evidence, "scope-edit")

    textbox(form, "變更原因代碼").fill("p5_policy_scope")
    draft = submit(author, base, "PUT", path + "/draft", button(form, "儲存政策草稿"))
    assert draft["author"]["id"] == actors[0]
    assert draft["settings"]["baseline"]["state"] == "blocked"
    assert {
        (override["workspace_id"], override["project_id"]): (override["rule"]["state"], override["rule"]["resource_revision"])
        for override in draft["settings"]["project_overrides"]
    } == {(workspace, project_id): (state, pin) for workspace, project_id, _, state, pin in overrides}

    preflight = submit(author, base, "POST", path + "/draft/preflight", button(author, "執行預檢"))
    expect(author.get_by_text("預檢通過", exact=True)).to_be_visible()
    expect(button(author, "核准政策草稿")).to_have_count(0)
    expect(button(author, "發布已核准政策")).to_have_count(0)

    reviewer.goto(author.url, wait_until="networkidle")
    expect(reviewer.get_by_text("預檢通過", exact=True)).to_be_visible()
    impacts = reviewer.get_by_role("table", name="預檢影響明細", exact=True)
    for _, _, project_name, state, pin in overrides:
        impact = impacts.get_by_role("row").filter(has_text=project_name).filter(
            has=reviewer.get_by_role("cell", name="強制" if state == "required" else "新增", exact=True),
        )
        expect(impact).to_contain_text(f"資源 v{pin}")
    if evidence:
        capture(reviewer, impacts, evidence, "review-preflight")
    review = reviewer.get_by_role("form", name="覆核這份預檢", exact=True)
    textbox(review, "覆核原因代碼").fill("p5_policy_review")
    decision = submit(reviewer, base, "POST", path + "/draft/approve", button(review, "核准政策草稿"))
    assert decision["actor"]["id"] == actors[1] and decision["decision"] == "approved"
    assert (decision["draft_version"], decision["preflight_id"], decision["preflight_digest"]) == (
        preflight["draft_version"], preflight["preflight_id"], preflight["preflight_digest"],
    )

    press(button(author, "重新整理草稿"))
    published = submit(author, base, "POST", path + "/publish", button(author, "發布已核准政策"))
    assert published["revision"] == 1 and published["published_by"]["id"] == actors[0]
    assert published["review"]["actor"]["id"] == actors[1]
    expect(scope.get_by_text("生效政策 v1", exact=True)).to_be_visible()
    history = author.get_by_role("table", name="政策版本紀錄", exact=True)
    expect(history).not_to_contain_text(actors[1])
    press(button(history, "政策 v1"))
    expect(author.get_by_role("region", name="政策 v1 的設定", exact=True)).to_contain_text(actors[1])
    press(button(history, "政策 v1"))


def effective_table(page):
    return page.get_by_role("table", name="Project 生效資源", exact=True)


def resource_row(table, name):
    return table.get_by_role("row").filter(has_text=name)


def verify_platform_scope(author, project_name, other_name, harness_name, other_resource, evidence):
    scope = author.get_by_role("table", name="可見 Project 設定範圍", exact=True)
    required = resource_row(scope, project_name)
    optional = resource_row(scope, other_name)
    expect(required.get_by_role("combobox", name=f"開放方式 · {project_name}", exact=True)).to_have_value("required")
    expect(required.get_by_role("combobox", name=f"固定資源版本 · {project_name}", exact=True)).to_have_value("1")
    expect(optional.get_by_role("combobox", name=f"開放方式 · {other_name}", exact=True)).to_have_value("optional")
    expect(optional.get_by_role("combobox", name=f"固定資源版本 · {other_name}", exact=True)).to_have_value("2")

    author.get_by_label("已發布的開放方式", exact=True).select_option("required")
    expect(required).to_be_visible()
    expect(optional).to_have_count(0)
    capture(author, required, evidence, "platform-required")

    author.get_by_label("已發布的開放方式", exact=True).select_option("")
    author.get_by_role("searchbox", name="找 Project", exact=True).fill(other_name)
    expect(required).to_have_count(0)
    press(link(scope, other_name))
    table = effective_table(author)
    expect(resource_row(table, harness_name)).to_contain_text("資源 v2 · 政策 v1")
    expect(link(table, other_resource)).to_be_visible()
    author.get_by_label("目前 Project", exact=True).select_option("")


def set_selection(page, base, path, name, selection):
    press(button(page, f"調整選擇 · {name}"))
    form = page.get_by_role("form", name=f"調整「{name}」的 Project 選擇", exact=True)
    form.get_by_role("combobox", name="套用方式", exact=True).select_option(selection)
    textbox(form, "變更原因代碼").fill(f"p5_selection_{selection}")
    result = submit(page, base, "PUT", path, button(form, "儲存 Project 選擇"))
    assert result["selection"] == selection
    expect(page.get_by_text(f"已更新「{name}」的 Project 選擇為{SELECTION_LABELS[selection]}。", exact=True)).to_be_visible()


def verify_project(page, base, project, other, other_name, harness, skill, own_resource, other_resource, evidence):
    harness_id, harness_name = harness
    skill_id, skill_name = skill
    effective = f"/admin/workspaces/qa/projects/{project}/effective-agent-resources"
    tabs = page.get_by_role("navigation", name="Project 功能分頁", exact=True)
    projection = submit(page, base, "GET", effective, link(tabs, "Harness 與 Skill"))
    assert (projection["workspace_id"], projection["project_id"]) == ("qa", project)
    assert other not in json.dumps(projection), "The effective resource projection exposed Project B"
    required = next(row for row in projection["resources"] if row["resource_id"] == harness_id)

    table = effective_table(page)
    locked = resource_row(table, harness_name)
    optional = resource_row(table, skill_name)
    expect(locked).to_contain_text("資源 v1 · 政策 v1")
    expect(locked).to_contain_text("平台 · Project 例外")
    expect(locked).to_contain_text("平台政策強制套用")
    expect(locked.get_by_text("由平台鎖定", exact=True)).to_be_visible()
    expect(locked.get_by_role("button")).to_have_count(0)
    expect(table).not_to_contain_text(f"{harness_name} · 資源 v2 用途")
    expect(optional).to_contain_text("可選用")
    expect(optional).to_contain_text("繼承")
    expect(resource_row(table, own_resource)).to_contain_text("Project 自有")
    expect(table).not_to_contain_text(other_resource)
    picker = page.get_by_label("目前 Project", exact=True)
    expect(picker).to_have_value(project)
    expect(picker).not_to_contain_text(other_name)

    denied = call(page.context, base, "PUT", f"{effective}/{harness_id}/selection", {
        "selection": "off", "expected_policy_revision": required["policy_revision"],
        "expected_selection_version": required["selection_version"], "reason": "p5_required_off",
    }, status=409)
    assert denied["error"]["code"] == "resource_policy_selection_locked"

    selection_path = f"{effective}/{skill_id}/selection"
    set_selection(page, base, selection_path, skill_name, "on")
    expect(optional).to_contain_text("已套用")
    set_selection(page, base, selection_path, skill_name, "off")
    page.reload(wait_until="networkidle")
    expect(optional).to_contain_text("整案停用")
    expect(optional).to_contain_text("已停用")
    expect(locked.get_by_text("由平台鎖定", exact=True)).to_be_visible()
    capture(page, table, evidence, "project-selection")
    set_selection(page, base, selection_path, skill_name, "inherit")
    expect(optional).to_contain_text("繼承")

    filters = page.get_by_role("form", name="篩選 Project 資源", exact=True)
    filters.get_by_role("searchbox", name="資源名稱", exact=True).fill(other_resource)
    press(button(filters, "套用篩選"))
    expect(page.get_by_role("heading", name="沒有符合條件的資源", exact=True)).to_be_visible()
    press(link(page, "清除篩選"))
    expect(link(effective_table(page), own_resource)).to_be_visible()

    press(link(page, "管理自有資源"))
    library = page.get_by_role("table", name="Harness 與 Skill 資源", exact=True)
    expect(link(library, own_resource)).to_be_visible()
    expect(library).not_to_contain_text(other_resource)
    press(link(page, "返回生效資源"))
    expect(optional).to_be_visible()

    page.goto(base + f"#projects/{other}/agent-resources?workspace_id=records")
    expect(page).to_have_url(base + "#scope")
    expect(page.get_by_role("heading", name="選擇授權範圍", exact=True)).to_be_visible()
    expect(page.get_by_text(other_resource, exact=True)).to_have_count(0)
    denied = call(page.context, base, "GET", f"/admin/workspaces/records/projects/{other}/effective-agent-resources", status=404)
    assert denied["error"]["code"] == "not_found"


def run(browser, base, run_id, project, evidence):
    other = f"{run_id}-b"
    project_name, other_name = f"P5 Project A {run_id}", f"P5 Project B {run_id}"
    own_resource, other_resource = f"P5 自有 Skill A {run_id}", f"P5 自有 Skill B {run_id}"
    for width in WIDTHS:
        faults = []
        admin_requests = []
        with ExitStack() as lifetime:
            author, reviewer, manager = (
                open_page(lifetime, browser, base, width, faults, admin_requests) for _ in range(3)
            )
            author_id = sign_in(author, base, "platform", PROJECTS_ENTRY)
            reviewer_id = sign_in(reviewer, base, "reviewer", PROJECTS_ENTRY)
            if width == WIDTHS[0]:
                for workspace, project_id, name, local_name, slug in (
                    ("qa", project, project_name, own_resource, "p5-own-a"),
                    ("records", other, other_name, other_resource, "p5-own-b"),
                ):
                    project_id, = create_workspace(author.context, base, workspace, [(project_id, name)])
                    if workspace == "qa":
                        project = project_id
                    else:
                        other = project_id
                    seed_resource(author.context, base, f"/admin/workspaces/{workspace}/projects/{project_id}/agent-resources",
                                  run_id=run_id, slug=slug, name=local_name, kind="skill")
                assign_group(author.context, base, "project", "workspace admin", "qa")
            manager_id = sign_in(manager, base, "project", f"#projects/{project}?workspace_id=qa")
            assert len({author_id, reviewer_id, manager_id}) == 3, "The LDAP roles must be separate human actors"
            session = call(manager.context, base, "GET", "/admin/session")
            assert [(grant["role"], grant["scope"]) for grant in session["assignments"]] == [
                ("workspace admin", {"workspace_id": "qa"}),
            ]

            harness_name = f"P5 摘要 Harness {width} {run_id}"
            skill_name = f"P5 可選 Skill {width} {run_id}"
            harness_id = seed_resource(author.context, base, RESOURCE_LIBRARY, run_id=run_id,
                                       slug=f"p5-summary-{width}", name=harness_name, kind="harness", revisions=2)
            skill_id = seed_resource(author.context, base, RESOURCE_LIBRARY, run_id=run_id,
                                     slug=f"p5-optional-{width}", name=skill_name, kind="skill")
            actors = (author_id, reviewer_id)
            publish_policy(author, reviewer, base, harness_id, harness_name, [
                ("qa", project, f"qa／{project_name}", "required", 1), ("records", other, f"records／{other_name}", "optional", 2),
            ], actors=actors, evidence=evidence)
            verify_platform_scope(author, f"qa／{project_name}", f"records／{other_name}", harness_name, other_resource, evidence)
            publish_policy(author, reviewer, base, skill_id, skill_name, [
                ("qa", project, f"qa／{project_name}", "optional", 1),
            ], actors=actors, advanced=True)
            verify_project(manager, base, project, other, other_name, (harness_id, harness_name), (skill_id, skill_name),
                           own_resource, other_resource, evidence)
            assert all(not request.header_value("authorization") for request in tuple(admin_requests)), (
                "Admin UI requests must use the session cookie instead of an Authorization header"
            )
            assert not faults, "; ".join(faults)
        print(f"P5 {width}px · Harness {harness_id} 政策 v1／資源 v1（A 強制）與 v2（B 可選）；"
              f"Skill {skill_id} 政策 v1／資源 v1（啟用、停用、繼承）；覆核、鎖定與清單隔離通過。", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--admin-dir", type=Path, default=Path(__file__).resolve().parents[1] / "admin" / "dist")
    parser.add_argument("--browser-channel", help="Use a locally installed channel such as chrome")
    parser.add_argument("--evidence-dir", type=Path, help="Save synthetic UI screenshots for both desktop widths")
    args = parser.parse_args()
    database_url = os.getenv("GATEWAY_DATABASE_URL")
    if not database_url:
        parser.error("Set GATEWAY_DATABASE_URL to an isolated PostgreSQL database or schema")
    if not args.gateway_bin.is_file():
        parser.error("--gateway-bin must point to the integrated Gateway executable")
    if not (args.admin_dir / "index.html").is_file():
        parser.error("--admin-dir must contain the built admin index.html")
    if args.evidence_dir:
        args.evidence_dir.mkdir(parents=True, exist_ok=True)

    expect.set_options(timeout=10000)
    run_id = f"p5-{uuid4().hex[:10]}"
    project = f"{run_id}-a"
    with local_gateway(args.gateway_bin.resolve(), args.admin_dir.resolve(), database_url) as (base, _):
        with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
            run(browser, base, run_id, project, args.evidence_dir)
            print(f"P5 real Gateway browser acceptance passed (/corgi/, Chromium {browser.version}, {run_id}).")


if __name__ == "__main__":
    main()
