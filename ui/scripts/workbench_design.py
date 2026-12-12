"""Check the remaining B/A/C design details on an isolated Gateway."""

import argparse
import json
import os
import re
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from enterprise_ea8 import button, call, link, preflight, press, save_draft, sign_in, textbox
from enterprise_ldap_fixture import local_gateway
from workbench_visual import ADMIN_DIST, AGENT, NAME, OTHER, PROJECT, heading, isolated_postgres, route_query, seed


DESKTOP = {"width": 1440, "height": 900}
WORKSPACE = "qa"
QUEUE_REASON = "等候符合 Project 授權和能力需求的節點。"


def css(locator, *names):
    return locator.evaluate("""(element, names) => {
      const style = getComputedStyle(element);
      return names.map(name => style.getPropertyValue(name));
    }""", list(names))


def seed_budget(context, base, sql):
    call(context, base, "PUT", f"/admin/workspaces/qa/projects/{PROJECT}/cost-budgets/USD", {
        "expected_version": 0, "period": "day", "mode": "shadow", "warning_micros": "100", "limit_micros": "1000",
    })
    sql("""
        INSERT INTO gateway_model_calls (attempt_id, request_id, request_hash, status)
        VALUES ('visual-task-6-attempt', 'workbench-budget', ''::bytea, 'succeeded');
        INSERT INTO gateway_model_ledger
            (attempt_id, request_id, route_attempt, route_key, workspace_id, project_id, provider_id, model_id, model_version, model_route,
             reserved_at, period_start, period_end, currency, price_snapshot, reserved_cost_micros,
             state, outcome, reason_code, estimated_cost_micros)
        SELECT a.id, 'workbench-budget', 1, 'primary', t.workspace_id, t.project_id, 'ea8-provider', 'ea8-assistant', 1, 'node_direct',
            now(), date_trunc('day', now(), 'UTC'), date_trunc('day', now(), 'UTC') + interval '1 day',
            'USD', '{}', 200, 'settled', 'succeeded', '', 150
        FROM gateway_attempts a JOIN gateway_tasks t ON a.task_id = t.id
        WHERE a.id = 'visual-task-6-attempt';
    """)


def verify_account(page, actor, role):
    account = page.locator(".admin-account")
    summary = account.locator("summary")
    panel = account.locator(".admin-account-panel")
    expect(panel).to_be_hidden()
    press(summary)
    expect(panel.get_by_text(role, exact=True)).to_be_visible()
    expect(panel.get_by_text(actor, exact=True)).to_be_visible()
    expect(panel.locator("dd")).to_have_text(re.compile(r"^127\.0\.0\.1:\d+/corgi/$"))
    page.keyboard.press("Tab")
    expect(button(panel, "登出")).to_be_focused()
    box = panel.bounding_box()
    assert 0 <= box["x"] and box["x"] + box["width"] <= page.viewport_size["width"], box
    page.keyboard.press("Escape")
    expect(summary).to_be_focused()
    expect(panel).to_be_hidden()


def verify_scope(page):
    project = page.get_by_label("目前 Project", exact=True)
    workspace = page.get_by_label("目前 Workspace", exact=True)
    context = page.locator(".overview-context")
    expect(project).to_have_value("")
    expect(workspace).to_have_value("")
    expect(context).to_contain_text("全部已授權範圍")
    project.select_option(PROJECT)
    expect(workspace).to_be_enabled()
    expect(context).to_contain_text(f"範圍 {PROJECT}")
    workspace.select_option(WORKSPACE)
    expect(context).to_contain_text(f"{PROJECT}／{WORKSPACE}")
    expect(workspace).to_have_value(WORKSPACE)
    expect(page.locator(".overview-pending")).not_to_contain_text("達警示門檻")
    project.select_option(OTHER)
    expect(context).to_contain_text(f"範圍 {OTHER}")
    expect(workspace).to_have_value("")
    expect(heading(page, "需要處理")).to_have_count(0)
    project.select_option(PROJECT)
    expect(context).to_contain_text(f"範圍 {PROJECT}")


def with_poll(page, endpoint):
    return page.expect_response(
        lambda response: response.request.method == "GET" and urlsplit(response.url).path.endswith(f"/v1/admin/{endpoint}"),
        timeout=9000,
    )


def pending_and_task_poll(page, base, sql):
    panel = page.get_by_role("region", name="需要處理", exact=True)
    budget = panel.get_by_role("link", name=f"查閱 {PROJECT} 的 USD 預算", exact=True)
    expect(panel).to_contain_text("達警示門檻")
    expect(panel).to_contain_text("預算當期")
    expect(panel).to_contain_text("最久已排隊")
    with with_poll(page, "costs") as requested:
        press(budget)
    assert requested.value.ok
    filters = parse_qs(urlsplit(requested.value.url).query)
    assert filters["project_id"] == [PROJECT] and filters["currency"] == ["USD"]
    expect(page.get_by_role("table", name="目前 Project 預算與警示")).to_contain_text("達警示門檻")
    press(link(page, "返回公司概況"))
    expect(budget).to_be_focused()

    queue = panel.get_by_role("link", name="檢視 3 件排隊中的任務", exact=True)
    route = route_query(queue.get_attribute("href"))
    with with_poll(page, "tasks") as requested:
        press(queue)
    assert requested.value.ok
    filters = parse_qs(urlsplit(requested.value.url).query)
    assert filters["status"] == ["queued"] and filters["view"] == ["statistics"]
    for key in ("project_id", "from", "before"):
        assert filters[key] == route[key], key
    tasks = page.get_by_role("table", name="Agent 任務清單")
    row = tasks.get_by_role("row").filter(has=page.get_by_text("visual-task-1", exact=True))
    expect(row).to_contain_text(QUEUE_REASON)
    focused = row.get_by_role("link")
    stamp = row.locator("time")
    old_stamp = stamp.get_attribute("datetime")
    focused.focus()
    original = focused.element_handle()
    with with_poll(page, "tasks") as tick:
        sql("UPDATE gateway_tasks SET updated_at = updated_at + interval '5 seconds' WHERE id = 'visual-task-1';")
    assert tick.value.ok
    expect(stamp).not_to_have_attribute("datetime", old_stamp)
    assert original.evaluate("node => node === document.activeElement")
    press(link(page, "返回公司概況"))
    expect(queue).to_be_focused()


def workbench_measurements(page, base, verify_interactions):
    page.goto(base + "#company-agents")
    row = link(page, NAME)
    revision = css(row.locator("xpath=ancestor::tr").locator(".agent-workbench-revision"),
                   "text-align", "font-variant-numeric", "font-size")
    press(row)
    expect(heading(page, NAME)).to_be_focused()
    if verify_interactions:
        with with_poll(page, "session") as tick:
            expect(row).to_be_hidden()
        assert tick.value.ok and tick.value.finished() is None
        page.evaluate("() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))")
        expect(heading(page, NAME)).to_be_focused()
        expect(row).to_be_hidden()
    return {
        "B typography": [css(heading(page, NAME), "font-size")[0],
                         css(page.locator(".agent-workbench-scroll"), "font-size")[0]],
        "B spacing": css(page.locator(".agent-workbench-layout"), "column-gap"),
        "B revision": revision,
    }


def release_measurements(page):
    press(link(page, "查看版本與草稿"))
    press(button(page, "建立變更草稿"))
    textbox(page, "變更原因代碼").fill("visual_numeric_comparison")
    textbox(page, "每件任務模型請求上限").fill("3")
    textbox(page, "金額（主要貨幣單位）").fill("1.90")
    save_draft(page)
    preflight(page)
    measurements = {
        "C typography": [css(heading(page, label), "font-size")[0] for label in ("預檢差異", "審閱與發布")],
        "C spacing": css(page.locator(".release-review"), "column-gap")
                     + css(page.locator(".release-preflight"), "padding-inline-start", "row-gap", "border-radius"),
    }
    def cells(label):
        return page.get_by_role("row").filter(has=page.get_by_role("rowheader", name=re.compile(f"^{label}"))).get_by_role("cell")

    for label, key in (("模型請求上限", "C request count"), ("費率金額", "C fee")):
        measurements[key] = [css(cell, "text-align", "font-variant-numeric", "font-size") for cell in cells(label).all()]

    page.set_viewport_size({"width": 390, "height": 844})
    before, after = cells("費率金額").all()
    assert before.bounding_box()["y"] < after.bounding_box()["y"]
    for cell, label in ((before, "目前"), (after, "草稿")):
        caption = cell.get_by_text(label, exact=True)
        expect(caption).to_be_visible()
        assert css(caption, "text-align") == ["start"]
    measurements["C narrow comparison labels"] = ["目前", "草稿"]
    return measurements


def audit(browser, base, sql, verify_interactions):
    with browser.new_context(viewport=DESKTOP) as admin:
        page = admin.new_page()
        fragment = "#overview" if verify_interactions else f"#overview?project_id={PROJECT}"
        actor = sign_in(page, base, "platform", fragment)
        seed_budget(admin, base, sql)
        press(button(page, "重新整理"))
        expect(page.get_by_role("table", name="目前 Project 預算與警示")).to_be_visible()
        if verify_interactions:
            verify_account(page, actor, "平台管理者")
            verify_scope(page)
        a = {
            "body": css(page.locator(".admin-shell"), "font-size", "line-height"),
            "font": css(page.locator(".admin-shell"), "font-family")[0].replace('"', ""),
            "frame spacing": css(page.locator(".ag-console-content"), "padding-inline-start", "row-gap"),
            "A typography": [css(heading(page, "公司概況"), "font-size")[0],
                             css(heading(page, "任務使用趨勢"), "font-size")[0],
                             css(page.locator(".overview-context"), "font-size")[0],
                             css(page.locator(".overview-kpi-value").first, "font-size")[0]],
            "A spacing": css(page.locator(".overview-trend-row"), "column-gap"),
            "A ranking": css(page.locator(".overview-ranking td").first, "text-align", "font-variant-numeric", "font-size"),
            "A budget": [css(cell, "text-align", "font-variant-numeric")
                         for cell in page.locator(".overview-budget tbody td:nth-child(n+4)").all()],
        }
        if verify_interactions:
            pending_and_task_poll(page, base, sql)
        b = workbench_measurements(page, base, verify_interactions)
        c = release_measurements(page)
    results = {**a, **b, **c}
    if not verify_interactions:
        return results
    with browser.new_context(viewport={"width": 390, "height": 844}, has_touch=True, is_mobile=True) as narrow:
        page = narrow.new_page()
        actor = sign_in(page, base, "project", f"#overview?project_id={PROJECT}&workspace_id={WORKSPACE}")
        verify_account(page, actor, "Project 管理者")
        expect(page.get_by_label("目前 Project")).to_have_value(PROJECT)
        expect(page.get_by_label("目前 Workspace")).to_have_value(WORKSPACE)
        expect(page.get_by_label("目前 Project").locator(f'option[value="{OTHER}"]')).to_have_count(0)
        expect(page.locator(".overview-pending a")).to_have_count(1)
        expect(page.locator(".overview-pending")).not_to_contain_text("達警示門檻")
    return {**results, "scope and drawer widths": [1440, 390], "polling": ["session", "tasks"],
            "pending drilldowns": ["queued with live reason", "scoped budget alert"]}


def ranking_pagination(browser, base, sql):
    # Fifty-three single-task Agents in the target scope and one each outside its Project and Workspace.
    sql("""
        INSERT INTO gateway_tasks
            (id, project_id, workspace_id, agent_id, status, created_at, updated_at, user_id, capability, tools,
             model_id, model_requests, input, background, policy_version, idempotency_key, request_hash, agent_snapshot)
        SELECT 'rank-check-' || n, CASE WHEN n = 55 THEN 'visual-records' ELSE 'visual-notes' END,
            CASE WHEN n = 54 THEN 'demo' ELSE 'qa' END, agent, 'succeeded', timestamp_utc, timestamp_utc,
            'visual-fixture-user', 'notes.summarize', '{}', '', 0, 'null', '', 1, 'rank-check-' || n,
            ''::bytea, jsonb_build_object('agent_id', agent, 'model_route', 'none')
        FROM generate_series(1, 55) AS fixture(n)
        CROSS JOIN LATERAL (SELECT 'rank-check-agent-' || lpad(n::text, 2, '0') AS agent,
            date_trunc('day', now(), 'UTC') - interval '1 day' AS timestamp_utc) AS sample;
    """)
    with browser.new_context(viewport=DESKTOP) as context:
        page = context.new_page()
        sign_in(page, base, "platform", f"#overview?project_id={PROJECT}&workspace_id={WORKSPACE}")
        table = page.get_by_role("table", name="依本期任務量排列的 Agent 指標")
        rows = table.get_by_role("rowheader")
        expect(rows).to_have_count(50)
        first = rows.all_text_contents()
        period = page.locator(".overview-context > span").nth(1).inner_text()
        pager = page.get_by_role("navigation", name="Agent 排行分頁")
        next_page = link(pager, "下一頁")
        origin = route_query(next_page.get_attribute("href"))

        def turn_page(control, offset, count):
            with with_poll(page, "statistics") as read:
                press(control)
            assert read.value.ok
            params = parse_qs(urlsplit(read.value.url).query)
            assert params.get("agent_offset", ["0"]) == [offset]
            assert params["project_id"] == [PROJECT] and params["workspace_id"] == [WORKSPACE]
            for key in ("from", "before"):
                assert params[key] == origin[key]
            expect(rows).to_have_count(count)
            expect(page.get_by_label("目前 Project")).to_have_value(PROJECT)
            expect(page.get_by_label("目前 Workspace")).to_have_value(WORKSPACE)
            expect(page.locator(".overview-context > span").nth(1)).to_have_text(period)

        turn_page(next_page, "50", 4)
        second = rows.all_text_contents()
        assert set(first).isdisjoint(second)
        assert set(first + second) == {AGENT, *(f"rank-check-agent-{n:02d}" for n in range(1, 54))}
        expect(next_page).to_have_count(0)
        turn_page(link(pager, "上一頁"), "0", 50)
        assert rows.all_text_contents() == first
        expect(link(pager, "上一頁")).to_have_count(0)
    return {"rows": [len(first), len(second), len(first)], "project": PROJECT, "workspace": WORKSPACE,
            "offsets": [0, 50, 0], "utc_period_preserved": True}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--chromium-path", type=Path)
    parser.add_argument("--layout-and-ranking", action="store_true", help="Measure layout and ranking without replaying account, focus or alert flows")
    args = parser.parse_args()
    for name in ("GATEWAY_METRICS_ADDR", "GATEWAY_METRICS_TOKEN"):
        os.environ.pop(name, None)
    with isolated_postgres("postgres:17-alpine") as (dsn, sql), local_gateway(
        args.gateway_bin.resolve(), ADMIN_DIST, dsn,
    ) as (base, _), sync_playwright() as playwright, playwright.chromium.launch(
        channel="chromium", executable_path=args.chromium_path,
    ) as browser:
        seed(browser, base, sql)
        results = audit(browser, base, sql, verify_interactions=not args.layout_and_ranking)
        results["A ranking pagination"] = ranking_pagination(browser, base, sql)
        print(json.dumps({"browser": browser.version, **results}, ensure_ascii=False, indent=2), flush=True)
    expected = {
        "body": ["16px", "24px"], "frame spacing": ["24px", "24px"],
        "A typography": ["32px", "20px", "14px", "40px"], "A spacing": ["16px"],
        "A ranking": ["end", "tabular-nums", "16px"], "A budget": [["end", "tabular-nums"]] * 3,
        "B typography": ["20px", "16px"], "B spacing": ["16px"], "B revision": ["end", "tabular-nums", "16px"],
        "C typography": ["20px", "20px"], "C spacing": ["16px", "16px", "12px", "8px"],
        "C request count": [["end", "tabular-nums", "16px"]] * 2, "C fee": [["end", "tabular-nums", "16px"]] * 2,
    }
    assert results["font"].startswith("Inter, PingFang TC, Microsoft JhengHei, system-ui"), results["font"]
    mismatches = {key: results[key] for key, value in expected.items() if results[key] != value}
    assert not mismatches, mismatches


if __name__ == "__main__":
    main()
