"""Verify the Key handover list and claim against the real admin UI and Gateway."""

import json
import os
import sys
import traceback

from playwright.sync_api import expect, sync_playwright


def tab_to(page, target):
    expect(target).to_be_enabled()
    for _ in range(80):
        if target.evaluate("node => node === document.activeElement"):
            assert target.evaluate("node => node.matches(':focus-visible')")
            return
        page.keyboard.press("Tab")
    raise RuntimeError("keyboard focus did not reach the control")


def verify_width(page, container):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert container.evaluate("node => node.scrollWidth <= node.clientWidth")
    box = container.bounding_box()
    assert box and box["x"] >= 0 and box["x"] + box["width"] <= page.viewport_size["width"]


base, workspace, lineage, key_name, actor, example_path, revision = sys.argv[1:]
with open(example_path, encoding="utf-8") as file:
    claim_body = json.load(file)["claim"]
claim_body["revision"] = int(revision)

step = "launch Chromium"
try:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"))
        try:
            for width in (1280, 390):
                step = f"{width}px filter pending Key handovers"
                page = browser.new_page(viewport={"width": width, "height": 844})
                page.goto(f"{base}/#api-keys?workspace_id={workspace}")
                page.wait_for_load_state("networkidle")

                table = page.get_by_role("region", name="已核發的 API Keys", exact=True)
                row = table.get_by_role("row").filter(has=page.get_by_text(lineage, exact=True))
                non_pending = table.get_by_role("rowheader").filter(has_text="fixture-key")
                handover = page.get_by_role("combobox", name="交接狀態", exact=True)
                claim = row.get_by_role("button", name=f"接手 {key_name}", exact=True)
                expect(table).to_be_visible()
                expect(non_pending).to_be_visible()
                tab_to(page, handover)
                page.keyboard.press("Space")
                page.keyboard.press("End")
                page.keyboard.press("Enter")
                expect(handover).to_have_value("pending")
                expect(row.get_by_text("待交接", exact=True)).to_be_visible()
                expect(non_pending).to_have_count(0)
                if width == 390:
                    verify_width(page, table)
                    assert handover.bounding_box()["height"] >= 44
                    assert claim.bounding_box()["height"] >= 44

                step = f"{width}px open and cancel the claim"
                tab_to(page, claim)
                page.keyboard.press("Enter")
                dialog = page.get_by_role("dialog", name="接手 Key", exact=True)
                team = dialog.get_by_role("textbox", name="新所屬團隊", exact=True)
                expect(team).to_be_focused()
                expect(dialog.get_by_text(key_name, exact=True)).to_be_visible()
                if width == 390:
                    verify_width(page, dialog)
                page.keyboard.press("Escape")
                expect(dialog).to_have_count(0)
                expect(claim).to_be_focused()

                if width == 390:
                    step = "390px confirm and verify the new owner"
                    page.keyboard.press("Enter")
                    expect(team).to_be_focused()
                    page.keyboard.insert_text(claim_body["owningTeam"])
                    tab_to(page, dialog.get_by_role("button", name="確認接手", exact=True))
                    with page.expect_response(lambda response: response.url.endswith(f"/v1/admin/workspaces/{workspace}/api-keys/{lineage}/claim")
                                              and response.request.method == "POST") as response:
                        page.keyboard.press("Enter")
                    assert response.value.status == 200
                    assert response.value.request.post_data_json == claim_body
                    expect(page.get_by_text(f"已接手「{key_name}」。", exact=True)).to_be_visible()
                    expect(page.get_by_role("heading", name="目前沒有待交接的 API Keys")).to_be_visible()
                    expect(handover).to_be_focused()
                    page.keyboard.press("Space")
                    page.keyboard.press("Home")
                    page.keyboard.press("Enter")
                    expect(handover).to_have_value("")
                    expect(row.get_by_text(actor, exact=True)).to_be_visible()
                    expect(row.get_by_text(claim_body["owningTeam"], exact=True)).to_be_visible()
                    expect(claim).to_have_count(0)
                page.close()
        finally:
            browser.close()
except Exception as error:
    frames = [frame for frame in traceback.extract_tb(error.__traceback__) if frame.filename == __file__]
    line = frames[-1].lineno if frames else "?"
    print(f"FAIL {step} (line {line}, {type(error).__name__})", file=sys.stderr)
    sys.exit(1)

print("PASS Key handover filter and cancel at 1280px and 390px, claim at 390px")
