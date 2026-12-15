"""Exercise live Rudy chat, private history and handoff in the built Workbench."""

import json
import os
from pathlib import Path
import sys
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


TASK_PAGE = f"#tasks/rudy-task?workspace_id=ws-notes&project_id={sys.argv[2]}"
PRIVATE_QUESTION = "私人提問 fixture private prompt"
FOLLOW_UP = "請核對接下來的操作。"


def capture(page, dialog, name):
    page.evaluate("() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))")
    assert page.evaluate("document.documentElement.scrollWidth <= window.innerWidth")
    assert dialog.evaluate("element => element.scrollWidth <= element.clientWidth")
    directory = os.environ.get("GATEWAY_RUDY_HISTORY_SCREENSHOTS")
    if directory:
        path = Path(directory)
        path.mkdir(parents=True, exist_ok=True)
        page.screenshot(path=str(path / f"{name}.png"))


def open_rudy(page):
    page.get_by_role("button", name="Rudy", exact=True).press("Enter")
    rudy = page.get_by_role("dialog", name="Rudy", exact=True)
    expect(rudy.get_by_role("heading", name="Rudy", exact=True)).to_be_focused()
    return rudy


def ask(panel, question, answer):
    chat = panel.get_by_role("region", name="與 Rudy 對話")
    chat.get_by_label("詢問 Rudy").fill(question)
    chat.get_by_role("button", name="送出問題").press("Enter")
    receipt = chat.get_by_role("article", name="客服工作").last
    expect(receipt).to_contain_text(question)
    expect(receipt).to_contain_text(answer)


def delete_conversation(panel):
    panel.get_by_role("button", name="刪除私人對話").press("Enter")
    confirmation = panel.get_by_role("dialog", name="刪除私人對話？")
    expect(confirmation.get_by_role("button", name="保留對話")).to_be_focused()
    confirmation.press("Escape")
    expect(confirmation).to_have_count(0)
    expect(panel.get_by_role("button", name="刪除私人對話")).to_be_focused()
    panel.get_by_role("button", name="刪除私人對話").press("Enter")
    confirmation.get_by_role("button", name="確認刪除").click()
    expect(panel.get_by_role("status").filter(has_text="已刪除私人對話。")).to_be_visible()


def receive(browser, base, link, token, width):
    context = browser.new_context(viewport={"width": width, "height": 920})
    context.add_cookies([{
        "name": "gateway_admin_session", "value": token,
        "domain": urlsplit(base).hostname, "path": "/v1/admin",
    }])
    page = context.new_page()
    page.set_default_timeout(8000)
    page.goto(link)
    return page, page.get_by_role("dialog", name="Rudy 診斷交接")


def main():
    base = sys.argv[1]
    tokens = json.load(sys.stdin)
    answer = tokens["answer"]
    history = f"{base}/v1/admin/workspaces/ws-notes/rudy/conversations"
    project = f"project_id={sys.argv[2]}"
    turns = f"{base}/v1/admin/rudy/chat/turns"
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=os.getenv("GATEWAY_TEST_BROWSER_EXECUTABLE"), headless=True)
        try:
            owner = browser.new_page(viewport={"width": 1440, "height": 920})
            owner.set_default_timeout(8000)
            errors = []
            owner.on("pageerror", lambda error: errors.append(str(error)))
            owner.goto(base + "/" + TASK_PAGE)
            owner.locator('input[name="username"]').fill("operator")
            owner.locator('input[name="password"]').fill("test-password")
            owner.get_by_role("button", name="使用企業帳號登入").click()
            expect(owner.get_by_role("heading", name="任務明細", exact=True)).to_be_visible()

            panel = open_rudy(owner)
            ask(panel, PRIVATE_QUESTION, answer)
            conversations = owner.request.get(f"{history}?{project}").json()["conversations"]
            assert len(conversations) == 1 and conversations[0]["has_evidence"], conversations
            assert owner.request.get(history).json()["conversations"] == []
            path = f"{history}/{conversations[0]['conversation_id']}?{project}"
            first = owner.request.get(path).json()["exchanges"]
            assert len(first) == 1 and first[0]["question"] == PRIVATE_QUESTION and first[0]["answer"] == answer

            owner.reload()
            panel = open_rudy(owner)
            panel.get_by_role("button", name="私人歷程", exact=True).press("Enter")
            panel.get_by_role("button", name="附工作證據的對話").click()
            expect(panel.get_by_text(PRIVATE_QUESTION, exact=True)).to_be_visible()
            expect(panel.get_by_text(answer, exact=True)).to_be_visible()
            panel.get_by_role("button", name="對話", exact=True).click()
            receipt = panel.get_by_role("article", name="客服工作")
            receipt.locator("summary").click()
            expect(receipt.get_by_text(first[0]["work_id"], exact=True)).to_be_visible()
            ask(panel, FOLLOW_UP, answer)
            exchanges = owner.request.get(path).json()["exchanges"]
            assert [row["question"] for row in exchanges] == [PRIVATE_QUESTION, FOLLOW_UP], exchanges
            assert len(owner.request.get(f"{history}?{project}").json()["conversations"]) == 1

            panel.get_by_role("button", name="私人歷程", exact=True).press("Enter")
            panel.get_by_role("button", name="預覽交接摘要").press("Enter")
            preview = panel.get_by_role("region", name="交接摘要預覽")
            expect(preview.get_by_role("heading", name="交接摘要預覽")).to_be_focused()
            for title in ("目標", "已查項目", "已知結果", "待確認事項", "工作識別"):
                expect(preview.get_by_text(title, exact=True)).to_be_visible()
            expect(preview.get_by_text("policy_revoked", exact=True)).to_be_visible()
            expect(preview.get_by_text(PRIVATE_QUESTION, exact=True)).to_have_count(0)
            expect(preview.get_by_text(answer, exact=True)).to_have_count(0)
            expect(panel.get_by_role("textbox", name="交接連結")).to_have_count(0)
            capture(owner, panel, "rudy-handoff-preview-1440")
            preview.get_by_role("button", name="取消預覽").click()
            expect(preview).to_have_count(0)
            owner.set_viewport_size({"width": 390, "height": 844})
            panel.get_by_role("button", name="預覽交接摘要").press("Enter")
            expect(preview.get_by_role("heading", name="交接摘要預覽")).to_be_focused()
            expect(panel.get_by_role("button", name="確認產生交接連結")).to_be_in_viewport()
            capture(owner, panel, "rudy-handoff-preview-390")
            panel.get_by_role("button", name="確認產生交接連結").press("Enter")
            field = panel.get_by_role("textbox", name="交接連結")
            expect(field).to_be_focused()
            link = field.input_value()
            assert f"workspace_id=ws-notes&{project}" in urlsplit(link).fragment
            owner.context.grant_permissions(["clipboard-read", "clipboard-write"], origin=base)
            panel.get_by_role("button", name="複製交接連結").click()
            expect(panel.get_by_role("status").filter(has_text="已複製交接連結。")).to_be_visible()
            assert owner.evaluate("navigator.clipboard.readText()") == link

            peer, received = receive(browser, base, link, tokens["peer"], 1280)
            expect(received.get_by_text("policy_revoked", exact=True)).to_be_visible()
            expect(received.get_by_text(answer, exact=True)).to_have_count(0)
            expect(received.get_by_text(PRIVATE_QUESTION, exact=True)).to_have_count(0)
            capture(peer, received, "rudy-handoff-received-1280")
            denied, restricted = receive(browser, base, link, tokens["limited"], 390)
            expect(restricted.get_by_text("目前無法讀取這筆交接證據。請確認連結及存取權。")).to_be_visible()
            expect(restricted.get_by_text("rudy-task", exact=True)).to_have_count(0)
            expect(restricted.get_by_text("policy_revoked", exact=True)).to_have_count(0)
            denied.close()

            delete_conversation(panel)
            expect(panel.get_by_text("這個 Project 目前沒有私人對話。", exact=True)).to_be_visible()
            assert owner.request.get(path).status == 404
            for exchange in exchanges:
                assert owner.request.get(f"{turns}/{exchange['work_id']}").status == 404
            peer.reload()
            expect(received.get_by_text("policy_revoked", exact=True)).to_be_visible()
            received.get_by_role("link", name="開啟原始紀錄").click()
            expect(received).to_have_count(0)
            expect(peer.get_by_role("heading", name="任務明細", exact=True)).to_be_visible()

            panel.get_by_role("button", name="關閉 Rudy").click()
            owner.goto(base + "/#scope?workspace_id=ws-records")
            panel = open_rudy(owner)
            expect(panel.get_by_text("ws-records", exact=True)).to_be_visible()
            panel.get_by_role("button", name="私人歷程", exact=True).press("Enter")
            expect(panel.get_by_text("這個 Workspace 目前沒有私人對話。", exact=True)).to_be_visible()
            panel.get_by_role("button", name="新增私人對話").press("Enter")
            expect(panel.get_by_role("heading", name="私人對話", exact=True)).to_be_focused()
            expect(panel.get_by_text("這筆對話目前沒有問答。", exact=True)).to_be_visible()
            delete_conversation(panel)
            assert not errors, errors
        finally:
            browser.close()
    print("Rudy live chat, private history and handoff passed with LDAP and PostgreSQL")


if __name__ == "__main__":
    main()
