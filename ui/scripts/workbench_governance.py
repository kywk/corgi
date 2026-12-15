"""Verify WB-04 AC-05/06 and WB-05 disable impact with named local LDAP accounts."""

import argparse
import json
import os
from pathlib import Path
from urllib.parse import parse_qs, urlencode, urlsplit
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import CAPABILITY, MODEL, PROVIDER, TOOL, button, call, create_projects, link, press, save_draft, sign_in, textbox
from enterprise_ldap_fixture import local_gateway


CANDIDATE_MODEL = "wb-governance-candidate"


def heading(page, name):
    return page.get_by_role("heading", name=name, exact=True)


def write(page, base, path, label, *, status=200, method="POST"):
    with page.expect_response(lambda response: response.url == base + "v1" + path
                              and response.request.method == method) as result:
        press(button(page, label))
    assert result.value.status == status, result.value.text()
    return result.value.json()


def draft_path(page, target):
    draft = parse_qs(urlsplit(page.url).fragment.partition("?")[2])["draft_id"][0]
    return f"{target}/drafts/{draft}"


def read(page, base, path):
    return call(page.context, base, "GET", path)


def draft_action(page, base, path, action, version, *, status=200):
    return call(page.context, base, "POST", f"{path}/{action}", {"expected_draft_version": version}, status=status)


def preflight(page, base, path):
    proof = write(page, base, path + "/preflight", "預檢差異")
    expect(heading(page, "預檢差異")).to_be_visible()
    return proof


def review(page, author, base, path, action="approve"):
    if page.url == author.url:
        page.reload(wait_until="networkidle")
    else:
        page.goto(author.url, wait_until="networkidle")
    label = "核准草稿" if action == "approve" else "駁回草稿"
    result = write(page, base, path + "/" + action, label)
    author.reload(wait_until="networkidle")
    return result


def publish(page, base, path, revision, actor):
    version = write(page, base, path + "/publish", "發布草稿")
    assert (version["revision"], version["published_by"]) == (revision, actor)
    expect(page.get_by_text(f"版本 {revision} 已發布。", exact=True)).to_be_visible()
    return version


def capture(locator, directory, name):
    locator.screenshot(path=directory / f"{name}.png", animations="disabled")


def create_catalog(author, reviewer, base, agent, actors, directory):
    fragment = "#company-agents"
    author.goto(base + fragment, wait_until="networkidle")
    press(link(author, "建立 Agent 草稿"))
    expect(heading(author, "新增公司 Agent 設定")).to_be_visible()
    textbox(author, "Agent ID").fill(agent)
    textbox(author, "名稱").fill("治理驗收 Agent")
    textbox(author, "能力").fill(CAPABILITY)
    textbox(author, "變更原因代碼").fill("wb_catalog_initial")
    author.get_by_role("combobox", name="模型路由").select_option("node_direct")
    textbox(author, "Provider ID").fill(PROVIDER)
    textbox(author, "模型 ID").fill(MODEL)
    textbox(author, "工具白名單").fill(TOOL)
    save_draft(author)
    catalog = f"/admin/company-agents/{agent}"
    path = draft_path(author, catalog)
    created = read(author, base, path)
    assert (created["base_revision"], created["change_reason_code"], created["author_id"]) == (0, "wb_catalog_initial", actors["author"])
    decision = author.get_by_role("complementary", name="審閱與發布")
    expect(decision).to_contain_text("公司目錄")
    expect(decision).to_contain_text("wb_catalog_initial")
    proof = preflight(author, base, path)
    assert proof["approval_required"] and not proof["blocked"] and proof["affected_workspaces"] == []
    expect(author.get_by_role("table", name="草稿結構化差異")).to_contain_text(TOOL)
    expect(button(author, "核准草稿")).to_have_count(0)
    expect(button(author, "發布草稿")).to_have_count(0)
    assert draft_action(author, base, path, "approve", 1, status=403)["error"]["code"] == "forbidden"

    rejected = review(reviewer, author, base, path, "reject")
    assert (rejected["actor_id"], rejected["draft_version"]) == (actors["reviewer"], 1)
    expect(author.get_by_text("請編輯並儲存新草稿版本後再預檢。")).to_be_visible()
    expect(button(author, "預檢差異")).to_be_disabled()
    assert draft_action(author, base, path, "preflight", 1, status=409)["error"]["code"] == "invalid_state"
    press(button(author, "編輯草稿"))
    textbox(author, "變更原因代碼").fill("wb_catalog_revised")
    saved = write(author, base, path, "儲存草稿", method="PATCH")
    assert saved["draft_version"] == 2 and "review" not in saved
    assert draft_action(reviewer, base, path, "approve", 1, status=409)["error"]["code"] == "version_conflict"
    proof = preflight(author, base, path)
    approved = review(reviewer, author, base, path)
    assert (approved["actor_id"], approved["draft_version"], approved["preflight_id"]) == (
        actors["reviewer"], 2, proof["preflight_id"],
    )
    capture(decision, directory, "01-named-approval")
    version = publish(author, base, path, 1, actors["author"])
    assert version["review"]["actor_id"] == actors["reviewer"]
    return version


def assignment_path(project, agent):
    return f"/admin/workspaces/qa/projects/{project}/agents/{agent}"


def create_assignment(author, reviewer, base, project, agent, actors, directory):
    target = assignment_path(project, agent)
    assert read(author, base, target + "/revisions")["revisions"] == []
    author.goto(base + f"#projects/{project}/agents?workspace_id=qa", wait_until="networkidle")
    press(button(author, "分配公司 Agent"))
    textbox(author, "公司 Agent ID").fill(agent)
    press(button(author, "開啟分配草稿"))
    press(button(author, "建立變更草稿"))
    textbox(author, "變更原因代碼").fill("wb_workspace_rollout")
    author.get_by_role("checkbox", name="允許 Project 自訂").check()
    save_draft(author)
    path = draft_path(author, target)
    decision = author.get_by_role("complementary", name="審閱與發布")
    expect(decision).to_contain_text(project)
    assert read(author, base, path)["base_revision"] == 0
    proof = preflight(author, base, path)
    assert proof["affected_workspaces"] == [{"project_id": project, "workspace_id": "qa"}]
    assert proof["approval_required"] and not proof["blocked"]
    review(reviewer, author, base, path)

    replies = []
    url = base + "v1" + path + "/publish"

    def drop_reply(route):
        response = route.fetch()
        replies.append(response.status)
        route.abort("failed")

    author.route(url, drop_reply)
    try:
        # Two activations in the same browser turn. Forward the first write to Gateway before losing the response.
        button(author, "發布草稿").evaluate("(control) => { control.click(); control.click(); }")
        expect(author.get_by_role("alert")).to_contain_text("未收到異動結果")
        expect(button(author, "發布草稿")).to_be_disabled()
        assert read(author, base, path)["published_revision"] == 1
        press(button(author, "重新讀取發布狀態"))
        expect(author.get_by_text("版本 1 已發布。", exact=True)).to_be_visible()
        expect(button(author, "發布草稿")).to_have_count(0)
        assert replies == [200], replies
    finally:
        author.unroute(url, drop_reply)
    capture(author.locator(".release-published"), directory, "02-recovered-publication")
    version, = read(author, base, target + "/revisions")["revisions"]
    assert version["published_by"] == actors["author"] and version["review"]["actor_id"] == actors["reviewer"]
    press(button(author, "返回發布草稿"))
    expect(link(author, version["draft_id"])).to_be_focused()
    return version, replies


def seed_second_assignment(author, reviewer, base, project, agent):
    target = f"/admin/workspaces/records/projects/{project}/agents/{agent}"
    created = call(author.context, base, "POST", target + "/drafts", {
        "base_revision": 0,
        "change_reason_code": "wb_second_workspace",
        "settings": {"allow_project_customization": False, "customization": {"domain_instructions": "", "skills": None}},
    }, status=201)
    path = target + "/drafts/" + created["draft_id"]
    proof = draft_action(author, base, path, "preflight", 1)
    draft_action(reviewer, base, path, "approve", proof["draft_version"])
    assert draft_action(author, base, path, "publish", proof["draft_version"])["revision"] == 1


def new_catalog_draft(page, base, catalog, reason):
    page.goto(base + "#" + catalog.removeprefix("/admin/"), wait_until="networkidle")
    press(button(page, "建立變更草稿"))
    textbox(page, "變更原因代碼").fill(reason)


def verify_conflict(author, reviewer, base, catalog):
    new_catalog_draft(author, base, catalog, "wb_concurrent")
    save_draft(author)
    path = draft_path(author, catalog)
    preflight(author, base, path)
    press(button(author, "編輯草稿"))
    local_name = textbox(author, "名稱")
    local_name.fill("瀏覽器保留的治理修改")
    concurrent = call(reviewer.context, base, "PATCH", path, {
        "expected_draft_version": 1, "change_reason_code": "wb_other_editor",
    })
    assert concurrent["draft_version"] == 2 and "preflight" not in concurrent
    error = write(author, base, path, "儲存草稿", status=409, method="PATCH")
    assert error["error"]["code"] == "version_conflict"
    expect(local_name).to_have_value("瀏覽器保留的治理修改")
    press(button(author, "重新讀取發布狀態"))
    expect(heading(author, "本地輸入與最新草稿")).to_be_visible()
    expect(local_name).to_have_value("瀏覽器保留的治理修改")
    saved = write(author, base, path, "儲存草稿", method="PATCH")
    assert saved["draft_version"] == 3 and saved["settings"]["name"] == "瀏覽器保留的治理修改"
    preflight(author, base, path)
    assert draft_action(reviewer, base, path, "approve", 3, status=403)["error"]["code"] == "forbidden"


def lifecycle(page):
    return page.get_by_role("region", name="Agent 生命週期")


def disable_draft(author, base, catalog):
    new_catalog_draft(author, base, catalog, "wb_disable_agent")
    author.get_by_role("checkbox", name="啟用 Agent").uncheck()
    save_draft(author)
    path = draft_path(author, catalog)
    return path, preflight(author, base, path)


def impact_rows(author):
    panel = lifecycle(author)
    press(panel.get_by_text("檢視受影響的 Workspace", exact=True))
    return panel.get_by_role("listitem")


def verify_incomplete_impact(author, base, catalog, path):
    draft_url = base + "v1" + path
    for case in ("unknown", "partial"):
        def alter(route):
            response = route.fetch()
            data = response.json()
            if case == "unknown":
                del data["preflight"]["affected_workspaces"]
            else:
                data["preflight"]["affected_workspaces"].append(data["preflight"]["affected_workspaces"][0])
                del data["preflight"]["workspace_checks"][0]["before"]
                data["preflight"]["workspace_checks"].pop()
            route.fulfill(response=response, json=data)

        author.route(draft_url, alter)
        try:
            author.reload(wait_until="networkidle")
            if case == "unknown":
                expect(lifecycle(author)).to_contain_text("影響範圍未知")
                expect(author.get_by_role("complementary", name="審閱與發布").get_by_text("未知", exact=True)).to_be_visible()
                expect(author.get_by_text("影響 0 個 Project、0 個 Workspace")).to_have_count(0)
            else:
                expect(lifecycle(author)).to_contain_text("2 個受影響的 Workspace")
                rows = impact_rows(author)
                expect(rows).to_have_count(2)
                expect(rows.nth(0)).to_contain_text("停用後 Agent 已停用")
                expect(rows.nth(0)).not_to_contain_text("目前")
                expect(rows.nth(1)).to_contain_text("此 Workspace 未回報檢查結果")
                expect(author.get_by_text("影響 2 個 Project、2 個 Workspace")).to_be_visible()
        finally:
            author.unroute(draft_url, alter)

    versions_url = base + "v1" + catalog + "/revisions"
    unavailable = {"error": {"code": "unavailable", "message": "Synthetic QA read failure"}}
    author.route(versions_url, lambda route: route.fulfill(status=503, json=unavailable))
    try:
        author.reload(wait_until="networkidle")
        expect(lifecycle(author)).to_contain_text("無法讀取停用影響")
        expect(lifecycle(author)).not_to_contain_text("2 個受影響的 Workspace")
    finally:
        author.unroute(versions_url)
    press(button(author, "重試"))
    expect(lifecycle(author)).to_contain_text("2 個受影響的 Workspace")

    preflight_url = draft_url + "/preflight"
    author.route(preflight_url, lambda route: route.fulfill(status=503, json=unavailable))
    try:
        write(author, base, path + "/preflight", "預檢差異", status=503)
        expect(lifecycle(author)).to_contain_text("停用預檢未完成")
        expect(lifecycle(author)).not_to_contain_text("2 個受影響的 Workspace")
    finally:
        author.unroute(preflight_url)
    press(button(author, "重新讀取發布狀態"))
    expect(lifecycle(author)).to_contain_text("停用預檢已過期")
    preflight(author, base, path)
    expect(lifecycle(author)).to_contain_text("2 個受影響的 Workspace")


def allow_candidate(author, base, project, workspace="qa"):
    context = author.context
    path = f"/admin/workspaces/{workspace}/projects/{project}"
    current = read(author, base, path)
    settings = {key: {**current[key], "model_ids": [MODEL, CANDIDATE_MODEL]} for key in ("limits", "policy")}
    call(context, base, "PUT", path + "/policy", {**settings, "expected_version": current["policy_version"]})


def verify_blockers(author, reviewer, base, catalog, project, other, actors, directory):
    allow_candidate(author, base, other, "records")
    new_catalog_draft(author, base, catalog, "wb_candidate_model")
    textbox(author, "模型 ID").fill(CANDIDATE_MODEL)
    save_draft(author)
    url, path = author.url, draft_path(author, catalog)
    blocked = preflight(author, base, path)
    reasons = {check["project_id"]: check["after"]["reason_code"] for check in blocked["workspace_checks"]}
    assert blocked["blocked"] and reasons == {project: "policy_denied", other: "model_not_ready"}
    assert draft_action(reviewer, base, path, "approve", 1, status=409)["error"]["code"] == "invalid_state"
    assert draft_action(author, base, path, "publish", 1, status=409)["error"]["code"] == "invalid_state"
    expect(button(author, "發布草稿")).to_have_count(0)
    expect(author.get_by_text("預檢阻擋發布", exact=True)).to_be_visible()
    checks = author.locator("details").filter(has=author.get_by_text("Workspace 檢查結果", exact=True))
    press(checks.locator("summary"))
    model_link = link(checks, "前往模型設定")
    expect(model_link).to_be_hidden()
    press(button(author, "查看阻擋項目"))
    expect(author.locator(".release-blocked")).to_be_focused()
    expect(model_link).to_be_visible()
    policy_row = checks.get_by_role("listitem").filter(has_text=f"{project}/qa")
    expect(policy_row).to_contain_text("政策未授權")
    press(button(policy_row, "查看模型 ID差異"))
    expect(author.get_by_role("rowheader", name="模型 ID 調整")).to_be_focused()
    capture(author.locator(".release-impact"), directory, "03-blocker-location")
    press(link(policy_row, "前往政策與配額"))
    expect(heading(author, "政策與配額")).to_be_visible()
    author.goto(url, wait_until="networkidle")
    press(model_link)
    expect(heading(author, "模型與憑證")).to_be_visible()

    allow_candidate(author, base, project)
    call(author.context, base, "PUT", f"/admin/providers/{PROVIDER}/models/{CANDIDATE_MODEL}",
         {"enabled": True, "routes": ["node_direct"]})
    author.goto(url, wait_until="networkidle")
    proof = preflight(author, base, path)
    assert not proof["blocked"] and proof["approval_required"] and proof["draft_version"] == 2
    approved = review(reviewer, author, base, path)
    assert approved["draft_version"] == 2

    revoke = f"/admin/actors/{actors['reviewer']}/grant-revocations"
    grant = {"permission": "release.publish", "scope": {}, "reason": "browser-fixture"}
    call(author.context, base, "PUT", revoke, {**grant, "revoked": True}, status=204)
    error = write(author, base, path + "/publish", "發布草稿", status=409)
    assert error["error"]["code"] == "invalid_state"
    press(button(author, "重新讀取發布狀態"))
    expect(button(author, "發布草稿")).to_have_count(0)
    proof = preflight(author, base, path)
    assert proof["draft_version"] == 3
    call(author.context, base, "PUT", revoke, {**grant, "revoked": False}, status=204)
    assert review(reviewer, author, base, path)["draft_version"] == 3
    latest = publish(author, base, path, 2, actors["author"])
    return latest, reasons


def verify_audit(author, base, agent, actors, revisions, directory):
    events = read(author, base, "/admin/audit/events?" + urlencode({"q": agent, "limit": 200}))["events"]
    actions = {"revision.approve", "revision.reject", "revision.publish", "revision.rollback"}
    successful = [event for event in events if event["outcome"] == "ok" and event["action"] in actions]
    assert any(event["action"] == "revision.reject" and event["actor"]["id"] == actors["reviewer"] for event in successful)
    for version in revisions:
        draft = version["draft_id"]
        published, = [event for event in successful if event["draft_id"] == draft and event["action"] in {"revision.publish", "revision.rollback"}]
        assert published["actor"]["id"] == actors["author"]
        for key in ("draft_version", "revision", "change_reason_code"):
            assert published[key] == version[key]
        assert published["scope"] == {key: value for key, value in version["target"].items() if key != "agent_id"}
        assert published.get("previous_revision", 0) == version.get("previous_revision", 0)
        assert published.get("restored_from_revision") == version.get("restored_from_revision")
        approved, = [event for event in successful if event["draft_id"] == draft and event["action"] == "revision.approve"
                     and event["draft_version"] == version["draft_version"]]
        assert approved["actor"]["id"] == version["review"]["actor_id"] == actors["reviewer"]

    press(link(author, "查看發布稽核"))
    expect(heading(author, "發布版本 3")).to_be_visible()
    record = author.get_by_role("region", name="發布紀錄")
    expect(record).to_contain_text(actors["author"])
    expect(record).to_contain_text(actors["reviewer"])
    expect(record).to_contain_text("restore_previous_configuration")
    capture(record, directory, "05-restore-audit")
    return successful


def run(browser, base, project, directory):
    contexts = [browser.new_context(viewport={"width": 1440, "height": 1000}) for _ in range(2)]
    errors = []
    outside = []
    try:
        author, reviewer = [context.new_page() for context in contexts]
        for page in (author, reviewer):
            page.on("pageerror", lambda error: errors.append(str(error)))
            page.on("request", lambda request: outside.append(urlsplit(request.url).hostname)
                    if urlsplit(request.url).scheme in ("http", "https") and urlsplit(request.url).hostname != "127.0.0.1" else None)

        agent, other = f"{project}-agent", f"{project}-other"
        actors = {"author": sign_in(author, base, "platform", "#projects?all=1")}
        project, _, other = create_projects(author, base, project, other)
        actors["reviewer"] = sign_in(reviewer, base, "reviewer", "#company-agents")
        assert actors["author"] != actors["reviewer"]
        catalog = f"/admin/company-agents/{agent}"
        first = create_catalog(author, reviewer, base, agent, actors, directory)
        print("PASS AC-05 named author, self-approval denial, rejection, current-version approval")

        _, empty = disable_draft(author, base, catalog)
        assert empty["affected_workspaces"] == empty["workspace_checks"] == []
        expect(lifecycle(author)).to_contain_text("本次預檢未列出受影響的 Workspace")
        assignment, replies = create_assignment(author, reviewer, base, project, agent, actors, directory)
        seed_second_assignment(author, reviewer, base, other, agent)
        print("PASS AC-06 independent assignment and committed response loss with one write")

        verify_conflict(author, reviewer, base, catalog)
        disable_path, impact = disable_draft(author, base, catalog)
        disable_url = author.url
        scopes = [{"project_id": project, "workspace_id": "qa"}, {"project_id": other, "workspace_id": "records"}]
        assert not impact["blocked"] and impact["affected_workspaces"] == scopes
        for scope, check in zip(scopes, impact["workspace_checks"], strict=True):
            stored = read(author, base, f"/admin/workspaces/{scope['workspace_id']}/projects/{scope['project_id']}/agents/{agent}")
            assert stored["agent"]["enabled"] and (stored["agent"]["revision"], stored["revision"]) == (1, 1)
            assert {key: check[key] for key in scope} == scope
            assert (check["before"]["reason_code"], check["after"]["reason_code"]) == ("ready", "agent_disabled")
        rows = impact_rows(author)
        expect(rows).to_have_count(2)
        for index, scope in enumerate(scopes):
            expect(rows.nth(index)).to_contain_text(f"{scope['project_id']}/{scope['workspace_id']}")
            expect(rows.nth(index)).to_contain_text("目前 就緒 · 停用後 Agent 已停用")
        capture(lifecycle(author), directory, "04-disable-impact")
        verify_incomplete_impact(author, base, catalog, disable_path)

        second, reasons = verify_blockers(author, reviewer, base, catalog, project, other, actors, directory)
        author.goto(disable_url, wait_until="networkidle")
        expect(lifecycle(author)).to_contain_text("草稿基準已過期")
        expect(lifecycle(author)).not_to_contain_text("2 個受影響的 Workspace")
        print("PASS WB-05 real, empty, incomplete, stale and failed disable preflights")

        assignment_target = assignment_path(project, agent)
        stored = read(author, base, assignment_target)
        assert (stored["agent"]["revision"], stored["revision"]) == (2, 1)
        author.goto(base + f"#projects/{project}/agents?workspace_id=qa&agent_id={agent}", wait_until="networkidle")
        inspector = author.locator(".agent-inspector-header")
        expect(inspector.get_by_text("公司 Agent 版本", exact=True).locator("xpath=following-sibling::dd")).to_have_text("2")
        expect(inspector.get_by_text("分配版本", exact=True).locator("xpath=following-sibling::dd")).to_have_text("1")
        author.goto(base + f"#company-agents/{agent}", wait_until="networkidle")
        press(button(author, "從版本 1 建立回復草稿"))
        expect(author.get_by_text("回復自版本 1，發布後會取得新的版本。", exact=True)).to_be_visible()
        restore_path = draft_path(author, catalog)
        draft = read(author, base, restore_path)
        assert (draft["base_revision"], draft["restored_from_revision"], draft["settings"]) == (2, 1, first["settings"])
        proof = preflight(author, base, restore_path)
        assert proof["approval_required"] and not proof["blocked"]
        review(reviewer, author, base, restore_path)
        restored = publish(author, base, restore_path, 3, actors["author"])
        assert restored["restored_from_revision"] == 1 and restored["settings"] == first["settings"]
        assert [version["revision"] for version in read(author, base, catalog + "/revisions")["revisions"]] == [3, 2, 1]
        assert [version["revision"] for version in read(author, base, assignment_target + "/revisions")["revisions"]] == [1]
        audit = verify_audit(author, base, agent, actors, (first, assignment, second, restored), directory)
        assert any(event["action"] == "revision.rollback" and event["draft_id"] == restored["draft_id"] for event in audit)
        assert not errors, errors
        assert not outside, outside
        print("PASS AC-05 blocker location, conflict recovery, revoked approval, named audit and historical restore")
        evidence = {
            "actors": actors, "agent": agent, "assignment_scope": scopes[0], "catalog_revisions": [1, 2, 3],
            "assignment_revisions": [1], "effective_pair_before_restore": [2, 1],
            "publish_responses_forwarded_before_browser_failure": replies, "blocker_reasons": reasons,
            "disable_preflight": {key: impact[key] for key in ("at", "draft_id", "draft_version", "base_revision", "affected_workspaces", "workspace_checks")},
            "additional_disable_cases": ["empty", "unknown", "partial", "history_read_failed", "preflight_failed", "stale_preflight", "stale_base"],
            "audit": audit,
        }
        (directory / "result.json").write_text(json.dumps(evidence, ensure_ascii=False, indent=2) + "\n")
    finally:
        for context in contexts:
            context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--admin-dir", type=Path, default=Path(__file__).resolve().parents[1] / "admin" / "dist")
    parser.add_argument("--browser-channel", default="chrome")
    parser.add_argument("--evidence-dir", type=Path, required=True)
    args = parser.parse_args()
    database_url = os.getenv("GATEWAY_DATABASE_URL")
    database = urlsplit(database_url or "")
    if database.hostname != "127.0.0.1" or not parse_qs(database.query).get("search_path"):
        parser.error("GATEWAY_DATABASE_URL must use a dedicated PostgreSQL schema on 127.0.0.1")
    args.evidence_dir.mkdir(parents=True, exist_ok=True)
    project = "wb-governance-" + uuid4().hex[:8]
    with local_gateway(args.gateway_bin.resolve(), args.admin_dir.resolve(), database_url) as (base, _):
        with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
            run(browser, base, project, args.evidence_dir)
