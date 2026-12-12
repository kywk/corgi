"""Exercise GA6 against the built admin UI and a PostgreSQL-backed Gateway."""

import json
import os
from pathlib import Path
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    for _ in range(90):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the expected control")


def type_value(page, target, value):
    tab_to(page, target)
    page.keyboard.press("ControlOrMeta+A")
    page.keyboard.insert_text(value)


def metadata_fields(form):
    return {
        "owner_actor_id": form.get_by_role("textbox", name="負責人 ID", exact=True),
        "owning_team": form.get_by_role("textbox", name="所屬團隊", exact=True),
        "description": form.get_by_role("textbox", name="用途說明", exact=True),
    }


def check_width(page):
    assert page.evaluate("innerWidth === 390 && document.documentElement.scrollWidth <= 390")


def response_for(method, path):
    return lambda response: response.request.method == method and response.url.endswith(path)


base, project_id, issue_path = sys.argv[1:]
keys_path = f"/v1/admin/workspaces/reports/projects/{project_id}/keys"
issue = json.loads(Path(issue_path).read_text())
step = "open the Key list"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            context = browser.new_context(viewport={"width": 390, "height": 844})
            page = context.new_page()
            page.goto(f"{base}/#projects/{project_id}/keys?workspace_id=reports")
            page.wait_for_load_state("networkidle")
            check_width(page)

            step = "open issuance and validate required metadata"
            trigger = page.get_by_role("button", name="核發 Key", exact=True)
            tab_to(page, trigger)
            page.keyboard.press("Enter")
            form = page.get_by_role("form", name="核發 API Key", exact=True)
            expect(form.get_by_role("heading")).to_be_focused()
            name = form.get_by_role("textbox", name="名稱", exact=True)
            environment = form.get_by_role("combobox", name="環境", exact=True)
            fields = metadata_fields(form)
            for control in (environment, fields["owner_actor_id"], fields["owning_team"]):
                assert control.evaluate("node => node.required && node.validity.valueMissing")
            type_value(page, name, issue["name"])
            page.keyboard.press("Enter")
            expect(environment).to_be_focused()
            assert environment.evaluate("node => node.validity.valueMissing")
            check_width(page)

            step = "issue with the example metadata"
            environment.select_option("non_prod")
            expect(environment).to_have_value("non_prod")
            for field, control in fields.items():
                type_value(page, control, issue[field])
            submit = form.get_by_role("button", name="核發", exact=True)
            tab_to(page, submit)
            with page.expect_response(response_for("POST", keys_path)) as result:
                page.keyboard.press("Enter")
            assert result.value.status == 201
            assert all(result.value.request.post_data_json[field] == value for field, value in issue.items())
            expect(page.get_by_role("heading", name="已核發 API Key", exact=True)).to_be_focused()
            tab_to(page, page.get_by_role("button", name="關閉憑證", exact=True))
            page.keyboard.press("Enter")
            issued = page.get_by_role("row").filter(has_text=issue["name"])
            expect(issued.get_by_text(issue["owner_actor_id"], exact=True)).to_be_visible()
            expect(issued.get_by_text("非正式環境", exact=True)).to_be_visible()

            step = "open governance settings and save a lifetime"
            tab_to(page, page.get_by_role("button", name="導覽", exact=True))
            page.keyboard.press("Enter")
            link = page.get_by_role("link", name="治理設定", exact=True)
            tab_to(page, link)
            page.keyboard.press("Enter")
            expect(page.get_by_role("heading", name="治理設定", exact=True)).to_be_visible()
            settings = page.get_by_role("form", name="調整治理設定", exact=True)
            lifetime = settings.get_by_role("spinbutton", name="非正式環境期限上限（天）", exact=True)
            expect(lifetime).to_have_value("30")
            peer = context.new_page()
            peer.goto(page.url)
            peer_lifetime = peer.get_by_role("spinbutton", name="非正式環境期限上限（天）", exact=True)
            expect(peer_lifetime).to_have_value("30")
            peer_lifetime.fill("22")
            peer.get_by_role("button", name="檢查變更", exact=True).click()
            page.bring_to_front()
            overlap = settings.get_by_role("spinbutton", name="輪替重疊期預設（天）", exact=True)
            preview = settings.get_by_role("button", name="檢查變更", exact=True)
            apply = settings.get_by_role("button", name="套用 1 項治理設定", exact=True)
            type_value(page, overlap, "91")
            tab_to(page, preview)
            page.keyboard.press("Enter")
            expect(overlap).to_be_focused()
            expect(overlap).to_have_attribute("aria-invalid", "true")
            expect(apply).to_have_count(0)
            tab_to(page, settings.get_by_role("button", name="還原未儲存變更", exact=True))
            page.keyboard.press("Enter")
            expect(overlap).to_have_value("14")
            expect(overlap).to_be_focused()
            type_value(page, lifetime, "20")
            tab_to(page, preview)
            page.keyboard.press("Enter")
            tab_to(page, settings.get_by_role("button", name="取消確認", exact=True))
            page.keyboard.press("Enter")
            expect(lifetime).to_be_focused()
            expect(lifetime).to_have_value("20")
            tab_to(page, preview)
            page.keyboard.press("Enter")
            expect(apply).to_be_visible()
            type_value(page, lifetime, "21")
            expect(apply).to_have_count(0)
            tab_to(page, preview)
            page.keyboard.press("Enter")
            summary = settings.get_by_role("region", name="變更摘要", exact=True)
            expect(summary).to_contain_text("30 天")
            expect(summary).to_contain_text("21 天")
            tab_to(page, apply)
            with page.expect_response(response_for("PUT", "/v1/admin/governance-settings")) as result:
                page.keyboard.press("Enter")
            assert result.value.status == 200
            assert result.value.json()["non_prod_max_days"] == 21
            payload = result.value.request.post_data_json
            assert payload["expected"]["non_prod_max_days"] == 30
            assert payload["settings"] == result.value.json()
            expect(settings.get_by_role("status")).to_contain_text("治理設定已儲存")
            step = "reject the stale tab and compare without overwriting"
            peer.bring_to_front()
            with peer.expect_response(response_for("PUT", "/v1/admin/governance-settings")) as conflict:
                peer.get_by_role("button", name="套用 1 項治理設定", exact=True).click()
            assert conflict.value.status == 409
            peer.get_by_role("button", name="重新載入並比較", exact=True).click()
            expect(peer.get_by_text("原值 30、目前 21、草稿 22", exact=False)).to_be_visible()
            peer.get_by_role("button", name="放棄草稿並載入最新設定", exact=True).click()
            expect(peer_lifetime).to_have_value("21")
            peer.close()
            page.reload()
            expect(lifetime).to_have_value("21")
            check_width(page)
        finally:
            browser.close()
except Exception as error:
    line = extract_tb(error.__traceback__)[0].lineno
    print(f"FAIL {step} ({type(error).__name__}, line {line})", file=sys.stderr)
    sys.exit(1)

print("PASS GA6 admin keyboard and 390px")
