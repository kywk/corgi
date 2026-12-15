"""Drive the built Workbench and the real Gateway sandbox API."""

import json
import os
from pathlib import Path
import sys

from playwright.sync_api import expect, sync_playwright


def capture(page, name):
    directory = os.environ.get("GATEWAY_RUDY_SANDBOX_SCREENSHOTS")
    if directory:
        page.screenshot(path=str(Path(directory) / f"{name}.png"), full_page=True)


MODEL = ("sandbox-provider", "fixture-model")


def prepare(page, worker, model):
    form = page.locator(".rudy-sandbox form")
    expect(form).to_be_visible()
    form.get_by_role("combobox", name="Workspace", exact=True).select_option("alpha")
    worker_control = form.get_by_role("combobox", name="試跑 Worker", exact=True)
    model_control = form.get_by_role("combobox", name="測試模型", exact=True)
    if worker is None:
        worker_control.select_option(label="自動選擇")
    else:
        worker_control.select_option(worker)
    model_control.select_option(label=f"{model[0]} · {model[1]} · TWD" if model else "自動選擇")
    page.get_by_label("本次費用上限").fill("0.20")
    page.get_by_label("案例名稱").fill("首版 Skill 合成案例")
    page.get_by_label("案例輸入（JSON）").fill('{"record":"browser synthetic"}')
    page.get_by_label("文字斷言").select_option("output_equals")
    page.get_by_label("預期文字").fill("verified synthetic result")
    page.get_by_label("工具替身（JSON 陣列）").fill(json.dumps([{
        "id": "records.read", "name": "read_record", "parameters": {"type": "object"},
        "response": {"value": "fixture-only"},
    }]))
    page.get_by_label("其他斷言（JSON 陣列）").fill(json.dumps([
        {"kind": "fixture_called", "expected": "records.read"},
        {"kind": "external_result", "expected": "測試站工單識別"},
    ]))
    with page.expect_response(lambda reply: reply.request.method == "POST" and reply.url.endswith("/sandbox/runs")) as sent:
        page.get_by_role("button", name="預檢與估算費用").press("Enter")
    response = sent.value
    assert response.status == 201, response.text()
    body = response.request.post_data_json
    assert body["input_kind"] == "synthetic" and "workspace_id" not in body, body
    provider_id, model_id = model or (None, None)
    for key, target in (("worker_id", worker), ("provider_id", provider_id), ("model_id", model_id)):
        if target is None:
            assert key not in body, body
        else:
            assert body[key] == target, body
    expect(page.get_by_role("heading", name="試跑紀錄")).to_be_focused()
    return response.json()


def main():
    base, resource, project_id = sys.argv[1:]
    with sync_playwright() as p:
        browser = p.chromium.launch(
            headless=True, executable_path=os.environ.get("GATEWAY_TEST_BROWSER_EXECUTABLE")
        )
        context = browser.new_context(extra_http_headers={"X-Test-Release-Actor": "sandbox-author"},
                                      viewport={"width": 1440, "height": 1050})
        page = context.new_page()
        page.set_default_timeout(7000)
        errors = []
        page.on("pageerror", lambda error: errors.append(error))
        page.goto(f"{base}/#projects/{project_id}/agent-resources?workspace_id=alpha&resource_id={resource}")
        page.wait_for_load_state("networkidle")
        expect(page.get_by_text("尚未發布", exact=True).first).to_be_visible()
        page.get_by_role("link", name="隔離試跑").press("Enter")
        expect(page.get_by_role("heading", name="試跑草稿第 1 版")).to_be_visible()
        expect(page.locator(".rudy-sandbox form")).to_be_visible()
        capture(page, "rudy-sandbox-form")

        offline = prepare(page, "sandbox-b", MODEL)
        assert offline["target_worker_id"] == "sandbox-b" and offline["reason_code"] == "worker_offline", offline
        expect(page.get_by_text("Worker 目前離線。", exact=False)).to_be_visible()
        expect(page.get_by_role("button", name="確認費用並開始試跑")).to_have_count(0)
        page.get_by_role("link", name="返回試跑與歷程").click()

        prepare(page, "sandbox-a", MODEL)
        expect(page.get_by_text("Project 費用硬上限", exact=True)).to_be_visible()
        expect(page.get_by_text("TWD 0.25", exact=True)).to_be_visible()
        expect(page.get_by_text("TWD 0.16864", exact=True)).to_be_visible()
        capture(page, "rudy-sandbox-preflight")
        run_url = page.url
        page.reload()
        page.get_by_role("button", name="確認費用並開始試跑").press("Enter")
        expect(page.get_by_text("試跑完成", exact=True)).to_be_visible(timeout=12000)
        expect(page.get_by_text("已掛載草稿 SHA-256", exact=True)).to_be_visible()
        expect(page.get_by_text("sandbox-a", exact=True)).to_have_count(2)
        expect(page.get_by_text("通過", exact=True)).to_have_count(2)
        expect(page.get_by_text("真實測試站的結果尚未驗證。", exact=True)).to_be_visible()
        expect(page.get_by_text("TWD 0.00075", exact=True)).to_be_visible()
        expect(page.get_by_text("已回收", exact=True)).to_have_count(2)
        capture(page, "rudy-sandbox-result")

        mobile = context.new_page()
        mobile.set_viewport_size({"width": 390, "height": 844})
        mobile.goto(run_url)
        expect(mobile.get_by_text("試跑完成", exact=True)).to_be_visible()
        assert mobile.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
        assert not errors, errors
        capture(mobile, "rudy-sandbox-mobile")

        page.get_by_role("link", name="返回試跑與歷程").click()
        automatic = prepare(page, None, None)
        assert automatic["auto_worker"] and automatic["auto_model"], automatic
        assert automatic["target_worker_id"] == "sandbox-a" and (automatic["target_provider_id"], automatic["target_model_id"]) == MODEL, automatic
        assert "actual_worker_id" not in automatic, automatic
        expect(page.get_by_text("自動選擇的 Worker", exact=True)).to_be_visible()
        expect(page.get_by_text("自動選擇的模型", exact=True)).to_be_visible()
        expect(page.get_by_text("sandbox-provider · fixture-model", exact=True)).to_be_visible()
        expect(page.get_by_text("TWD 0.16864", exact=True)).to_be_visible()
        page.get_by_role("button", name="確認費用並開始試跑").press("Enter")
        expect(page.get_by_text("試跑完成", exact=True)).to_be_visible(timeout=12000)
        page.reload()
        expect(page.get_by_text("試跑完成", exact=True)).to_be_visible()
        expect(page.get_by_text("sandbox-a", exact=True)).to_have_count(2)
        expect(page.get_by_text("TWD 0.00075", exact=True)).to_be_visible()
        capture(page, "rudy-sandbox-auto-result")
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    main()
