"""Exercise actual Gateway evaluation routes from the built Admin UI."""

import json
import os
from pathlib import Path
import sys

from playwright.sync_api import expect, sync_playwright


def capture(page, name):
    destination = os.environ.get("GATEWAY_EVALUATION_SCREENSHOTS")
    if destination:
        page.screenshot(path=str(Path(destination) / f"{name}.png"))


def main():
    base, draft_id = sys.argv[1:]
    entry = f"{base}/#company-agents?agent_id=evaluation-fixture"
    evaluation_page = f"{base}/#company-agents/evaluation-fixture/evaluation"
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(
            executable_path=os.environ.get("GATEWAY_TEST_BROWSER_EXECUTABLE"), headless=True
        )
        video_dir = os.environ.get("GATEWAY_EVALUATION_VIDEO_DIR")
        writer = browser.new_page(
            extra_http_headers={"X-Test-Release-Actor": "evaluation-writer"},
            viewport={"width": 1440, "height": 1050},
            record_video_dir=video_dir,
        )
        errors = []
        writer.on("pageerror", lambda error: errors.append(error))
        writer.goto(entry)
        writer.wait_for_load_state("networkidle")
        writer.get_by_role("link", name="開啟版本試跑").press("Enter")
        expect(writer.get_by_role("heading", name="Agent 版本試跑")).to_be_visible()
        writer.get_by_role("button", name="建立案例", exact=True).press("Enter")
        writer.get_by_label("案例名稱").fill("瀏覽器端對照案例")
        writer.get_by_label("資料來源").select_option("synthetic")
        writer.get_by_label("案例輸入（JSON）").fill('{"text":"synthetic input from browser"}')
        writer.get_by_label("通過條件").select_option("equals")
        writer.get_by_label("預期文字").fill("improved result")
        writer.get_by_text("工具替身 JSON", exact=True).click()
        writer.get_by_label("工具替身（選填）").fill(json.dumps([{
            "id": "records.read", "name": "read_record", "description": "Read synthetic record",
            "parameters": {"type": "object"}, "response": {"value": "fixture-only"},
        }]))
        writer.get_by_role("button", name="儲存案例版本").click()
        expect(writer.get_by_text("已儲存測試集第 1 版", exact=False)).to_be_visible()
        expect(writer.get_by_label("基準版本")).to_be_visible()
        writer.reload()
        expect(writer.get_by_text("瀏覽器端對照案例", exact=True)).to_be_visible()
        writer.get_by_label("基準版本").select_option("revision-1")
        writer.get_by_label("比較版本").select_option(draft_id)
        writer.get_by_role("button", name="預估試跑費用").click()
        expect(writer.get_by_text("試跑費用上限", exact=True)).to_be_visible()
        expect(writer.get_by_text("這個範圍還沒有試跑紀錄。")).to_be_visible()
        writer.locator(".evaluation-quote").scroll_into_view_if_needed()
        capture(writer, "evaluation-quote-desktop")
        writer.get_by_role("button", name="確認費用並送出試跑").click()
        expect(writer.get_by_text("試跑完成", exact=True)).to_be_visible(timeout=15000)
        expect(writer.get_by_text("original result", exact=True)).to_be_visible()
        expect(writer.get_by_text("improved result", exact=True)).to_be_visible()
        expect(writer.get_by_text("改善 1", exact=False)).to_be_visible()
        expect(writer.get_by_text("TWD 0.075", exact=False).first).to_be_visible()
        comparison = writer.locator(".evaluation-case-comparison > div")
        assert comparison.nth(0).bounding_box()["y"] == comparison.nth(1).bounding_box()["y"]
        writer.get_by_text("案例影響估計", exact=True).scroll_into_view_if_needed()
        capture(writer, "evaluation-comparison-desktop")
        assert not errors, "unexpected browser runtime errors"
        if video_dir:
            video = writer.video
            writer.context.close()
            video.save_as(str(Path(video_dir) / "evaluation-workflow.webm"))
            video.delete()

        reader = browser.new_page(
            extra_http_headers={"X-Test-Release-Actor": "evaluation-reader"},
            viewport={"width": 390, "height": 844},
        )
        reader.goto(evaluation_page)
        expect(reader.get_by_role("button", name="編輯案例")).to_have_count(0)
        expect(reader.get_by_role("button", name="預估試跑費用")).to_have_count(0)
        reader.get_by_role("button", name="查看試跑", exact=False).press("Enter")
        expect(reader.get_by_text("improved result", exact=True)).to_be_visible()
        comparison = reader.locator(".evaluation-case-comparison > div")
        assert comparison.nth(1).bounding_box()["y"] > comparison.nth(0).bounding_box()["y"]
        reader.locator(".evaluation-case-comparison").scroll_into_view_if_needed()
        assert reader.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
        capture(reader, "evaluation-comparison-mobile")

        revoked = browser.new_page(extra_http_headers={"X-Test-Release-Actor": "evaluation-revoked"})
        revoked.goto(evaluation_page)
        expect(revoked.get_by_text("試跑結果需由具名", exact=False)).to_be_visible()
        expect(revoked.get_by_text("瀏覽器端對照案例", exact=True)).to_have_count(0)
        expect(revoked.get_by_role("button", name="查看試跑", exact=False)).to_have_count(0)
        browser.close()
    print("Playwright verified saved cases after reload, explicit cost confirmation, two real runtime results, and scoped desktop/mobile reads.")


if __name__ == "__main__":
    main()
