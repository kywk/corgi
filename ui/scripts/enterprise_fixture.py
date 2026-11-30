"""Smoke the developer-only E0 management UI with synthetic identities and data."""

import argparse

from playwright.sync_api import expect, sync_playwright


def activate(page, role, name):
    target = page.get_by_role(role, name=name, exact=True).first
    expect(target).to_be_enabled()
    target.press("Enter")


def run(page, base):
    page.set_default_timeout(5000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(base + "#release-inbox", wait_until="networkidle")
    expect(page.get_by_text("示範資料", exact=True)).to_be_visible()
    expect(page.get_by_role("status").filter(has_text="待審共")).to_have_text("待審共 2 筆，當頁 2 筆")
    preview = page.locator('[data-inbox-draft="draft-inbox-catalog"]')
    preview.press("Enter")
    expect(page.get_by_role("heading", name="草稿 draft-inbox-catalog", exact=True)).to_be_focused()
    activate(page, "link", "返回待審收件匣")
    expect(preview).to_be_focused()
    page.goto(base + "#company-agents", wait_until="networkidle")
    expect(page.get_by_role("heading", name="公司 Agent", exact=True)).to_be_visible()
    activate(page, "link", "建立 Agent 草稿")
    page.get_by_role("textbox", name="Agent ID", exact=True).fill("fixture-ea8-agent")
    page.get_by_label("名稱").fill("驗測摘要 Agent")
    page.get_by_label("能力").fill("summarize")
    page.get_by_label("變更原因代碼").fill("initial_release")
    activate(page, "button", "儲存草稿")
    activate(page, "button", "預檢差異")
    expect(page.get_by_role("table", name="草稿結構化差異")).to_contain_text("驗測摘要 Agent")
    expect(page.get_by_role("button", name="核准草稿", exact=True)).to_have_count(0)

    actor = page.get_by_label("合成身分")
    actor.select_option("actor-admin-b")
    activate(page, "button", "預檢差異")
    activate(page, "button", "核准草稿")
    activate(page, "button", "發布草稿")
    expect(page.get_by_text("版本 1 已發布。", exact=True)).to_be_visible()

    page.goto(base + "#projects/notes-project/agents?workspace_id=qa")
    activate(page, "button", "分配公司 Agent")
    page.get_by_label("公司 Agent ID").fill("fixture-ea8-agent")
    activate(page, "button", "開啟分配草稿")
    activate(page, "button", "建立變更草稿")
    page.get_by_label("變更原因代碼").fill("workspace_rollout")
    page.get_by_label("允許 Project 自訂").press("Space")
    activate(page, "button", "儲存草稿")
    activate(page, "button", "預檢差異")
    activate(page, "button", "發布草稿")
    activate(page, "link", "返回 Agent 設定")
    expect(page.get_by_role("heading", name="生效分配")).to_be_visible()

    actor.select_option("actor-project-notes")
    expect(page.get_by_label("目前 Project")).to_have_value("notes-project")
    expect(page.get_by_label("目前 Workspace")).to_have_value("qa")
    expect(page.get_by_role("heading", name="生效分配")).to_be_visible()
    expect(page.get_by_role("link", name="公司 Agent", exact=True)).to_have_count(0)
    page.goto(base + "#projects/records-project/agents?workspace_id=qa")
    expect(page.get_by_role("heading", name="選擇授權範圍")).to_be_visible()
    expect(page).to_have_url(base + "#scope")

    actor.select_option("actor-ops")
    page.goto(base + "#tasks?project_id=notes-project&workspace_id=qa&status=failed")
    expect(page.get_by_role("link", name="稽核紀錄", exact=True)).to_have_count(0)
    row_link = page.get_by_role("row").filter(has_text="task-ea8-failure").get_by_role("link")
    row_link.press("Enter")
    expect(page.get_by_role("heading", name="任務明細")).to_be_focused()
    expect(page.get_by_text("execution_failed", exact=True).first).to_be_visible()
    expect(page.get_by_role("heading", name="任務時間線")).to_be_visible()
    activate(page, "button", "重新整理診斷")
    activate(page, "link", "返回任務清單")
    expect(row_link).to_be_focused()
    row_link.press("Enter")
    page.reload(wait_until="networkidle")
    expect(page.get_by_label("目前 Workspace")).to_have_value("qa")
    expect(page.get_by_role("heading", name="任務明細")).to_be_visible()
    summary = page.get_by_text("模型收據與用量", exact=True)
    summary.press("Enter")
    expect(page.get_by_text("部分用量未回報")).to_be_visible()

    page.context.set_offline(True)
    activate(page, "button", "重新整理診斷")
    expect(page.get_by_role("alert")).to_contain_text("無法連線至 Gateway")
    expect(page.get_by_text("顯示最近一次成功取得的資料。", exact=False)).to_be_visible()
    page.context.set_offline(False)
    activate(page, "button", "重試")
    expect(page.get_by_role("alert")).to_have_count(0)
    activate(page, "button", "撤回 QA 授權")
    expect(page).to_have_url(base + "#scope")
    expect(page.get_by_text("task-ea8-failure", exact=True)).to_have_count(0)
    page.get_by_label("目前 Workspace").select_option("demo")
    activate(page, "button", "導覽")
    activate(page, "link", "Agent 任務")
    expect(page.get_by_role("heading", name="此範圍尚無任務")).to_be_visible()

    actor.select_option("actor-audit")
    page.goto(base + "#audit?project_id=notes-project&workspace_id=qa")
    expect(page.get_by_text("本頁 50 筆", exact=True)).to_be_visible()
    expect(page.get_by_text("evt-qa-00", exact=True)).to_have_count(0)
    search = page.get_by_role("searchbox", name="搜尋事件")
    search.fill("task-audit-page-51")
    search.press("Enter")
    expect(page.get_by_text("evt-qa-00", exact=True)).to_be_visible()
    expect(page.get_by_text("本頁 1 筆", exact=True)).to_be_visible()
    page.reload(wait_until="networkidle")
    expect(search).to_have_value("task-audit-page-51")
    expect(page.get_by_role("link", name="Agent 任務", exact=True)).to_have_count(0)
    assert page.locator("main").evaluate("(main) => main.scrollWidth === main.clientWidth")
    assert not errors, errors


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:5174/corgi/")
    parser.add_argument("--browser-channel")
    args = parser.parse_args()
    with sync_playwright() as playwright, playwright.chromium.launch(channel=args.browser_channel, headless=True) as browser:
        run(browser.new_page(viewport={"width": 390, "height": 844}), args.url.rstrip("/") + "/")
    print("U1 E0 fixture smoke passed (/corgi/, 390px).")
