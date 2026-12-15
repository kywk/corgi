"""CR02 — isolated, synthetic workbench scenarios. Run with Python Playwright."""
import json
import os
import re
from pathlib import Path

from jsonschema import Draft202012Validator
from playwright.sync_api import expect, sync_playwright


schema = Path(os.environ.get("MANIFEST_SCHEMA", Path(__file__).resolve().parents[3] /
                            "contracts/consumer-manifest.schema.json"))
validator = Draft202012Validator(json.loads(schema.read_text()))


def open_center(browser, width=1440):
    scale = 2 if width == 720 else 1
    page = browser.new_page(viewport={"width": width, "height": 900 // scale},
                            device_scale_factor=scale)
    page.set_default_timeout(2500)
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.goto(Path(__file__).with_name("project.html").resolve().as_uri() + "#local-demo")
    if width <= 760:
        page.locator("#navToggle").click()
    page.get_by_role("button", name="註冊審核中心").click()
    return page


def button(name):
    return page.get_by_role("button", name=name, exact=True)


def click(name):
    button(name).click()


def cmd(value):
    page.locator(f'[data-cr="{value}"]').click()


def contains(text):
    expect(page.locator("#cr")).to_contain_text(text)


def choose(key, value):
    page.locator(f'[data-choice="{key}"]').select_option(label=value)


def scope(field, value):
    page.locator("#contextLabel").click()
    page.locator("#" + field).select_option(value)


def toggle(name):
    page.locator(f'[data-check="{name}"]').check()


def confirm():
    page.get_by_role("dialog").get_by_role("checkbox").check()
    click("確認送出")


def downloaded(name):
    with page.expect_download() as event:
        click(name)
    manifest = json.loads(event.value.path().read_text())
    validator.validate(manifest)
    project = manifest["project"]
    assert re.fullmatch(r"prj_[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}", project["id"])
    assert re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", project["slug"])
    assert "DEMO-" not in str(manifest)
    return manifest


def fits():
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert page.locator("#cr").evaluate("el => el.scrollWidth <= el.clientWidth + 1")


def partial():
    contains("3 項需求")
    choose("client", "CRM")
    contains("無符合結果")
    click("清除條件")
    click("審查申請 184")
    for key in ("reader", "reviewer", "writer"):
        toggle(key)
    cmd("batch")
    contains("可執行 1 · 跳過 2 · 相依阻擋 2")
    page.keyboard.press("Escape")
    expect(button("批次核准並啟用（3）")).to_be_focused()
    page.keyboard.press("Enter")
    page.keyboard.press("Space")
    page.keyboard.press("Tab")
    page.keyboard.press("Tab")
    page.keyboard.press("Enter")
    contains("已啟用 1 項")
    contains("reviewer 待試跑")
    contains("writer 需修改")
    expect(page.locator('[data-check="reviewer"]')).to_be_checked()
    click("返回申請清單")
    expect(button("審查申請 184")).to_be_focused()
    click("匯出設定")
    choose("clientId", "ERP")
    toggle("export-reader")
    manifest = downloaded("下載設定")
    assert manifest["accessClient"] == "ac_erp" and "skills" not in manifest
    assert manifest["agents"][0]["bindingRevision"] == 1
    assert "DEMO-" not in str(manifest)
    choose("format", "Development")
    development = downloaded("下載設定")
    assert development["project"] == manifest["project"]
    assert manifest["project"]["slug"] == "customer-support"
    assert len(development["skills"]) == 2
    click("模擬收回匯出權")
    expect(button("下載設定")).to_be_disabled()
    choose("clientId", "CRM")
    contains("CRM 未獲")
    click("取消")
    click("已啟用")
    for signal, expected in [("忙碌", "可排隊"), ("單次失敗", "連線降級"),
                             ("證據過期", "狀態未知"), ("尚無心跳", "尚未收到服務回報")]:
        choose("signal", signal)
        contains(expected)
    for action in ("一般停用", "退役", "緊急撤銷"):
        if action == "退役":
            click("重驗並啟用")
        cmd("revoke:check") if action == "緊急撤銷" else click(action)
        box = page.get_by_role("dialog")
        box.locator('[name=reason]').fill("停止處理")
        target = box.locator('[name=target]')
        target.fill("invoice-reader")
        if action == "緊急撤銷":
            contains("invoice-reviewer")
            click("確認緊急撤銷")
            contains("正確目標名稱")
            target.fill("erp.check")
        click("確認" + action)
    contains("無法中止 1")
    contains("未知 1")
    click("查看稽核")
    contains("緊急撤銷 erp.check")
    contains("啟用 invoice-reader")
    contains("核准 invoice-reader")
    click("Agent 工作")
    cmd("jump:history")
    contains("緊急撤銷 erp.check")


def run_case():
    click("執行隔離試跑")
    page.locator("#cr-note").focus()
    expect(button("更新結果")).to_be_enabled()
    expect(page.locator("#cr-note")).to_be_focused()
    click("更新結果")


def review():
    click("審查申請 184")
    click("試跑結果")
    click("模擬證據過期")
    contains("證據過期")
    expect(button("核准並啟用")).to_have_count(0)
    toggle("fail")
    run_case()
    contains("試跑失敗")
    page.locator("#cr-note").fill("保留這段意見")
    toggle("reader")
    click("模擬設定衝突")
    contains("設定已更新，請重新檢視差異")
    expect(page.locator("#cr-note")).to_have_value("保留這段意見")
    expect(page.locator('[data-check="reader"]')).not_to_be_checked()
    cmd("item:tax")
    run_case()
    click("核准資源")
    confirm()
    cmd("item:reviewer")
    click("建立專案衍生配置")
    click("確認配置")
    run_case()
    contains("作者不得自審")
    expect(button("送交覆核")).to_be_disabled()
    scope("roleSelect", "workspace admin")
    cmd("open")
    cmd("item:reviewer")
    click("送交覆核")
    confirm()
    contains("已送交覆核")
    scope("roleSelect", "workspace manager")
    cmd("open")
    cmd("item:reviewer")
    click("僅核准")
    confirm()
    click("啟用配給")
    confirm()
    contains("reviewer 已啟用")
    scope("roleSelect", "superadmin")
    cmd("open")
    cmd("item:explain")
    click("重新開案")
    click("確認重審")
    contains("待試跑")
    scope("roleSelect", "audit")
    click("檢視申請 184")
    click("內容差異")
    contains("無正文權限")
    assert "擷取發票" not in page.locator("main").inner_html()
    expect(button("匯出設定")).to_have_count(0)
    scope("roleSelect", "ai manager")
    expect(button("註冊審核中心")).to_have_count(0)


def first():
    for failure in ("驗權失敗", "網路失敗"):
        page.get_by_text("示範情境", exact=True).click()
        click(failure)
        contains(failure)
        click("重新載入")
    click("消費端憑證")
    cmd("jump:reader")
    toggle("reader")
    click("內容差異")
    contains("擷取發票")
    scope("activeProject", "p2")
    contains("尚無申請")
    assert "擷取發票" not in page.locator("main").inner_html()
    click("接入精靈")
    choose("modeKey", "允許提交需求")
    for option in ("requestAgent", "registerSkill", "erp"):
        toggle(option)
    click("建立示範憑證")
    contains("DEMO-")
    blank = downloaded("下載空白範本")
    assert blank["project"]["slug"] == "case-routing" and blank["agents"] == []
    assert blank["project"]["id"].endswith("000000000002")
    click("已保存")
    assert "DEMO-" not in page.locator("main").inner_html()
    click("模擬首次提交")
    cmd("open")
    toggle("grant")
    click("核准 Namespace")
    confirm()
    for skill in ("read", "check"):
        cmd("item:" + skill)
        run_case()
        click("核准資源")
        confirm()
    cmd("item:reader")
    click("選擇 Finance A")
    click("確認配置")
    click("執行隔離試跑")
    click("返回申請清單")
    expect(page.locator("#cr-live")).to_contain_text("試跑通過")
    cmd("open")
    click("核准並啟用")
    confirm()
    contains("已啟用 1 項")
    fits()


def layout(width):
    fits()
    page.get_by_text("示範情境", exact=True).click()
    click("長名稱")
    cmd("open")
    cmd("item:tax")
    click("內容差異")
    toggle("spaces")
    contains("<invoice>")
    assert page.locator("#cr invoice").count() == 0
    fits()
    choose("mode", "候選原文")
    page.locator("pre").evaluate("el => el.scrollTop=210")
    choose("mode", "並列差異")
    assert page.locator("pre").last.evaluate("el => el.scrollTop") == 210
    if width <= 760:
        assert page.locator("#cr button:visible").evaluate_all(
            "buttons => buttons.every(el=>el.offsetHeight>=44)")
    cmd("item:reader")
    click("核准並啟用")
    fits()
    confirm()
    contains("已啟用 1 項")
    fits()


errors = []
with sync_playwright() as playwright:
    chromium = playwright.chromium.launch()
    try:
        for scenario in (partial, review, first):
            page = open_center(chromium)
            scenario()
            assert not errors, errors
            print("PASS", scenario.__name__, flush=True)
            page.context.close()
        for width in (1440, 1024, 390, 720):
            page = open_center(chromium, width)
            layout(width)
            assert not errors, errors
            print("PASS layout", width, flush=True)
            page.context.close()
    finally:
        chromium.close()
