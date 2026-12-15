"""Exercise the GA8 keyboard journey on the built admin UI at 390px."""

import json
import os
from pathlib import Path
import sys
from traceback import extract_tb

from playwright.sync_api import expect, sync_playwright

from consumer_key_form import configure_grants, tab_to, type_value


def assert_mobile(page, target):
    assert page.evaluate("innerWidth === 390 && document.documentElement.scrollWidth <= 390")
    assert target.bounding_box()["height"] >= 44


def by_project(grants):
    return sorted(grants, key=lambda grant: grant["projectId"])


def post_to(path):
    return lambda response: response.request.method == "POST" and response.url.endswith(path)


requester_base, reviewer_base, project, other, revision, example_path = sys.argv[1:]
example = json.loads(Path(example_path).read_text())
requests_path = f"/v1/admin/workspaces/reports/key-requests"
step = "require a Workspace scope for the applicant form"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            requester = browser.new_page(timezone_id="UTC", viewport={"width": 390, "height": 844}, has_touch=True)
            requester.goto(f"{requester_base}/#key-requests/new?workspace_id=unknown")
            expect(requester.get_by_text("目前無法存取這個頁面", exact=True)).to_be_visible()
            form = requester.get_by_role("form", name="申請資料", exact=True)
            expect(form).to_have_count(0)

            step = "open the applicant form from the Workspace API Keys"
            requester.goto(f"{requester_base}/#api-keys?workspace_id=reports")
            requester.wait_for_load_state("networkidle")
            keys = requester.get_by_role("region", name="API Keys", exact=True)
            tab_to(requester, keys.get_by_role("link", name="申請正式環境 Key", exact=True))
            requester.keyboard.press("Enter")
            expect(form.get_by_role("heading")).to_be_focused()
            submit = form.get_by_role("button", name="送出申請", exact=True)
            assert_mobile(requester, submit)

            step = "validate and submit the production Key request"
            for name, label in (("name", "名稱"), ("owner", "負責人 ID"),
                                ("owningTeam", "所屬團隊"), ("description", "用途說明")):
                target = form.get_by_role("textbox", name=label, exact=True)
                type_value(requester, target, example[name])
            expect(submit).to_be_disabled()
            example["revision"] = int(revision)
            configure_grants(requester, form, example, (project, other))
            tab_to(requester, submit)
            with requester.expect_response(post_to(requests_path)) as saved:
                requester.keyboard.press("Enter")
            assert saved.value.status == 201 and saved.value.request.post_data_json == example
            pending = saved.value.json()
            assert pending["status"] == "pending" and "token" not in pending
            assert pending["workspaceId"] == "reports"
            assert by_project(pending["grants"]) == by_project(example["grants"])
            expect(requester.get_by_role("heading", name="申請內容", exact=True)).to_be_focused()
            expect(requester.get_by_role("button", name="核准申請", exact=True)).to_have_count(0)
            expect(requester.get_by_role("button", name="駁回申請", exact=True)).to_have_count(0)

            step = "open the reviewer queue and filter pending requests"
            reviewer = browser.new_page(viewport={"width": 390, "height": 844}, has_touch=True)
            reviewer.goto(f"{reviewer_base}/#api-keys?workspace_id=reports")
            reviewer.wait_for_load_state("networkidle")
            tab_to(reviewer, reviewer.get_by_role("button", name="導覽", exact=True))
            reviewer.keyboard.press("Enter")
            tab_to(reviewer, reviewer.get_by_role("link", name="Key 申請單", exact=True))
            reviewer.keyboard.press("Enter")
            queue = reviewer.get_by_role("region", name="審核佇列", exact=True)
            filters = queue.get_by_role("group", name="申請狀態")
            tab_to(reviewer, filters.get_by_role("radio", name="全部", exact=True))
            reviewer.keyboard.press("ArrowRight")
            expect(filters.get_by_role("radio", name="待審核", exact=True)).to_be_checked()
            row_link = queue.get_by_role("link", name=example["name"], exact=True)
            assert_mobile(reviewer, row_link)
            tab_to(reviewer, row_link)
            reviewer.keyboard.press("Enter")

            step = "approve as a second administrator"
            approve = reviewer.get_by_role("button", name="核准申請", exact=True)
            expect(reviewer.get_by_role("heading", name="申請內容", exact=True)).to_be_focused()
            tab_to(reviewer, approve)
            reviewer.keyboard.press("Enter")
            approval = reviewer.get_by_role("form", name="核准申請", exact=True)
            expect(approval.get_by_role("heading")).to_be_focused()
            type_value(reviewer, approval.get_by_role("textbox", name="審核備註"), "已確認範圍")
            tab_to(reviewer, approval.get_by_role("button", name="確認核准", exact=True))
            item_path = requests_path + "/" + pending["id"]
            with reviewer.expect_response(post_to(item_path + "/approve")) as decided:
                reviewer.keyboard.press("Enter")
            assert decided.value.status == 200 and "token" not in decided.value.json()
            expect(reviewer.get_by_text("待領取", exact=True)).to_be_visible()
            expect(reviewer.get_by_role("button", name="領取正式環境 Key", exact=True)).to_have_count(0)

            step = "claim once and verify credentials disappear on navigation"
            requester.reload()
            requester.wait_for_load_state("networkidle")
            claim = requester.get_by_role("button", name="領取正式環境 Key", exact=True)
            claim.wait_for(state="visible")
            assert_mobile(requester, claim)
            tab_to(requester, claim)
            with requester.expect_response(post_to(item_path + "/issue")) as issued:
                requester.keyboard.press("Enter")
            assert issued.value.status == 201 and issued.value.headers.get("cache-control") == "no-store"
            delivery = issued.value.json()
            private_value = delivery["token"]
            assert private_value.startswith("corgi_live_")
            assert by_project(delivery["key"]["grants"]) == by_project(pending["grants"])
            replay = requester.request.post(requester_base + item_path + "/issue",
                                            data={"revision": delivery["key"]["revision"]})
            assert replay.status == 409 and private_value not in replay.text()
            credential = requester.locator(".admin-token-value")
            expect(requester.get_by_role("heading", name="已領取正式環境 Key", exact=True)).to_be_focused()
            assert credential.count() == 1 and credential.text_content() == private_value
            assert requester.evaluate("value => [location.href, ...Object.values(localStorage), ...Object.values(sessionStorage)].every(entry => !entry.includes(value))", private_value)
            back = requester.get_by_role("link", name="返回審核佇列", exact=True)
            assert_mobile(requester, back)
            tab_to(requester, back)
            requester.keyboard.press("Enter")
            expect(requester.get_by_role("link", name=example["name"], exact=True)).to_be_focused()
            expect(credential).to_have_count(0)
            requester.keyboard.press("Enter")
            claimed = requester.get_by_role("region", name="申請內容", exact=True).get_by_text("已領取", exact=True)
            expect(claimed).to_be_visible()
            expect(credential).to_have_count(0)
            requester.reload()
            expect(claimed).to_be_visible()
            expect(credential).to_have_count(0)
            expect(claim).to_have_count(0)
        finally:
            browser.close()
except Exception as error:
    line = [f.lineno for f in extract_tb(error.__traceback__) if "consumer" in f.filename]
    print(f"FAIL {step} ({type(error).__name__}, line {line})", file=sys.stderr)
    sys.exit(1)

print("PASS GA8 applicant, review queue and claim at 390px with keyboard")
