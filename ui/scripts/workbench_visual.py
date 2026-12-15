"""Capture B/A/C against a throwaway PostgreSQL and the built Gateway UI."""

import argparse
import json
import os
import re
import secrets
import subprocess
from contextlib import contextmanager
from pathlib import Path
from tempfile import TemporaryDirectory
from time import monotonic, sleep
from urllib.parse import parse_qs, urlsplit
from uuid import uuid4

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import (
    CAPABILITY, MODEL, PROVIDER, TOOL, button, call, create_projects, link, preflight, press, publish, save_draft, sign_in, textbox,
)
from enterprise_ldap_fixture import local_gateway
from workbench_acceptance import verify_drilldown, verify_keyboard_shell


PROJECT = "visual-notes"
OTHER = "visual-records"
AGENT = "visual-review"
NODE = "visual-history-node"
NAME = "保單文件核對與繁體中文知識庫長篇摘要助理"
AGENT_API = f"/admin/company-agents/{AGENT}"
VIEWPORT = {"width": 1440, "height": 1300}
ADMIN_DIST = Path(__file__).resolve().parents[1] / "admin" / "dist"


@contextmanager
def isolated_postgres(image):
    password = secrets.token_urlsafe(24)
    name = f"corgi-workbench-visual-{uuid4().hex[:10]}"
    container = subprocess.check_output([
        "docker", "run", "--detach", "--rm", "--pull=never", "--name", name,
        "--publish", "127.0.0.1::5432", "--tmpfs", "/var/lib/postgresql/data:rw,size=256m",
        "--env", "POSTGRES_PASSWORD", "--env", "POSTGRES_DB=workbench_visual", image,
    ], env={**os.environ, "POSTGRES_PASSWORD": password}, text=True).strip()
    try:
        port = subprocess.check_output(["docker", "port", container, "5432/tcp"], text=True).strip().rsplit(":", 1)[1]
        deadline = monotonic() + 30
        while subprocess.run(["docker", "exec", container, "pg_isready", "-q", "-h", "127.0.0.1"],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            if monotonic() >= deadline:
                raise RuntimeError("Temporary PostgreSQL did not become ready")
            sleep(0.25)

        subprocess.run([str(ADMIN_DIST.parents[2] / "scripts/flyway.sh"), "migrate"], check=True, env={
            **os.environ, "FLYWAY_URL": f"jdbc:postgresql://127.0.0.1:{port}/workbench_visual",
            "FLYWAY_USER": "postgres", "FLYWAY_PASSWORD": password,
        })

        def sql(statement):
            subprocess.run(["docker", "exec", "-i", container, "psql", "-Xq", "-v", "ON_ERROR_STOP=1",
                            "-U", "postgres", "-d", "workbench_visual"], input=statement, text=True, check=True)

        yield f"postgres://postgres:{password}@127.0.0.1:{port}/workbench_visual?sslmode=disable", sql
    finally:
        subprocess.run(["docker", "stop", "--time", "2", container], stdout=subprocess.DEVNULL, check=True)


def publish_seed(author, reviewer, base, target, settings):
    draft = call(author.context, base, "POST", target + "/drafts", {
        "base_revision": 0, "change_reason_code": "visual_seed", "settings": settings,
    }, status=201)
    path = f"{target}/drafts/{draft['draft_id']}"
    expected = {"expected_draft_version": draft["draft_version"]}
    proof = call(author.context, base, "POST", path + "/preflight", expected)
    assert not proof["blocked"], "Seed release was blocked"
    expected = {"expected_draft_version": proof["draft_version"]}
    if proof["approval_required"]:
        call(reviewer.context, base, "POST", path + "/approve", expected)
    return call(reviewer.context, base, "POST", path + "/publish", expected)


def seed(browser, base, sql):
    global PROJECT, OTHER, DEMO
    with browser.new_context(viewport=VIEWPORT) as author, browser.new_context(viewport=VIEWPORT) as reviewer:
        platform = author.new_page()
        sign_in(platform, base, "platform", "#projects?all=1")
        review_page = reviewer.new_page()
        sign_in(review_page, base, "reviewer", "#scope")
        PROJECT, DEMO, OTHER = create_projects(platform, base, PROJECT, OTHER)
        call(author, base, "PUT", "/admin/release-governance", {"enabled": False})
        for index in range(1, 19):
            call(author, base, "POST", "/admin/company-agents", {
                "id": f"visual-catalog-{index:02}", "name": f"文件摘要測試 {index:02}", "enabled": index % 3 != 0,
                "capability": CAPABILITY, "model_route": "node_direct", "provider_id": PROVIDER,
                "model_id": MODEL, "model_requests": 1, "pricing": {"kind": "free"},
            }, status=201)
        call(author, base, "PUT", "/admin/release-governance", {"enabled": True})
        settings = {
            "name": NAME, "enabled": True, "capability": CAPABILITY, "model_route": "node_direct",
            "provider_id": PROVIDER, "model_id": MODEL, "model_requests": 2, "tools": [TOOL],
            "harness": "依核准欄位整理文件並標記待人工確認的內容。", "skills": ["qa.review", "qa.export"],
            "pricing": {"kind": "fixed", "amount_minor": 125, "currency": "USD"},
        }
        publish_seed(platform, review_page, base, AGENT_API, settings)
        for workspace, project in (("qa", PROJECT), ("records", OTHER)):
            publish_seed(platform, review_page, base, f"/admin/workspaces/{workspace}/projects/{project}/agents/{AGENT}", {
                "allow_project_customization": True, "customization": {"domain_instructions": "", "skills": None},
            })
        call(author, base, "POST", "/admin/nodes", {
            "id": NODE, "name": "合成歷史節點", "kind": "worker", "mode": "managed", "model_route": "node_direct",
            "pool_id": PROJECT, "capacity": 1, "projects": [{"workspace_id": "qa", "project_id": PROJECT}],
        }, status=201)

    # Historical test rows use the same task and charge tables as the Gateway reads.
    sql("""
        CREATE TEMP TABLE visual_tasks AS
        SELECT 'visual-task-' || n AS id,
            CASE WHEN n % 4 = 0 THEN 'visual-records' ELSE 'visual-notes' END AS project_id,
            CASE WHEN n < 4 THEN 'queued' WHEN n % 5 = 0 THEN 'failed' ELSE 'succeeded' END AS status,
            date_trunc('day', now(), 'UTC') - make_interval(days => CASE WHEN n > 16 THEN 10 ELSE (n % 7) + 1 END)
                + make_interval(mins => n) AS created_at
        FROM generate_series(1, 20) AS fixture(n);
        INSERT INTO gateway_tasks
            (id, project_id, workspace_id, agent_id, status, created_at, updated_at, user_id, capability, tools,
             model_id, model_requests, input, background, policy_version, idempotency_key, request_hash, agent_snapshot)
        SELECT id, project_id, CASE WHEN project_id = 'visual-notes' THEN 'qa' ELSE 'records' END, 'visual-review', status, created_at, created_at, 'visual-fixture-user',
            'notes.summarize', '{}', '', 0, 'null', '', 1, id, ''::bytea,
            '{"agent_id":"visual-review","agent_revision":1,"assignment_revision":1,"model_route":"node_direct"}'::jsonb
        FROM visual_tasks;
        INSERT INTO gateway_task_charges (task_id, amount_minor, currency, charged_at)
        SELECT id, CASE WHEN project_id = 'visual-notes' THEN 125 ELSE 250 END,
            CASE WHEN project_id = 'visual-notes' THEN 'USD' ELSE 'EUR' END, created_at + interval '1 minute'
        FROM visual_tasks WHERE status = 'succeeded';
        INSERT INTO gateway_claim_requests (node_id, request_id, requested_task_id)
        SELECT 'visual-history-node', id, id FROM visual_tasks WHERE status <> 'queued';
        INSERT INTO gateway_attempts
            (id, task_id, node_id, claim_id, lease_version, expires_at, model_version, model_reserved, reclaimed_at,
             pool_id, claimed_at, model_route)
        SELECT id || '-attempt', id, 'visual-history-node', id, 1, created_at + interval '1 minute', 1, 0,
            created_at + interval '1 minute', 'visual-notes',
            CASE WHEN project_id = 'visual-notes' THEN created_at + interval '2 seconds' END, 'node_direct'
        FROM visual_tasks WHERE status <> 'queued';
        UPDATE gateway_tasks SET attempt_id = id || '-attempt' WHERE status <> 'queued';
    """.replace("visual-notes", PROJECT).replace("visual-records", OTHER))


def heading(page, name):
    return page.get_by_role("heading", name=name, exact=True)


def route_query(url):
    return parse_qs(urlsplit(url).fragment.partition("?")[2])


def active_bounds(locator):
    locator.scroll_into_view_if_needed()
    return locator.bounding_box()


def fits(page):
    geometry = page.evaluate("""() => {
      const main = document.querySelector('main');
      const root = document.documentElement;
      return {width: root.clientWidth, bodyOverflow: root.scrollWidth - root.clientWidth,
        mainOverflow: main.scrollWidth - main.clientWidth};
    }""")
    assert max(geometry["bodyOverflow"], geometry["mainOverflow"]) <= 1, geometry
    return geometry


def text_contrast(page):
    result = page.evaluate("""() => {
      const rgba = value => value.match(/[\\d.]+/g).map(Number);
      const mix = (foreground, background) => background.map((value, i) =>
        foreground[i] * (foreground[3] ?? 1) + value * (1 - (foreground[3] ?? 1)));
      const luminance = rgb => rgb.map(channel => channel / 255)
        .map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4)
        .reduce((sum, value, i) => sum + value * [0.2126, 0.7152, 0.0722][i], 0);
      const styles = new Map();
      const style = element => {
        if (!styles.has(element)) styles.set(element, getComputedStyle(element));
        return styles.get(element);
      };
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      let contrast = Infinity;
      let samples = 0;
      let element;
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const parent = node.parentElement;
        if (!node.textContent.trim() || parent.closest('.ag-sr-only, script, style, option, :disabled, [aria-disabled=true]'))
          continue;
        if (!parent.getClientRects().length || style(parent).visibility !== 'visible') continue;
        const range = document.createRange();
        range.selectNodeContents(node);
        if (!range.getClientRects().length) continue;
        const layers = [];
        for (let child = parent; child; child = child.parentElement) {
          const background = rgba(style(child).backgroundColor);
          layers.push(background);
          if ((background[3] ?? 1) === 1) break;
        }
        const background = layers.reverse().reduce((under, layer) => mix(layer, under), [255, 255, 255]);
        const light = [luminance(background), luminance(mix(rgba(style(parent).color), background))];
        const ratio = (Math.max(...light) + 0.05) / (Math.min(...light) + 0.05);
        if (ratio < contrast) {
          contrast = ratio;
          element = parent.localName;
        }
        samples += 1;
      }
      return {contrast, samples, element};
    }""")
    assert result["samples"] > 20 and result["contrast"] >= 4.5, result
    return {key: round(value, 2) if key == "contrast" else value for key, value in result.items()}


def evidence(page, directory, name):
    page.evaluate("document.querySelector('main').scrollTop = 0")
    measurements = {"layout": fits(page), "text": text_contrast(page)}
    page.screenshot(path=directory / name, animations="disabled")
    return measurements


def pause(page):
    # Keep completed interactions on screen long enough to read in the recording.
    page.wait_for_timeout(1450)


def catalog_flow(page, base, width, name=NAME):
    page.goto(base + "#company-agents")
    search = page.get_by_role("searchbox", name="搜尋目錄 Agent")
    search.fill("合成無結果")
    expect(heading(page, "找不到符合條件的 Agent")).to_be_visible()
    press(button(page, "清除條件"))
    expect(search).to_be_focused()
    search.fill("文件")
    status = page.get_by_role("combobox", name="狀態", exact=True)
    status.select_option("enabled")
    press(button(page, "Agent 名稱"))
    expect(page.get_by_role("columnheader", name="Agent 名稱")).to_have_attribute("aria-sort", "descending")
    press(button(page, "Agent 名稱"))
    row = link(page, name)
    row.scroll_into_view_if_needed()
    scroll = page.locator(".agent-workbench-scroll")
    position = scroll.evaluate("element => element.scrollTop")
    assert position > 0
    press(row)
    detail = heading(page, name)
    expect(detail).to_be_focused()
    expect(heading(page, "生效 Agent")).to_be_visible()
    expect(search).to_be_hidden()
    navigation = page.get_by_role("navigation", name="Agent 詳情分頁")
    expect(navigation.get_by_role("link", name="Agent 設定")).to_have_attribute("aria-current", "page")
    press(link(page, "查看版本與草稿"))
    expect(heading(page, "公司 Agent 發布")).to_be_visible()
    page.go_back()
    press(link(page, "返回公司 Agent 目錄"))
    expect(row).to_be_focused()
    expect(search).to_have_value("文件")
    expect(status).to_have_value("enabled")
    assert abs(scroll.evaluate("element => element.scrollTop") - position) <= 1
    press(row)
    expect(detail).to_be_focused()


def overview_flow(page, base, directory):
    context = page.context
    expect(heading(page, "任務使用趨勢")).to_be_visible()
    assert page.get_by_text("本機 E0 預覽", exact=True).count() == 0
    report = call(context, base, "GET", "/admin/statistics")
    now, previous = report["current"], report["previous"]
    assert [now["tasks"]["task_count"], previous["tasks"]["task_count"]] == [16, 4]
    assert now["tasks"]["active_workspaces"] == 2
    assert now["tasks"]["first_wait"] == {"p95_ms": 2000, "sample_count": 9, "missing_sample_count": 4}
    assert {cost["currency"] for cost in now["costs"]} == {"USD", "EUR"}
    screenshot = evidence(page, directory, "02-a-overview.png")
    pause(page)
    daily = page.get_by_text("檢視每日任務量資料", exact=True)
    press(daily)
    dates = page.get_by_role("table", name="本期每日任務量（UTC）", exact=True)
    expect(dates.get_by_role("row")).to_have_count(8)
    pause(page)
    press(daily)
    verify_drilldown(page, argparse.Namespace(
        mode="live", url=base, project_id=PROJECT, workspace_id="qa", agent_id=AGENT,
    ))
    pause(page)

    cost = page.get_by_role("link", name=re.compile(r"^檢視 .*明細（USD"))
    expect(cost).to_have_count(1)
    with page.expect_response(lambda response: "/v1/admin/costs?" in response.url) as routed:
        press(cost)
    assert routed.value.ok
    query = route_query(page.url)
    sent = parse_qs(urlsplit(routed.value.url).query)
    for key in ("project_id", "workspace_id", "agent_id", "currency", "source", "at_basis"):
        assert query[key] == sent[key], (key, query.get(key), sent.get(key))
    assert query["currency"] == ["USD"] and query["agent_id"] == [AGENT]
    assert query["source"] == ["task_fee"] and query["at_basis"] == ["charged"]
    for field in ("from", "before"):
        assert query[field] == sent[field]
    expect(page.get_by_role("table", name="逐筆成本明細")).to_be_visible()
    pause(page)
    press(link(page, "返回公司概況"))
    expect(cost).to_be_focused()
    return {"screenshot": screenshot, "current_tasks": 16, "previous_tasks": 4, "active_workspaces": 2,
            "first_wait": now["tasks"]["first_wait"], "currencies": ["EUR", "USD"],
            "task_and_cost_drilldown": True}


def other_actor(page, base, account):
    press(page.locator(".admin-account > summary"))
    press(button(page, "登出"))
    expect(button(page, "使用企業帳號登入")).to_be_visible()
    fragment = "#" + urlsplit(page.url).fragment
    return sign_in(page, base, account, fragment)


def verify_release_record(page, base, target, expected_revision, reviewer):
    versions = call(page.context, base, "GET", target + "/revisions")["revisions"]
    version = versions[0]
    assert version["revision"] == expected_revision
    assert version["published_by"] == reviewer and version["review"]["actor_id"] == reviewer
    press(link(page, "查看發布稽核"))
    expect(heading(page, "發布紀錄")).to_be_visible()
    expect(page.get_by_role("region", name="發布紀錄", exact=True)).to_contain_text(reviewer)
    pause(page)


def publish_journey(page, base, directory):
    author = sign_in(page, base, "platform", "#overview")
    results = {"A": overview_flow(page, base, directory)}
    catalog_flow(page, base, 1440)
    results["B"] = evidence(page, directory, "01-b-workbench.png")
    pause(page)
    press(link(page, "查看版本與草稿"))
    press(button(page, "建立變更草稿"))
    textbox(page, "名稱").fill(NAME + "（第二版）")
    textbox(page, "變更原因代碼").fill("visual_rate_update")
    textbox(page, "金額（主要貨幣單位）").fill("1.90")
    draft_id = save_draft(page)
    preflight(page)
    expect(button(page, "核准草稿")).to_have_count(0)
    expect(page.get_by_text("此草稿須由未參與編輯的另一位具名管理者審查。")).to_be_visible()
    pause(page)
    draft_route = "#" + urlsplit(page.url).fragment
    reviewer = other_actor(page, base, "reviewer")
    assert reviewer != author
    expect(page).to_have_url(base + draft_route)
    approval = button(page, "核准草稿")
    expect(approval).to_be_enabled()
    expect(page.get_by_role("table", name="草稿結構化差異")).to_contain_text("190")
    expect(heading(page, "生效 Agent")).to_have_count(0)
    results["C"] = evidence(page, directory, "03-c-release.png")
    decision = approval.bounding_box()
    assert decision["y"] + decision["height"] <= 1080, decision
    assert page.locator(".release-comparison-header").bounding_box()["y"] < decision["y"]
    pause(page)
    press(approval)
    expect(page.get_by_text("已核准這個草稿版本。")).to_be_visible()
    pause(page)
    publish(page)
    expect(page.get_by_text("版本 2 已發布。")).to_be_visible()
    pause(page)
    verify_release_record(page, base, AGENT_API, 2, reviewer)

    assignment_path = f"/admin/workspaces/demo/projects/{DEMO}/agents/{AGENT}"
    page.goto(base + f"#projects/{DEMO}/agents?workspace_id=demo")
    expect(page.get_by_label("目前 Workspace")).to_have_value("demo")
    press(button(page, "分配公司 Agent"))
    textbox(page, "公司 Agent ID").fill(AGENT)
    press(button(page, "開啟分配草稿"))
    press(button(page, "建立變更草稿"))
    textbox(page, "變更原因代碼").fill("visual_workspace_rollout")
    press(page.get_by_role("checkbox", name="允許 Project 自訂"), "Space")
    save_draft(page)
    preflight(page)
    pause(page)
    assert other_actor(page, base, "platform") == author
    press(button(page, "核准草稿"))
    expect(page.get_by_text("已核准這個草稿版本。")).to_be_visible()
    publish(page)
    expect(page.get_by_text("版本 1 已發布。")).to_be_visible()
    pause(page)
    verify_release_record(page, base, assignment_path, 1, author)
    stored = call(page.context, base, "GET", assignment_path)
    assert stored["revision"] == 1 and stored["agent"]["revision"] == 2
    assert stored["allow_project_customization"] and stored["customization"]["skills"] is None
    page.goto(base + f"#projects/{DEMO}/agents?workspace_id=demo&agent_id={AGENT}")
    expect(heading(page, "生效分配")).to_be_visible()
    expect(page.get_by_role("region", name="Skill", exact=True)).to_contain_text("沿用平台 Skill")
    pause(page)
    results["C"].update({"draft": draft_id, "approval_button_bottom_css_px": round(decision["y"] + decision["height"]),
                         "company_revision": 2, "assignment_revision": 1, "company_audit": True,
                         "assignment_audit": True, "two_named_admins": True})
    return results


def overview_states(browser, base):
    endpoint = "**/v1/admin/statistics?*"
    scoped = f"#overview?project_id={OTHER}&workspace_id=records"
    with browser.new_context(viewport=VIEWPORT) as context:
        page = context.new_page()
        sign_in(page, base, "platform", scoped)
        kpi = page.locator(".overview-kpis > div").last
        ranking = page.locator(".overview-ranking tbody tr").first

        def missing_wait():
            expect(kpi.locator(".overview-kpi-value")).to_have_text("未知")
            expect(kpi).to_contain_text("0 筆有效樣本 · 4 筆缺時間")
            expect(kpi).to_contain_text("前期 未知 · 0 筆有效樣本 · 1 筆缺時間")
            expect(ranking.get_by_text("未知", exact=True)).to_be_visible()

        missing_wait()

        def partial(route):
            response = route.fetch()
            data = response.json()
            for period in ("current", "previous"):
                wait = data[period]["tasks"]["first_wait"]
                assert wait["p95_ms"] is None and not wait["sample_count"] and wait["missing_sample_count"] > 0
                assert data[period]["availability"]["first_wait"] == "unavailable"
                data[period]["availability"]["first_wait"] = "partial"
            route.fulfill(response=response, json=data)

        # Exercise inconsistent availability metadata without replacing sample counts from the Gateway.
        page.route(endpoint, partial)
        page.reload(wait_until="domcontentloaded")
        missing_wait()
        page.unroute(endpoint)

        empty = f"#overview?project_id={DEMO}&workspace_id=demo"
        page.goto(base + empty)
        expect(heading(page, "此範圍與期間沒有可列出的 Agent 任務")).to_be_visible()
        expect(kpi.locator(".overview-kpi-value")).to_have_text("尚無樣本")
        expect(page.get_by_text("尚無完成任務", exact=True)).to_be_visible()
        expect(page.get_by_text(re.compile("無比較基準")).first).to_be_visible()

        # Hold one scoped read until the UI displays its loading state.
        def verify_loading(route):
            expect(page.get_by_text("正在載入公司概況…", exact=True)).to_be_visible()
            expect(kpi).to_have_count(0)
            route.continue_()

        page.route(endpoint, verify_loading, times=1)
        with page.expect_response(lambda response: "/v1/admin/statistics?" in response.url and response.ok):
            page.goto(base + scoped)
        missing_wait()

        old_time = page.locator(".overview-context time").get_attribute("datetime")
        page.route(endpoint, lambda route: route.fulfill(status=503, json={"error": {"code": "unavailable"}}))
        press(button(page, "重新整理"))
        expect(page.get_by_text("目前顯示上次成功取得的同範圍資料。")).to_be_visible()
        expect(page.locator(".overview-context time")).to_have_attribute("datetime", old_time)
        page.unroute(endpoint)
        press(button(page, "重試"))
        expect(page.get_by_role("alert")).to_have_count(0)
        missing_wait()

        page.route(endpoint, lambda route: route.fulfill(status=501))
        page.reload(wait_until="domcontentloaded")
        expect(heading(page, "此 Gateway 尚未提供營運統計")).to_be_visible()
        expect(kpi).to_have_count(0)
    with browser.new_context() as context:
        page = context.new_page()
        sign_in(page, base, "operator", f"#tasks?project_id={PROJECT}&workspace_id=qa")
        call(context, base, "GET", "/admin/statistics", status=403)
        expect(link(page, "公司概況")).to_have_count(0)
    return {"missing_current": 4, "missing_previous": 1, "live_403": True, "empty": True,
            "injected_partial_metadata": True, "injected_501_503_and_delayed_read": True}


def release_edge_cases(browser, base):
    with browser.new_context(viewport=VIEWPORT) as context, browser.new_context() as other:
        page = context.new_page()
        target = f"#company-agents/{AGENT}"
        sign_in(page, base, "platform", target)
        sign_in(other.new_page(), base, "reviewer", "#scope")
        press(button(page, "建立變更草稿"))
        textbox(page, "變更原因代碼").fill("visual_blocked_model")
        textbox(page, "模型 ID").fill("not-configured-for-visual-fixture")
        draft = save_draft(page)
        preflight(page)
        press(button(page, "查看阻擋項目"))
        expect(page.locator(".release-blocked")).to_be_focused()
        expect(button(page, "發布草稿")).to_have_count(0)
        press(button(page, "查看模型 ID差異").first)
        expect(page.get_by_role("rowheader", name=re.compile(r"^模型 ID"))).to_be_focused()

        press(button(page, "編輯草稿"))
        name = textbox(page, "名稱")
        name.fill(NAME + "（尚未儲存）")
        path = AGENT_API + f"/drafts/{draft}"
        current = call(context, base, "GET", path)
        changed = call(other, base, "PATCH", path, {
            "expected_draft_version": current["draft_version"], "change_reason_code": "visual_concurrent_edit",
        })
        assert changed["draft_version"] == current["draft_version"] + 1
        with page.expect_response(lambda response: response.request.method == "PATCH" and path in response.url) as conflict:
            press(button(page, "儲存草稿"))
        assert conflict.value.status == 409
        expect(page.get_by_role("alert")).to_contain_text("版本已變更")
        expect(name).to_have_value(NAME + "（尚未儲存）")
        press(button(page, "重新讀取發布狀態"))
        expect(heading(page, "本地輸入與最新草稿")).to_be_visible()
        expect(name).to_have_value(NAME + "（尚未儲存）")
        return f"{target}?draft_id={draft}"


def field_boxes(first, second, stacked=False):
    a = active_bounds(first)
    b = second.bounding_box()
    assert min(a["height"], b["height"]) >= 44, (a, b)
    if stacked:
        assert abs(a["x"] - b["x"]) <= 1 and b["y"] >= a["y"] + a["height"], (a, b)
    else:
        assert abs(a["y"] - b["y"]) <= 1 and abs(a["height"] - b["height"]) <= 1, (a, b)
    return [a["height"], b["height"]]


def verify_form(page, base, touch):
    page.goto(base + "#company-agents?create=1")
    route = page.get_by_role("combobox", name="模型路由", exact=True)
    model = textbox(page, "模型 ID")
    requests = textbox(page, "每件任務模型請求上限")
    price = page.get_by_role("combobox", name="計價方式", exact=True)
    picker = {}
    if touch:
        assert route.evaluate("el => getComputedStyle(el).appearance") == "none"
        route.select_option("node_direct")
        price.select_option("fixed")
    else:
        active_bounds(route)
        route.evaluate("el => el.scrollIntoView({block: 'center'})")
        expect(route).to_have_value("none")
        assert route.evaluate("el => getComputedStyle(el).appearance") == "base-select"
        first_option = page.locator('select[name="model_route"] option').first
        opened = page.locator('select[name="model_route"]:open')
        route.press("Space")
        expect(opened).to_be_visible()
        trigger = route.bounding_box()
        option = first_option.bounding_box()
        menu_width = route.evaluate("el => parseFloat(getComputedStyle(el, '::picker(select)').width)")
        assert option["y"] >= trigger["y"] + trigger["height"] and abs(menu_width - trigger["width"]) <= 1, (
            trigger, option, menu_width)
        page.keyboard.press("ArrowDown")
        page.keyboard.press("Escape")
        expect(route).to_be_focused()
        expect(route).to_have_value("none")

        viewport = page.viewport_size
        page.evaluate("document.querySelector('main').scrollTop = 0")
        trigger_at_top = route.bounding_box()
        page.set_viewport_size({**viewport, "height": round(trigger_at_top["y"] + trigger_at_top["height"] + 8)})
        route.press("Space")
        expect(opened).to_be_visible()
        trigger_above = route.bounding_box()
        assert first_option.bounding_box()["y"] < trigger_above["y"], trigger_above
        page.keyboard.press("Escape")
        page.set_viewport_size(viewport)
        route.evaluate("el => el.scrollIntoView({block: 'center'})")
        route.press("Space")
        page.keyboard.press("ArrowDown")
        page.keyboard.press("ArrowDown")
        page.keyboard.press("Enter")
        expect(route).to_have_value("node_direct")
        price.select_option("fixed")
        page.emulate_media(forced_colors="active")
        assert route.evaluate("el => getComputedStyle(el).appearance") == "auto"
        assert route.evaluate("el => getComputedStyle(el).backgroundImage") == "none"
        page.emulate_media(forced_colors="none")
        picker = {"width_delta_css_px": round(abs(menu_width - trigger["width"]), 2), "flipped_up": True,
                  "keyboard_confirm_and_cancel": True, "forced_colors_native_arrow": True}

    currency = textbox(page, "幣別")
    amount = textbox(page, "金額（主要貨幣單位）")
    currency.fill("JPY")
    expect(amount).to_have_attribute("pattern", "[0-9]+")
    currency.fill("USD")
    checkbox = page.get_by_role("checkbox", name="啟用 Agent")
    assert checkbox.bounding_box()["width"] == checkbox.bounding_box()["height"] == 20
    assert checkbox.locator("..").bounding_box()["height"] >= 44
    return {"model_heights": field_boxes(model, requests, stacked=touch),
            "price_heights": field_boxes(currency, amount, stacked=touch), "desktop_picker": picker}


def reflow(page, base, fragment, stacked):
    page.goto(base + fragment)
    preflight(page)
    expect(heading(page, "預檢差異")).to_be_visible()
    row = page.get_by_role("table", name="草稿結構化差異").get_by_role("row").filter(has_text="模型 ID")
    before, after = row.get_by_role("cell").all()
    if stacked:
        assert before.bounding_box()["y"] < after.bounding_box()["y"]
        expect(before.get_by_text("目前", exact=True)).to_be_visible()
        expect(after.get_by_text("草稿", exact=True)).to_be_visible()
    else:
        assert before.bounding_box()["y"] == after.bounding_box()["y"]
    press(button(page, "查看阻擋項目"))
    expect(page.locator(".release-blocked")).to_be_focused()
    return fits(page)


def zoom_check(playwright, base, fragment, executable):
    with TemporaryDirectory(prefix="corgi-workbench-zoom-") as directory:
        extension = Path(directory) / "extension"
        extension.mkdir()
        (extension / "manifest.json").write_text(json.dumps({
            "manifest_version": 3, "name": "Workbench zoom check", "version": "1.0",
            "background": {"service_worker": "worker.js"},
        }))
        (extension / "worker.js").write_text("chrome.runtime.onInstalled.addListener(() => {});\n")
        with playwright.chromium.launch_persistent_context(
            Path(directory) / "profile", channel="chromium", executable_path=executable,
            viewport=VIEWPORT, device_scale_factor=1,
            args=[f"--disable-extensions-except={extension}", f"--load-extension={extension}"],
        ) as context:
            page = context.pages[0]
            sign_in(page, base, "platform", fragment)
            worker = context.service_workers[0] if context.service_workers else context.wait_for_event("serviceworker", timeout=7000)
            zoom = worker.evaluate("""async () => {
              const [tab] = await chrome.tabs.query({active: true, currentWindow: true});
              await chrome.tabs.setZoom(tab.id, 2);
              return await chrome.tabs.getZoom(tab.id);
            }""")
            assert zoom == 2
            page.wait_for_function("window.innerWidth === 720 && window.devicePixelRatio === 2")
            geometry = reflow(page, base, fragment, stacked=False)
            assert geometry["width"] == 720
            assert page.locator(".release-decision").bounding_box()["y"] > page.locator(".release-comparison").bounding_box()["y"]
            return {"browser_zoom": zoom, **geometry}


def other_sizes(browser, base, fragment):
    results = {}
    for width, height in ((1280, 900), (390, 844)):
        touch = width == 390
        with browser.new_context(viewport={"width": width, "height": height}, has_touch=touch, is_mobile=touch) as context:
            page = context.new_page()
            sign_in(page, base, "platform", "#overview")
            verify_keyboard_shell(page, width)
            expect(heading(page, "任務使用趨勢")).to_be_visible()
            overview = fits(page)
            if touch:
                menu = button(page, "導覽")
                menu.tap()
                expect(menu).to_have_attribute("aria-expanded", "true")
                link(page, "公司概況").tap()
                expect(menu).to_have_attribute("aria-expanded", "false")
                for control in [menu, page.locator(".admin-account > summary"),
                                page.get_by_label("目前 Project"), page.get_by_text("檢視每日任務量資料", exact=True)]:
                    size = active_bounds(control)
                    assert min(size["height"], size["width"]) >= 44, size
            catalog_flow(page, base, width, NAME + "（第二版）")
            workbench = fits(page)
            form = verify_form(page, base, touch)
            release = reflow(page, base, fragment, stacked=touch)
            results[str(width)] = {"A": overview, "B": workbench, "C": release, "form": form}
    return results


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--admin-dir", type=Path, default=ADMIN_DIST)
    parser.add_argument("--artifacts", type=Path, required=True)
    parser.add_argument("--chromium-path", type=Path)
    parser.add_argument("--postgres-image", default="postgres:17-alpine")
    args = parser.parse_args()
    args.artifacts.mkdir(parents=True, exist_ok=True)
    for name in ("GATEWAY_METRICS_ADDR", "GATEWAY_METRICS_TOKEN"):
        os.environ.pop(name, None)
    with isolated_postgres(args.postgres_image) as (dsn, sql), local_gateway(
        args.gateway_bin.resolve(), args.admin_dir.resolve(), dsn,
    ) as (base, _), sync_playwright() as playwright, playwright.chromium.launch(
        channel="chromium", executable_path=args.chromium_path,
    ) as browser:
        seed(browser, base, sql)
        with TemporaryDirectory(prefix="corgi-workbench-video-") as videos:
            with browser.new_context(viewport=VIEWPORT, record_video_dir=videos, record_video_size=VIEWPORT) as context:
                page = context.new_page()
                errors = []
                page.on("pageerror", lambda _: errors.append("Unexpected browser error"))
                results = publish_journey(page, base, args.artifacts)
                assert not errors, errors
                video = page.video
            video.save_as(args.artifacts / "workbench-journey.webm")
        states = overview_states(browser, base)
        fragment = release_edge_cases(browser, base)
        sizes = other_sizes(browser, base, fragment)
        zoom = zoom_check(playwright, base, fragment, args.chromium_path)
        report = {"browser": f"Chromium {browser.version}", "viewport": VIEWPORT, **results,
                  "overview_states": states, "release_blocked_and_conflict": True, "sizes": sizes, "zoom": zoom}
        (args.artifacts / "checks.json").write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
        print("B/A/C live browser journey passed.")


if __name__ == "__main__":
    main()
