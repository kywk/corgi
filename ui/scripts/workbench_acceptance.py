"""Check the admin workbench in a running fixture or Gateway deployment.

For the live run, supply a Playwright storage state for a named platform
administrator and the IDs of a seeded Project, Workspace, and governed company
Agent with tasks in the overview period.
Use --expect-overview unavailable against a Gateway without overview support.
"""

import argparse
from datetime import date, datetime, timedelta
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import Browser, Locator, Page, Request, expect, sync_playwright


VIEWPORTS = ((1440, 900), (1280, 900), (390, 844))
FIXTURE_SCOPE = ("notes-project", "qa", "notes-summary")

# Workbench routes and accessible names shared with the shell, overview and lifecycle UI.
OVERVIEW = "公司概況"
OVERVIEW_API = "v1/admin/statistics"
OVERVIEW_UNAVAILABLE = "此 Gateway 尚未提供營運統計"
DEMO = "示範資料"
RANKING = "依本期任務量排列的 Agent 指標"
TREND = "任務使用趨勢"
DAILY_TABLE = "本期每日任務量（UTC）"
TASKS = "Agent 任務"
TASK_TABLE = "Agent 任務清單"
CATALOG = "公司 Agent"
CATALOG_TABLE = "公司 Agent 目錄"
CATALOG_SEARCH = "搜尋目錄 Agent"
VIEW_VERSIONS = "查看版本與草稿"
LIFECYCLE = "Agent 生命週期"
PREVIEW = "唯讀樣稿 · 以相同案例比較兩個版本"
PREVIEW_UNAVAILABLE = "尚未提供。正式管理台尚未開放試跑與結果比較。"


def instant(value: str) -> datetime:
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def link(container: Page | Locator, name: str) -> Locator:
    return container.get_by_role("link", name=name, exact=True)


def heading(container: Page | Locator, name: str) -> Locator:
    return container.get_by_role("heading", name=name, exact=True)


def expect_get(page: Page, url: str):
    return page.expect_response(lambda response: response.request.method == "GET"
                                and response.url.partition("?")[0] == url)


def capture(page: Page, directory: Path, name: str, width: int) -> None:
    assert page.get_by_role("main").evaluate("""main =>
        main.scrollWidth <= main.clientWidth + 1 &&
        document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1
    """), f"{name} overflows horizontally at {width}px"
    page.screenshot(path=directory / f"{name}-{width}.png", full_page=True, animations="disabled")


def verify_keyboard_shell(page: Page, width: int) -> None:
    url = page.url
    skip = link(page, "跳到主要內容")
    page.keyboard.press("Tab")
    expect(skip).to_be_focused()
    page.keyboard.press("Enter")
    expect(page.get_by_role("main")).to_be_focused()
    expect(page).to_have_url(url)

    nav = page.get_by_role("navigation", name="主要導覽", exact=True)
    home = link(nav, OVERVIEW)
    if width == 390:
        menu = page.get_by_role("button", name="導覽", exact=True)
        expect(menu).to_have_attribute("aria-expanded", "false")
        menu.press("Enter")
        expect(menu).to_have_attribute("aria-expanded", "true")
        page.keyboard.press("Tab")
        expect(home).to_be_focused()
        page.keyboard.press("Escape")
        expect(menu).to_be_focused()
        expect(menu).to_have_attribute("aria-expanded", "false")
        expect(nav).not_to_be_visible()
    else:
        expect(home).to_have_attribute("aria-current", "page")


def open_overview(page: Page, args: argparse.Namespace) -> None:
    live = args.mode == "live"
    available = args.expect_overview == "available"
    if live and available:
        with expect_get(page, args.url + OVERVIEW_API) as overview:
            page.goto(args.url, wait_until="domcontentloaded")
        assert overview.value.ok, f"Overview GET returned HTTP {overview.value.status}"
    else:
        page.goto(args.url, wait_until="domcontentloaded")

    main = page.get_by_role("main")
    expect(heading(main, OVERVIEW)).to_be_visible()
    actor = page.get_by_label("合成身分", exact=True)
    deployment = main.get_by_text("本機 E0 預覽", exact=True)
    if live:
        expect(actor).to_have_count(0)
        expect(deployment).to_have_count(0)
        expect(main.get_by_text(DEMO, exact=True)).to_have_count(0)
    else:
        expect(actor).to_be_visible()
        expect(deployment).to_have_count(1)
    trend = heading(main, TREND)
    if available:
        expect(trend).to_be_visible()
    else:
        expect(heading(main, OVERVIEW_UNAVAILABLE)).to_be_visible()
        expect(trend).to_have_count(0)


def verify_drilldown(page: Page, args: argparse.Namespace) -> None:
    project_id, workspace_id, agent_id = (("alpha", "qa", "review") if args.mode == "fixture"
                                         else (args.project_id, args.workspace_id, args.agent_id))
    project = page.get_by_label("目前 Project", exact=True)
    workspace = page.get_by_label("目前 Workspace", exact=True)
    project.select_option(project_id)
    workspace.select_option(workspace_id)

    expect(heading(page, TREND)).to_be_visible()
    form = page.get_by_role("form", name="公司概況篩選（UTC）", exact=True)
    start = form.get_by_label("UTC 起始日")
    before = form.get_by_label("UTC 結束日（不含）")
    agent_filter = form.get_by_label("Agent ID", exact=True)
    from_date = (date.fromisoformat(start.input_value()) - timedelta(days=1)).isoformat()
    before_date = before.input_value()
    start.fill(from_date)
    agent_filter.fill(agent_id)
    form.get_by_role("button", name="套用篩選", exact=True).press("Enter")
    expect(link(page, "恢復預設")).to_be_visible()

    daily = page.get_by_text("檢視每日任務量資料", exact=True)
    daily.press("Enter")
    expect(page.get_by_role("table", name=DAILY_TABLE, exact=True)).to_be_visible()
    ranking = page.get_by_role("table", name=RANKING, exact=True)
    row = ranking.get_by_role("row").filter(has=page.get_by_text(agent_id, exact=True))
    drilldown = row.get_by_role("link")
    expect(drilldown).to_be_visible()
    sent = None
    if args.mode == "live":
        with expect_get(page, args.url + "v1/admin/tasks") as tasks_result:
            drilldown.press("Enter")
        assert tasks_result.value.ok, f"Task drilldown GET returned HTTP {tasks_result.value.status}"
        sent = parse_qs(urlsplit(tasks_result.value.url).query)
    else:
        drilldown.press("Enter")
    expect(heading(page, TASKS)).to_be_visible()
    path, _, query = urlsplit(page.url).fragment.partition("?")
    filters = parse_qs(query)
    assert path == "tasks", f"Unexpected task drilldown route {path!r}"
    expected = {"project_id": [project_id], "workspace_id": [workspace_id], "agent_id": [agent_id], "view": ["statistics"]}
    for field, value in expected.items():
        assert filters.get(field) == value, f"Drilldown lost {field}"
        if sent is not None:
            assert sent.get(field) == filters[field], f"Gateway task query lost {field}"
    for field, day in (("from", from_date), ("before", before_date)):
        assert filters.get(field), f"Drilldown lost {field}"
        assert instant(filters[field][0]) == instant(day + "T00:00:00Z"), f"Drilldown changed {field}"
        if sent is not None:
            assert sent.get(field), f"Gateway task query lost {field}"
            assert instant(sent[field][0]) == instant(filters[field][0]), f"Gateway task query changed {field}"

    tasks = page.get_by_role("table", name=TASK_TABLE, exact=True).get_by_role("rowgroup").last.get_by_role("row")
    expect(tasks.first).to_be_visible()
    for identifier in (project_id, workspace_id, agent_id):
        expect(tasks.filter(has_not=page.get_by_text(identifier, exact=True))).to_have_count(0)
    link(page, "返回公司概況").press("Enter")
    expect(drilldown).to_be_focused()
    expect(project).to_have_value(project_id)
    expect(workspace).to_have_value(workspace_id)
    expect(start).to_have_value(from_date)
    expect(before).to_have_value(before_date)
    expect(agent_filter).to_have_value(agent_id)


def verify_catalog(page: Page, args: argparse.Namespace, directory: Path, width: int) -> None:
    page.goto(args.url + "#company-agents", wait_until="domcontentloaded")
    expect(heading(page, CATALOG)).to_be_visible()
    search = page.get_by_role("searchbox", name=CATALOG_SEARCH, exact=True)
    rows = page.get_by_role("table", name=CATALOG_TABLE, exact=True).get_by_role("row")
    row = rows.filter(has=page.get_by_text(args.agent_id, exact=True))
    search.fill(args.agent_id)
    agent = row.get_by_role("rowheader").get_by_role("link")
    expect(agent).to_be_visible()
    href = agent.get_attribute("href")
    assert href and href.startswith("#company-agents"), "Agent row is missing its deep link"
    agent.press("Enter")

    versions = link(page, VIEW_VERSIONS)
    inspector = page.get_by_role("region").filter(has=versions)
    detail = page.locator("[data-agent-inspector-heading]")
    expect(detail).to_be_focused()
    expect(inspector).to_contain_text(args.agent_id)
    selected_url = args.url + href
    expect(page).to_have_url(selected_url)
    if width != 390:
        expect(search).to_have_value(args.agent_id)
        expect(agent).to_have_attribute("aria-current", "true")
    capture(page, directory, "agent-workbench", width)
    versions.press("Enter")
    verify_preview(page, args.mode)
    page.go_back()
    expect(page).to_have_url(selected_url)
    inspector.locator('a[href="#company-agents"]').press("Enter")
    expect(search).to_have_value(args.agent_id)
    expect(agent).to_be_focused()
    page.keyboard.press("Enter")
    expect(detail).to_be_visible()
    page.reload(wait_until="domcontentloaded")
    expect(page).to_have_url(selected_url)
    expect(detail).to_be_visible()
    expect(inspector).to_contain_text(args.agent_id)


def verify_preview(page: Page, mode: str) -> None:
    preview = page.get_by_role("region", name=LIFECYCLE, exact=True)
    result = preview.get_by_text(PREVIEW, exact=True)
    if mode == "fixture":
        expect(preview.get_by_text(DEMO, exact=True)).to_be_visible()
        expect(result).to_be_visible()
    else:
        expect(preview.get_by_text(PREVIEW_UNAVAILABLE, exact=True)).to_be_visible()
        expect(preview.get_by_text(DEMO, exact=True)).to_have_count(0)
        expect(result).to_have_count(0)


def run(browser: Browser, args: argparse.Namespace) -> None:
    directory = args.screenshots / args.mode
    directory.mkdir(parents=True, exist_ok=True)
    for width, height in VIEWPORTS:
        context = browser.new_context(viewport={"width": width, "height": height}, storage_state=args.storage_state)
        try:
            context.set_default_timeout(8000)
            page = context.new_page()
            errors = []
            unexpected = []
            page.on("pageerror", lambda error: errors.append(str(error)))

            def check_request(request: Request) -> None:
                path = urlsplit(request.url).path
                if "/v1/admin/" in path and (args.mode == "fixture" or request.method not in ("GET", "HEAD")):
                    unexpected.append(f"{request.method} {path}")

            page.on("request", check_request)
            open_overview(page, args)
            verify_keyboard_shell(page, width)
            capture(page, directory, f"overview-{args.expect_overview}", width)
            if args.expect_overview == "available":
                verify_drilldown(page, args)
            verify_catalog(page, args, directory, width)
            assert not errors, f"Browser errors at {width}px: {errors}"
            assert not unexpected, f"Unexpected Gateway requests at {width}px: {unexpected}"
        finally:
            context.close()
        print(f"Workbench {args.mode} passed at {width}px.")


def options() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("fixture", "live"), default="fixture")
    parser.add_argument("--url", help="Admin base URL, including its deployment path")
    parser.add_argument("--storage-state", type=Path, help="Live platform admin Playwright storage state")
    parser.add_argument("--expect-overview", choices=("available", "unavailable"), default="available")
    parser.add_argument("--project-id")
    parser.add_argument("--workspace-id")
    parser.add_argument("--agent-id")
    parser.add_argument("--browser-channel")
    parser.add_argument("--screenshots", type=Path, default=Path("/tmp/corgi-workbench-screenshots"))
    args = parser.parse_args()
    if args.mode == "fixture":
        if args.storage_state or args.expect_overview != "available":
            parser.error("Fixture mode uses a fresh context and always expects an available overview")
        args.url = args.url or "http://127.0.0.1:5174/corgi/"
        args.project_id = args.project_id or FIXTURE_SCOPE[0]
        args.workspace_id = args.workspace_id or FIXTURE_SCOPE[1]
        args.agent_id = args.agent_id or FIXTURE_SCOPE[2]
    elif not all((args.url, args.storage_state, args.agent_id)):
        parser.error("Live mode requires --url, --storage-state and --agent-id")
    elif args.expect_overview == "available" and not (args.project_id and args.workspace_id):
        parser.error("The live drilldown requires --project-id and --workspace-id")
    args.url = args.url.rstrip("/") + "/"
    return args


if __name__ == "__main__":
    args = options()
    with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
        run(browser, args)
