"""CR51. Run through TestRegistrationBrowser with the built management UI."""
import json
import re
import sys

from playwright.sync_api import expect, sync_playwright

cfg = json.load(sys.stdin)
path = cfg["path"]
route = f'#registrations?workspace_id={cfg["workspace"]}&project_id={cfg["project"]}'
errors = []


def open_page(browser, role="admin", width=1440, scale=1):
    session = cfg[role]
    page = browser.new_page(ignore_https_errors=True, viewport={"width": width, "height": 900 // scale},
                            device_scale_factor=scale, has_touch=width == 390, is_mobile=width == 390)
    page.set_default_timeout(5000)
    page.context.add_cookies(session["cookies"])
    page.on("pageerror", lambda _: errors.append("page error"))
    page.goto(session["origin"] + "/" + route, wait_until="networkidle")
    return page


def button(page, name):
    return page.get_by_role("button", name=name, exact=True)


def row(page):
    return page.locator("a[data-review]")


def item(page, name):
    return page.locator(".review-index button").filter(has_text=f"· {name} ·")


def select(page, name):
    item(page, name).press("Enter")
    expect(page.get_by_role("heading", name=name, exact=True)).to_be_focused()


def fits(page):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")


def detail(page):
    expect(row(page)).to_have_count(1)
    expect(page.locator(".review-table tbody tr")).to_contain_text("3 項需求 · 5 項資源")
    fits(page)
    with page.expect_response("**" + path) as response:
        row(page).press("Enter")
    expect(page.locator(".review-index button")).to_have_count(9)
    fits(page)
    return response.value.json()


def reason(page):
    return page.locator(".review-columns > :last-child textarea:visible")


def submit(page, action, endpoint="decisions", status=200):
    with page.expect_response("**" + path + "/" + endpoint) as response:
        button(page, action).press("Enter")
    assert response.value.status == status, (action, response.value.status)
    return response.value.json()


def begin(page, name):
    select(page, name)
    reason(page).fill("檢視相依版本")
    submit(page, "開始審核")
    expect(item(page, name)).to_contain_text("審核中")


def candidate(page):
    button(page, "預覽候選與權限").press("Enter")
    expect(page.get_by_text("全部符合（1）")).to_be_visible()
    choice = page.get_by_role("button", name=re.compile("^選取 "))
    expect(choice).to_have_attribute("aria-pressed", "false")
    expect(button(page, "執行隔離試跑")).to_be_disabled()
    choice.press("Enter")


def batch(page):
    page.locator("summary").filter(has_text="批次決策").press("Enter")


def layouts(browser):
    for width, scale in [(1024, 1), (390, 1), (720, 2)]:
        # At 200% a 1440px display has a 720 CSS pixel layout viewport.
        page = open_page(browser, width=width, scale=scale)
        page.get_by_placeholder("Access Client ID").fill("ac_unknown")
        button(page, "篩選").press("Enter")
        expect(page.get_by_text("本頁沒有符合", exact=False)).to_be_visible()
        page.get_by_placeholder("Access Client ID").fill(cfg["client"])
        button(page, "篩選").press("Enter")
        detail(page)
        select(page, "erp.read")
        button(page, "查看完整原文").press("Enter")
        expect(page.locator(".review-columns pre:visible")).to_have_text("擷取發票號碼與日期。")
        page.get_by_label("顯示空白與換行").press("Space")
        button(page, "查看版本差異").press("Enter")
        fits(page)
        if width == 390:
            assert page.locator(".review-columns").evaluate(
                "e => e.children[1].getBoundingClientRect().top >= e.children[0].getBoundingClientRect().bottom")
            assert page.locator(".registration-center :is(button,a,summary,.admin-check):visible").evaluate_all(
                "els => els.every(e => e.offsetHeight >= 44 && e.offsetWidth >= 44)")
        page.get_by_role("link", name="← 返回申請清單").press("Enter")
        expect(row(page)).to_be_focused()
        expect(page.get_by_placeholder("Access Client ID")).to_have_value(cfg["client"])
        page.close()


def permissions(browser):
    audit = open_page(browser, "audit")
    expect(audit.locator(".registration-center")).to_have_count(0)
    assert audit.request.get(cfg["audit"]["origin"] + path).status in (403, 404)
    audit.close()
    page = open_page(browser, "manager")
    data = detail(page)
    assert all("content" not in i and "previousContent" not in i for i in data["items"])
    assert "擷取發票號碼" not in json.dumps(data, ensure_ascii=False)
    select(page, "erp.read")
    expect(page.get_by_text("未提供原文", exact=False)).to_be_visible()
    expect(button(page, "開始審核")).to_have_count(0)
    expect(page.get_by_text(re.compile("^匯出已啟用"))).to_have_count(0)
    pins = [{k: i[k] for k in ("bindingId", "bindingRevision")} for i in data["items"] if i.get("bindingId")]
    assert len(pins) == 1
    endpoint = path.split("/registrations/")[0] + "/access-clients/" + cfg["client"] + "/export"
    for mode in ("consumer", "development"):
        denied = page.request.post(cfg["manager"]["origin"] + endpoint, data={
            "operationId": "denied-" + mode, "mode": mode, "bindings": pins})
        assert denied.status == 403, denied.status
    page.close()


def derive(browser):
    author = open_page(browser, "second")
    detail(author)
    select(author, "invoice-reader")
    candidate(author)
    reason(author).fill("驗證作者不得自審")
    author.get_by_text("建立受管草稿", exact=True).press("Enter")
    expect(button(author, "儲存草稿")).to_be_disabled()
    author.get_by_label("已確認版本差異與權限").press("Space")
    submit(author, "儲存草稿")
    author.close()


def expired_evidence(browser):
    expired = open_page(browser)
    expired.clock.set_fixed_time(expired.evaluate("Date.now() / 1000") + 25 * 3600)
    detail(expired)
    select(expired, "erp.read")
    reason(expired).fill("必須重新試跑")
    expect(expired.get_by_text(re.compile("^作者不得自審"))).to_contain_text("需重新試跑")
    expect(button(expired, "核准並啟用")).to_be_disabled()
    expired.close()


def review(browser):
    layouts(browser)
    page = open_page(browser)
    page.context.set_offline(True)
    button(page, "重新整理").press("Enter")
    failure = page.get_by_text("無法連線至 Gateway", exact=False)
    expect(failure).to_be_visible()
    page.context.set_offline(False)
    button(page, "重新整理").press("Enter")
    expect(failure).to_have_count(0)
    initial = detail(page)
    assert all(i["status"] == "pending_review" for i in initial["items"])
    select(page, "erp")
    reason(page).fill("建立申請範圍")
    page.get_by_label("Namespace 負責人 ID").fill("reviewer")
    page.get_by_label("允許提交與引用").fill(cfg["client"])
    submit(page, "指派 Namespace")
    expect(item(page, "erp")).to_contain_text("已啟用")

    stale = open_page(browser, "second")
    detail(stale)
    select(stale, "erp.read")
    reason(stale).fill("保留此意見")
    batch(stale)
    stale.get_by_label("erp.check r").press("Space")
    begin(page, "erp.read")
    submit(stale, "開始審核", status=409)
    expect(stale.get_by_text(re.compile("^設定已更新"))).to_be_visible()
    expect(item(stale, "erp.read")).to_contain_text("審核中")
    expect(reason(stale)).to_have_value("保留此意見")
    expect(stale.get_by_label("erp.check r")).not_to_be_checked()
    stale.close()

    begin(page, "erp.check")
    begin(page, "invoice-reader")
    derive(browser)
    page.reload(wait_until="networkidle")
    names = ["erp.read", "erp.check", "invoice-reader"]
    for name in names:
        select(page, name)
        candidate(page)
        button(page, "加入批次試跑").press("Enter")
    proof = submit(page, "執行批次隔離試跑", "test", 202)
    assert proof["status"] == "passed" and proof["evidenceId"]
    expect(item(page, "invoice-reader")).to_contain_text("試跑中")
    expect(page.get_by_text(re.compile("^作者不得自審"))).to_contain_text("相依阻擋")
    expired_evidence(browser)
    author = open_page(browser, "second")
    detail(author)
    select(author, "invoice-reader")
    batch(author)
    author.get_by_label("核准後一併啟用").press("Space")
    for name in names + ["invoice-writer"]:
        author.get_by_label(name + " r").press("Space")
    expect(author.get_by_text(re.compile("^可執行 3 · 跳過 1"))).to_be_visible()
    author.locator("details textarea:visible").fill("確認組合與替身工具")
    result = submit(author, "確認批次核准並啟用")
    outcomes = {i["name"]: i.get("error", {}).get("code", i["status"]) for i in result["items"]}
    assert outcomes == {"erp.check": "enabled", "erp.read": "enabled", "invoice-reader": "permission_denied"}
    expect(author.get_by_text(re.compile("^invoice-reader .*permission_denied")).first).to_be_visible()
    expect(author.get_by_label("invoice-reader r")).to_be_checked()
    expect(author.get_by_label("erp.check r")).not_to_be_checked()
    expect(author.get_by_label("invoice-writer r")).not_to_be_checked()
    fits(author)
    reason(author).fill("作者不能自審")
    submit(author, "核准並啟用", status=403)
    author.close()
    page.reload(wait_until="networkidle")
    select(page, "invoice-reader")
    reason(page).fill("獨立覆核")
    page.get_by_label("invoice-reader 派工政策").select_option("allow-queue")
    reason(page).focus()
    for _ in range(8):
        if button(page, "核准並啟用").evaluate("e => document.activeElement === e"):
            break
        page.keyboard.press("Tab")
    expect(button(page, "核准並啟用")).to_be_focused()
    with page.expect_response("**" + path + "/decisions") as response:
        page.keyboard.press("Enter")
    assert response.value.status == 200
    expect(page.get_by_text("3 項需求，已啟用 1 項", exact=False)).to_be_visible()
    for name in ["invoice-reviewer", "invoice-writer"]:
        expect(item(page, name)).to_contain_text("待審核")
    fits(page)
    with page.expect_response("**" + path) as persisted:
        page.reload(wait_until="networkidle")
    data = persisted.value.json()
    reader = next(i for i in data["items"] if i["name"] == "invoice-reader")
    events = [e for e in data["history"] if e["itemId"] == reader["itemId"]]
    draft = next(e for e in events if e["action"] == "derive")
    approval = next(e for e in events if e["action"] == "approve")
    assert draft["actorId"] != approval["actorId"]
    assert approval["evidenceId"] == proof["evidenceId"]
    page.get_by_text(re.compile("^操作歷程")).press("Enter")
    history = page.locator(".registration-center ol")
    for event in ["指派 Namespace", "隔離試跑", "invoice-reader · 核准", "invoice-reader · 啟用"]:
        expect(history).to_contain_text(event)
    export(page)
    permissions(browser)
    page.close()


def export(page):
    page.get_by_text(re.compile("^匯出已啟用")).press("Enter")
    button(page, "載入可選版本").press("Enter")
    page.get_by_label("invoice-reader · ").press("Space")
    for mode in ["consumer", "development"]:
        fmt = page.get_by_label("匯出格式")
        if mode == "development":
            fmt.select_option(mode)
        expect(fmt).to_have_value(mode)
        button(page, "預覽匯出").press("Enter")
        with page.expect_download() as download, page.expect_response("**/export") as response:
            button(page, "確認下載").press("Enter")
        raw = download.value.path().read_bytes()
        assert raw == response.value.body()
        manifest = json.loads(raw)
        assert manifest["accessClient"] == cfg["client"] and manifest["project"]["id"] == cfg["project"]
        agent, = manifest["agents"]
        assert agent["name"] == "invoice-reader" and agent["bindingId"] and agent["bindingRevision"] > 0
        assert not re.search(rb'"(?:token|password|apiKey|secret|nodeId|host)"\s*:', raw, re.I)
        if mode == "consumer":
            download.value.save_as(cfg["file"])
            assert not manifest.get("skills") and b'"content"' not in raw
        else:
            assert {s["name"] for s in manifest["skills"]} == {"read", "check"}


def revoke(browser):
    page = open_page(browser, width=390)
    detail(page)
    select(page, "erp.check")
    button(page, "預覽影響與管理版本").press("Enter")
    button(page, "緊急撤銷").press("Enter")
    button(page, "取消").press("Enter")
    expect(button(page, "確認緊急撤銷")).to_have_count(0)
    button(page, "緊急撤銷").tap()
    expect(page.get_by_role("link", name=cfg["task"], exact=True)).to_be_visible()
    reason(page).fill("共用資源撤銷測試")
    expect(button(page, "確認緊急撤銷")).to_be_disabled()
    page.get_by_label("輸入目標名稱").fill("erp.check")
    fits(page)
    with page.expect_response("**/actions") as response:
        button(page, "確認緊急撤銷").tap()
    assert response.value.status == 200
    expect(item(page, "erp.check")).to_contain_text("已撤銷")
    begin(page, "invoice-reviewer")
    button(page, "預覽候選與權限").tap()
    expect(page.get_by_text("需補配置（1）")).to_be_visible()
    expect(page.get_by_text(re.compile("revoked:skill:erp.check"))).to_be_visible()
    page.get_by_role("button", name=re.compile("^選取 ")).tap()
    expect(button(page, "執行隔離試跑")).to_be_disabled()
    select(page, "erp.read")
    for action in ("停用", "退役"):
        button(page, "預覽影響與管理版本").tap()
        button(page, action).tap()
        reason(page).fill("驗證資源生命週期")
        button(page, "確認" + action).tap()
        expect(item(page, "erp.read")).to_contain_text("已" + action)
    page.close()


def content(browser):
    page = open_page(browser, width=390)
    page.on("request", lambda req: errors.append("embedded image") if "/unexpected-image" in req.url else None)
    page.locator(f'a[data-review="{cfg["long"]}"]').tap()
    select(page, "erp." + "detail" * 10)
    button(page, "查看完整原文").tap()
    body = page.locator(".review-columns pre:visible")
    expect(body).to_contain_text("<img src=")
    expect(body.locator("img")).to_have_count(0)
    fits(page)
    body.evaluate("e => e.scrollTop = 200")
    page.get_by_label("顯示空白與換行").press("Space")
    assert body.evaluate("e => e.scrollTop") == 200
    body.scroll_into_view_if_needed()
    body.press("End")
    expect(body).to_contain_text("最後一行")
    page.wait_for_function("() => { const e = document.querySelector('.review-columns pre'); "
                           "return e.scrollHeight - e.clientHeight - e.scrollTop < 2 }")
    assert body.evaluate("""e => {
        const r = e.getBoundingClientRect()
        return document.elementFromPoint(r.left + r.width / 2, r.bottom - 12) === e
    }""")
    page.goto(cfg["admin"]["origin"] + "/" + route.replace(cfg["project"], cfg["empty"]))
    expect(page.get_by_text("尚無申請", exact=True)).to_be_visible()
    expect(page.locator(".review-index")).to_have_count(0)
    expect(page.get_by_text("最後一行", exact=False)).to_have_count(0)
    page.close()


def failed(browser):
    page = open_page(browser)
    detail(page)
    begin(page, "invoice-writer")
    candidate(page)
    result = submit(page, "執行隔離試跑", "test", 202)
    assert result["status"] == "failed" and not result.get("evidenceId")
    expect(page.get_by_text("整批未通過", exact=False)).to_be_visible()
    reason(page).fill("缺少必要案例")
    expect(button(page, "核准並啟用")).to_be_disabled()
    page.close()


with sync_playwright() as playwright:
    chromium = playwright.chromium.launch()
    try:
        {"review": review, "revoke": revoke, "failed": failed, "content": content}[sys.argv[1]](chromium)
        assert not errors
    finally:
        chromium.close()
