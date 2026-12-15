"""Exercise Rudy's evidence gates in the built workbench and real Gateway."""

import json
import os
from pathlib import Path
import re
import sys

from playwright.sync_api import expect, sync_playwright


def capture(page, name):
    directory = os.environ.get("GATEWAY_RUDY_APPLY_SCREENSHOTS")
    if directory:
        page.screenshot(path=str(Path(directory) / f"{name}.png"), full_page=True)


def workspace(page):
    panel = page.get_by_role("region", name="建立空 Workspace")
    panel.get_by_label("Workspace ID").fill("empty-workspace")
    panel.get_by_role("button", name="預檢 Workspace").press("Enter")
    expect(panel.get_by_text("範圍與預算預檢已通過。")).to_be_visible()
    page.reload()
    panel.get_by_role("checkbox", name="確認建立此 Workspace。").check()
    panel.get_by_role("button", name="確認建立 Workspace").press("Enter")
    expect(panel.get_by_text("已建立空 Workspace。")).to_be_visible()
    expect(panel.get_by_role("link", name="前往 Workspace")).to_be_visible()
    capture(page, "workspace-applied")
    receipt_url = page.url
    panel.get_by_role("link", name="前往 Workspace").click()
    expect(page).to_have_url(re.compile(r"workspace_id=empty-workspace"))
    expect(page.get_by_role("heading", name="此 Workspace 尚無 Project")).to_be_visible()
    page.goto(receipt_url)


def models(page, endpoint, initial_key, rotated_key):
    page.get_by_role("link", name="預檢其他 Workspace").click()
    page.get_by_text("接入新的 OpenAI 相容 Gateway").click()
    draft = page.get_by_role("region", name="Gateway 草稿")
    draft.get_by_label("Provider ID").fill("fixture-compare")
    draft.get_by_label("顯示名稱").fill("Fixture")
    draft.get_by_label("Gateway API 基底 URL").fill(endpoint + "/v1")
    draft.get_by_label("Gateway 憑證").fill(initial_key)
    draft.get_by_role("button", name="儲存 Gateway 草稿").click()
    page.get_by_role("button", name="探索模型清冊").click()
    expect(page.get_by_text("連線成功，已找到 2 個模型。")).to_be_visible()
    page.get_by_role("combobox", name="指定模型", exact=True).select_option("fixture/model-a")
    page.get_by_role("checkbox", name="我確認向上游發送實際推論").check()
    page.get_by_role("button", name="實測指定模型", exact=True).click()
    comparison = page.get_by_role("region", name="模型版本比較")
    expect(comparison.get_by_text("通過", exact=True)).to_be_visible()

    draft.get_by_label("Gateway API 基底 URL").fill(endpoint + "/v2")
    draft.get_by_label("Gateway 憑證").fill(rotated_key)
    draft.get_by_role("button", name="儲存 Gateway 草稿").click()
    expect(comparison.get_by_role("heading", name="目前連線 v2")).to_be_visible()
    expect(comparison.get_by_text("尚未驗證", exact=True)).to_be_visible()
    expect(page.get_by_role("button", name="確認並啟用")).to_have_count(0)

    page.get_by_role("button", name="探索模型清冊").click()
    expect(page.get_by_text("連線成功，已找到 2 個模型。")).to_be_visible()
    page.get_by_role("combobox", name="指定模型", exact=True).select_option("fixture/model-a")
    page.get_by_role("checkbox", name="我確認向上游發送實際推論").check()
    page.get_by_role("button", name="實測指定模型", exact=True).click()
    expect(comparison.get_by_text("通過", exact=True)).to_have_count(2)
    expect(comparison.get_by_role("link")).to_have_count(2)
    expect(page.get_by_role("button", name="確認並啟用")).to_be_visible()
    comparison.scroll_into_view_if_needed()
    capture(page, "model-comparison")


def fill_case(case, name):
    case.get_by_label("案例名稱").fill(name)
    case.get_by_label("案例輸入（JSON）").fill(json.dumps({"record": name}))
    case.get_by_label("預期文字").fill("verified synthetic result")
    case.get_by_label("工具替身（JSON 陣列）").fill(json.dumps([{
        "id": "records.read", "name": "read_record",
        "parameters": {"type": "object"}, "response": {"value": "fixture-only"},
    }]))


def run_case(page, comparison):
    comparison.get_by_role("button", name="預檢選取的案例").press("Enter")
    expect(page.get_by_role("heading", name="試跑紀錄")).to_be_focused()
    expect(page.get_by_text("待確認費用", exact=True)).to_be_visible()
    page.get_by_role("button", name="確認費用並開始試跑").press("Enter")
    expect(page.get_by_text("試跑完成", exact=True)).to_be_visible(timeout=12000)
    page.get_by_role("link", name="返回試跑與歷程").click()
    expect(comparison).to_be_visible()


def evidence(page, base, resource, draft, project_id):
    page.goto(f"{base}/#projects/{project_id}/agent-resources?workspace_id=alpha&resource_id={resource}")
    page.get_by_role("link", name="隔離試跑").press("Enter")
    form = page.get_by_role("region", name=f"試跑草稿第 {draft} 版")
    form.get_by_role("combobox", name="Workspace", exact=True).select_option("alpha")
    form.get_by_role("combobox", name="試跑 Worker").select_option("sandbox-a")
    form.get_by_role("combobox", name="測試模型").select_option(label="sandbox-provider · fixture-model · TWD")
    form.get_by_label("本次費用上限（TWD）").fill("0.20")
    fill_case(form.get_by_role("group", name="案例 1"), "先跑的合成案例")
    form.get_by_role("button", name="新增案例").click()
    fill_case(form.get_by_role("group", name="案例 2"), "後跑的合成案例")
    with page.expect_response(lambda reply: reply.request.method == "PUT" and reply.url.endswith("/sandbox/evidence")) as saved:
        form.get_by_role("button", name="儲存發布必要案例").click()
    assert saved.value.ok, saved.value.text()
    settings = saved.value.request.post_data_json["settings"]
    assert (settings["provider_id"], settings["model_id"], settings["input_kind"]) == ("sandbox-provider", "fixture-model", "synthetic"), settings
    comparison = page.get_by_role("region", name="必要案例與版本比較")
    expect(comparison.get_by_text("草稿已通過 0／2 項必要案例。")).to_be_visible()

    comparison.get_by_label("重驗對象").select_option("baseline")
    comparison.get_by_role("checkbox", name="選取案例 後跑的合成案例").uncheck()
    run_case(page, comparison)
    row = comparison.get_by_role("row", name=re.compile("先跑的合成案例"))
    expect(row.get_by_text("通過", exact=True)).to_have_count(1)
    comparison.get_by_role("checkbox", name="選取案例 後跑的合成案例").uncheck()
    run_case(page, comparison)
    expect(row.get_by_text("通過", exact=True)).to_have_count(2)
    expect(comparison.get_by_role("checkbox", name="選取案例 先跑的合成案例")).not_to_be_checked()
    expect(comparison.get_by_role("checkbox", name="選取案例 後跑的合成案例")).to_be_checked()
    page.set_viewport_size({"width": 390, "height": 844})
    expect(comparison.get_by_text("草稿已通過 1／2 項必要案例。")).to_be_visible()
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    assert comparison.get_by_role("region", name="必要案例與兩版結果").evaluate(
        "element => element.scrollWidth <= element.clientWidth"
    ), "手機上應同時看得到發布版與草稿欄位"
    capture(page, "selective-retest-mobile")
    run_case(page, comparison)
    expect(comparison.get_by_text("草稿已通過 2／2 項必要案例。")).to_be_visible()
    page.set_viewport_size({"width": 1440, "height": 1050})
    capture(page, "resource-comparison")
    comparison.get_by_role("link", name="前往版本與管理").click()
    page.get_by_role("button", name="執行預檢").click()
    expect(page.get_by_text("等待另一位具名管理者覆核。")).to_be_visible()
    expect(page.get_by_role("button", name="核准草稿")).to_have_count(0)


def main():
    base, resource, draft, endpoint, initial_key, rotated_key, project_id = sys.argv[1:]
    with sync_playwright() as p:
        browser = p.chromium.launch(
            headless=True, executable_path=os.environ.get("GATEWAY_TEST_BROWSER_EXECUTABLE")
        )
        author = browser.new_context(extra_http_headers={"X-Test-Release-Actor": "sandbox-author"},
                                     viewport={"width": 1280, "height": 960})
        page = author.new_page()
        page.set_default_timeout(8000)
        errors = []
        page.on("pageerror", lambda error: errors.append(error))
        page.goto(f"{base}/#rudy")
        page.wait_for_load_state("networkidle")
        page.get_by_text("預檢並建立 Workspace").click()
        workspace(page)
        models(page, endpoint, initial_key, rotated_key)
        evidence(page, base, resource, draft, project_id)

        reviewer = browser.new_context(extra_http_headers={"X-Test-Release-Actor": "sandbox-peer"},
                                       viewport={"width": 1440, "height": 1050})
        peer = reviewer.new_page()
        peer.set_default_timeout(8000)
        peer.on("pageerror", lambda error: errors.append(error))
        resource_path = f"/v1/admin/workspaces/alpha/projects/{project_id}/agent-resources/{resource}"
        with peer.expect_response(lambda reply: reply.request.method == "GET" and reply.url.endswith(f"{resource_path}/draft")) as review:
            peer.goto(page.url)
        assert review.value.ok, review.value.status
        expect(peer.get_by_role("heading", name="發布必要案例 · 方案 v1")).to_be_visible()
        peer.get_by_role("button", name="核准草稿", exact=True).press("Enter")
        expect(peer.get_by_role("button", name="確認發布 v2")).to_be_visible()
        capture(peer, "named-approval")
        with peer.expect_response(lambda reply: reply.request.method == "GET" and reply.url.endswith(f"{resource_path}/versions/2")) as version:
            peer.get_by_role("button", name="確認發布 v2").press("Enter")
        assert version.value.ok, version.value.status
        expect(peer).to_have_url(f"{base}/#projects/{project_id}/agent-resources?workspace_id=alpha&resource_id={resource}&revision=2")
        expect(peer.get_by_text("預檢編號", exact=False)).to_be_visible()
        expect(peer.get_by_role("table", name="發布必要案例").get_by_text("通過", exact=True)).to_have_count(2)
        assert not errors, errors
        browser.close()
        print("Workspace, model comparison, selective trials and named release verified")


if __name__ == "__main__":
    main()
