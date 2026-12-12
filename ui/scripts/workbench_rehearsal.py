"""Verify the production React rehearsal UI against the admin HTTP contract."""

import argparse
from pathlib import Path
from urllib.parse import parse_qs, urlsplit
from uuid import UUID

from playwright.sync_api import expect, sync_playwright

from workbench_pw09 import Contract, DIST, WHEN, no_overflow

ORIGIN = "https://pw09-rehearsal.test/admin/"
PAGE = "#projects/pr-notes/rehearsal?workspace_id=ws-notes"
API = "/v1/admin/workspaces/ws-notes/projects/pr-notes/rehearsals"
SCOPE = {"workspace_id": "ws-notes", "project_id": "pr-notes"}
TARGET = {"type": "group", "id": "chain"}
MEMBERS = ["summary-" + "long-agent-identifier-" * 4 + "primary", "backup"]


class RehearsalContract(Contract):
    def __init__(self):
        super().__init__()
        self.actor = "pw01-owner"
        self.revision = 3
        self.can_run = True
        self.run = None
        self.posts = []

    def handle(self, route):
        request = route.request
        address = urlsplit(request.url)
        path = address.path.removeprefix("/admin")
        if path == "/v1/admin/workspaces/ws-records/projects/pr-records":
            route.fulfill(json={"workspace_id": "ws-records", "id": "pr-records", "name": "紀錄 Project",
                                "status": "active", "created_at": WHEN, "policy_version": 1,
                                "policy": {"max_concurrency": 1}, "limits": {"max_concurrency": 1}})
            return
        if "/rehearsals/" not in path:
            super().handle(route)
            return
        if not path.startswith(API + "/"):
            assert request.method == "GET", request.url
            route.fulfill(status=404, json={"error": {"code": "not_found"}})
            return
        if path == API + "/targets":
            route.fulfill(json={"publication_revision": self.revision, "can_run": self.can_run, "targets": [
                {**TARGET, "strategy": "ordered", "agent_ids": MEMBERS},
            ]})
        elif path == API + "/runs" and request.method == "POST":
            body = request.post_data_json
            assert body.keys() == {"target", "publication_revision", "fault", "idempotency_key"}
            assert body["target"] == TARGET and body["fault"] == "response_timeout"
            assert UUID(body["idempotency_key"]).version == 4
            self.posts.append(body)
            if self.revision == 3:
                assert body["publication_revision"] == 3
                self.revision = 4
                route.fulfill(status=409, json={"error": {"code": "version_conflict"}})
            else:
                assert body["publication_revision"] == 4
                self.run = {**SCOPE, "run_id": "rehearsal-trace", "execution_kind": "rehearsal", "target": TARGET,
                            "publication_revision": 4, "strategy": "ordered", "fault": body["fault"],
                            "status": "unknown", "reason_code": "outcome_unknown", "requested_by": self.actor,
                            "created_at": WHEN, "candidates": [
                                {"agent_id": MEMBERS[0], "outcome": "unknown", "reason_code": "outcome_unknown",
                                 "injected_fault": "response_timeout", "cost_state": "unknown", "price_version": 1,
                                 "pending_cost_ceiling": {"currency": "TWD", "amount_minor": "1", "amount_micros": "70"},
                                 "snapshot": {"model_alias": "assist", "provider_id": "atlas", "provider_model_id": "summary-v1",
                                              "company_revision": 2, "assignment_revision": 3, "model_version": 1, "policy_version": 1}},
                                {"agent_id": "backup", "outcome": "not_reached", "cost_state": "not_incurred", "pending_cost_ceiling": None},
                            ]}
                route.fulfill(status=201, json=self.run)
        elif path == API + "/runs":
            assert parse_qs(address.query) == {"limit": ["20"]}, request.url
            summary = {key: value for key, value in self.run.items() if key != "candidates"} if self.run else None
            route.fulfill(json={"runs": [summary] if summary else []})
        elif path == API + "/runs/rehearsal-trace" and self.run:
            route.fulfill(json=self.run)
        else:
            raise AssertionError(request.url)


def verify(page, contract, screenshots):
    page.goto(ORIGIN + "#projects/pr-notes?workspace_id=ws-notes")
    tab = page.get_by_role("navigation", name="Project 功能分頁").get_by_role("link", name="調度演練")
    tab.click()
    expect(tab).to_have_attribute("aria-current", "page")
    expect(page.get_by_role("combobox", name="調用目標")).to_have_value("group:chain")
    expect(page.get_by_role("list", name="已發布調用拓樸").get_by_text(MEMBERS[0])).to_be_visible()
    page.get_by_role("combobox", name="演練情境").select_option("response_timeout")
    submit = page.get_by_role("button", name="執行演練")
    submit.press("Enter")
    page.get_by_role("button", name="重新載入發布目標").click()
    expect(submit).to_be_enabled()
    expect(page.get_by_role("combobox", name="演練情境")).to_have_value("response_timeout")
    submit.press("Enter")
    expect(page.get_by_text("演練費用未知", exact=False)).to_contain_text("TWD 0.00007")
    expect(page.get_by_text("未輪到", exact=True)).to_be_visible()
    expect(page.get_by_text("atlas／summary-v1", exact=True)).to_be_visible()
    assert len(contract.posts) == 2 and contract.posts[0]["idempotency_key"] != contract.posts[1]["idempotency_key"]
    if screenshots:
        page.screenshot(path=screenshots / "rehearsal-desktop.png", full_page=True)

    page.get_by_role("link", name="開啟演練明細").click()
    expect(page.get_by_role("heading", name="調度演練明細")).to_be_focused()
    page.reload()
    expect(page.get_by_text("atlas／summary-v1", exact=True)).to_be_visible()
    for width in (1440, 1280, 390):
        no_overflow(page, width)
    if screenshots:
        page.screenshot(path=screenshots / "rehearsal-mobile.png", full_page=True)

    page.goto(ORIGIN + "#projects/pr-records/rehearsal?workspace_id=ws-records&run_id=rehearsal-trace")
    expect(page.get_by_role("alert")).to_be_visible()
    expect(page.get_by_text("atlas／summary-v1", exact=True)).to_have_count(0)
    contract.can_run = False
    page.goto(ORIGIN + PAGE)
    expect(page.get_by_text("目前可查閱紀錄，執行演練未開放。")).to_be_visible()
    expect(submit).to_have_count(0)
    expect(page.get_by_role("table", name="隔離調度演練歷程").get_by_text("結果未知", exact=True)).to_be_visible()
    assert not contract.aborted, contract.aborted


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--chromium-executable")
    parser.add_argument("--single-process", action="store_true")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    if not (DIST / "index.html").is_file():
        parser.error("Run npm run build in ui first")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=args.chromium_executable,
                                             args=["--single-process", "--no-zygote", "--disable-gpu"] if args.single_process else [])
        try:
            page = browser.new_page(viewport={"width": 1440, "height": 1000})
            page.set_default_timeout(7000)
            errors = []
            page.on("pageerror", lambda error: errors.append(str(error)))
            contract = RehearsalContract()
            page.route(ORIGIN + "**", contract.handle)
            verify(page, contract, args.screenshots)
            assert not errors, errors
        finally:
            browser.close()
    print("PW09 rehearsal browser contract passed")


if __name__ == "__main__":
    main()
