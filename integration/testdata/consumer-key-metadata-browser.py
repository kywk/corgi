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


base, project_id, key_id, issue_path, backfill_path = sys.argv[1:]
keys_path = f"/v1/admin/projects/{project_id}/keys"
issue = json.loads(Path(issue_path).read_text())
backfill = json.loads(Path(backfill_path).read_text())
step = "open the Key list"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            page = browser.new_page(viewport={"width": 390, "height": 844})
            page.goto(f"{base}/#projects/{project_id}/keys")
            page.wait_for_load_state("networkidle")
            legacy = page.get_by_role("row").filter(has=page.locator("th > code").filter(has_text=key_id))
            expect(legacy.get_by_text("中繼資料未指定", exact=True)).to_be_visible()
            expect(legacy.get_by_role("button", name="輪替 fixture-key")).to_have_count(0)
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
            for control in (environment, *fields.values()):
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
            workspace = form.get_by_role("checkbox", name="Reports reports")
            tab_to(page, workspace)
            page.keyboard.press("Space")
            submit = form.get_by_role("button", name="核發", exact=True)
            tab_to(page, submit)
            with page.expect_response(response_for("POST", keys_path)) as result:
                page.keyboard.press("Enter")
            assert result.value.status == 201 and result.value.headers.get("deprecation") is None
            assert all(result.value.request.post_data_json[field] == value for field, value in issue.items())
            expect(page.get_by_role("heading", name="已核發 API Key", exact=True)).to_be_focused()
            tab_to(page, page.get_by_role("button", name="關閉憑證", exact=True))
            page.keyboard.press("Enter")
            issued = page.get_by_role("row").filter(has_text=issue["name"])
            expect(issued.get_by_text(issue["owner_actor_id"], exact=True)).to_be_visible()
            expect(issued.get_by_text("非正式環境", exact=True)).to_be_visible()

            step = "filter and backfill the legacy Key"
            filter_control = page.get_by_label("中繼資料", exact=True)
            tab_to(page, filter_control)
            filter_control.select_option("incomplete")
            expect(filter_control).to_have_value("incomplete")
            expect(issued).to_have_count(0)
            editor = legacy.get_by_role("button", name="編輯 fixture-key 的中繼資料")
            tab_to(page, editor)
            page.keyboard.press("Enter")
            edit = page.get_by_role("form", name="編輯 Key 中繼資料", exact=True)
            backfill_environment = edit.get_by_role("combobox", name="補登環境", exact=True)
            tab_to(page, backfill_environment)
            backfill_environment.select_option(backfill["environment"])
            for field, control in metadata_fields(edit).items():
                type_value(page, control, backfill[field])
            save = edit.get_by_role("button", name="儲存中繼資料", exact=True)
            tab_to(page, save)
            with page.expect_response(response_for("PATCH", f"{keys_path}/{key_id}")) as result:
                page.keyboard.press("Enter")
            assert result.value.status == 200 and result.value.json()["metadata_complete"] is True
            expect(legacy).to_have_count(0)
            tab_to(page, filter_control)
            filter_control.select_option("complete")
            expect(filter_control).to_have_value("complete")
            expect(legacy.get_by_role("button", name="輪替 fixture-key")).to_be_visible()
            check_width(page)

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
            type_value(page, lifetime, "21")
            tab_to(page, settings.get_by_role("button", name="儲存設定", exact=True))
            with page.expect_response(response_for("PUT", "/v1/admin/governance-settings")) as result:
                page.keyboard.press("Enter")
            assert result.value.status == 200
            assert result.value.json()["non_prod_max_days"] == 21
            expect(page.get_by_role("status")).to_contain_text("治理設定已儲存")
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
