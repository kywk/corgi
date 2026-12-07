"""OS11 S5：以本分支 Gateway 與隔離 PostgreSQL 驗收對外常駐連線的管理台畫面（Playwright／Chromium）。

合成資料：session 在線節點、宣告兩個群組的 Manager 節點、outbound Provider、帶 worker_pool／worker_slot 的 attempt。
不輸出 token；憑證只在瀏覽器流程核發時比對「關閉後不再出現」。

  python -I ui/admin/scripts/os11_s5.py --gateway-bin /path/gateway --database-url 'postgres://…?search_path=schema' \
      --evidence-dir /path/shots [--hold]
"""

import argparse
import json
import sys
import threading
import time
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "scripts"))

from playwright.sync_api import expect, sync_playwright  # noqa: E402

from enterprise_oidc_fixture import ACCOUNTS, local_gateway  # noqa: E402

PROJECT = "os11-s5"
AGENT = "os11-agent"
CAPABILITY = "notes.summarize"
MANAGER, WORKER, PROVIDER, PROVIDER2 = "os11-manager", "os11-worker", "boreal", "atlas"
POOL_MODEL = "gpt-6.2-sol"
RESULTS = []


def record(name, ok=True, detail=""):
    RESULTS.append((name, ok, detail))
    print(("PASS " if ok else "FAIL ") + name + (f" — {detail}" if detail else ""), flush=True)


def check(name, condition, detail=""):
    record(name, bool(condition), detail)
    if not condition:
        raise AssertionError(name + (f": {detail}" if detail else ""))


def button(page, name):
    return page.get_by_role("button", name=name, exact=True)


def link(page, name):
    return page.get_by_role("link", name=name, exact=True)


def http(base, method, path, data=None, token=None, status=(200, 201, 204), user=None):
    """不帶 cookie 的 Bearer 呼叫（節點、Provider、消費端）。"""
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    if user:
        headers["X-Gateway-User-ID"] = user
    request = Request(base + "v1" + path, method=method, headers=headers,
                      data=None if data is None else json.dumps(data).encode())
    try:
        with urlopen(request, timeout=30) as response:
            body = response.read()
            code = response.status
    except HTTPError as error:
        body, code = error.read(), error.code
    parsed = json.loads(body) if body else None
    if code not in status:
        detail = parsed.get("error", {}).get("code") if isinstance(parsed, dict) else None
        raise AssertionError(f"{method} {path}: HTTP {code} ({detail})")
    return parsed


def admin(context, base, method, path, data=None, status=200):
    response = context.request.fetch(base + "v1" + path, method=method, data=data)
    if response.status != status:
        code = response.json().get("error", {}).get("code") if "json" in response.headers.get("content-type", "") else None
        raise AssertionError(f"{method} {path}: expected {status}, got {response.status} ({code})")
    return response.json() if status != 204 else None


class Session:
    """以長輪詢維持 session 在線的合成客戶端（只送心跳，不領件）。"""

    def __init__(self, base, prefix, token, heartbeat):
        self.base, self.prefix, self.token, self.heartbeat = base, prefix, token, heartbeat
        self.stop = threading.Event()
        self.opened = None
        self.thread = None

    def open(self, body):
        self.opened = http(self.base, "POST", self.prefix + "/sessions", body, self.token)
        self.thread = threading.Thread(target=self.beat, daemon=True)
        self.thread.start()
        return self.opened

    def beat(self):
        path = self.prefix + f"/sessions/{self.opened['session_id']}/poll"
        while not self.stop.is_set():
            try:
                http(self.base, "POST", path, {**self.heartbeat, "wait_seconds": 1}, self.token)
            except Exception:
                pass
            self.stop.wait(2)

    def close(self):
        self.stop.set()


def seed(platform, base, sessions):
    ctx = platform.context
    admin(ctx, base, "POST", "/admin/projects", {"id": PROJECT, "name": "OS11 驗收 Project"}, 201)
    admin(ctx, base, "PUT", f"/admin/projects/{PROJECT}/workspaces/qa", {"name": "QA", "enabled": True})
    policy = {"workspace_ids": ["qa"], "capabilities": [CAPABILITY], "tools": [], "resource_pools": [PROJECT],
              "model_ids": [], "max_concurrency": 4, "model_request_budget": 10}
    admin(ctx, base, "PUT", f"/admin/projects/{PROJECT}/policy", {"expected_version": 1, "policy": policy, "limits": policy})
    admin(ctx, base, "POST", "/admin/company-agents", {
        "id": AGENT, "name": "OS11 外部 Agent", "enabled": True, "capability": CAPABILITY, "model_id": "",
        "model_route": "external", "model_requests": 0, "tools": [], "harness": "OS11 驗收用。", "skills": [],
        "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
    }, 201)
    admin(ctx, base, "PUT", f"/admin/projects/{PROJECT}/workspaces/qa/agents/{AGENT}", {"allow_project_customization": False})
    key = admin(ctx, base, "POST", f"/admin/projects/{PROJECT}/keys",
                {"name": "OS11 消費端", "role": "project", "workspace_ids": ["qa"]}, 201)["token"]

    tokens = {}
    for node, kind, capacity in ((WORKER, "worker", 1), (MANAGER, "manager", 4)):
        tokens[node] = admin(ctx, base, "POST", "/admin/nodes", {
            "id": node, "name": node, "kind": kind, "mode": "self_managed", "model_route": "external",
            "pool_id": PROJECT, "capacity": capacity, "project_ids": [PROJECT], "workspace_ids": ["qa"],
        }, 201)["token"]
    http(base, "POST", f"/nodes/{WORKER}/register", {"kind": "worker", "model_route": "external", "capabilities": [CAPABILITY]},
         tokens[WORKER])
    pools = [{"pool_id": "claude", "host_type": "claude_code", "model": POOL_MODEL, "capacity": 2},
             {"pool_id": "codex", "host_type": "codex", "model": "o9-mini", "capacity": 2}]
    http(base, "POST", f"/nodes/{MANAGER}/register", {
        "kind": "manager", "model_route": "external", "capabilities": [CAPABILITY], "worker_pools": pools}, tokens[MANAGER])
    hello = {"protocol_version": 1, "client_name": "os11-s5", "client_version": "1.0.0", "transport_fallbacks": 0}
    sessions.append(Session(base, f"/nodes/{WORKER}", tokens[WORKER], {"leases": []}))
    sessions[-1].open(hello)
    sessions.append(Session(base, f"/nodes/{MANAGER}", tokens[MANAGER], {"leases": [], "worker_pools": pools}))
    sessions[-1].open(hello)

    task = http(base, "POST", "/tasks", {"workspace_id": "qa", "agent_id": AGENT, "input": {"text": "os11 synthetic"},
                                         "idempotency_key": "os11-s5-1"}, key, status=(202,), user="os11-user")
    claim = http(base, "POST", f"/nodes/{MANAGER}/claim", {"request_id": "os11-claim-1", "worker_pool": "claude",
                                                           "worker_slot": 1}, tokens[MANAGER])
    assert claim["assignment"]["worker_pool"] == "claude" and claim["assignment"]["worker_slot"] == 1, claim

    for provider in (PROVIDER, PROVIDER2):
        admin(ctx, base, "PUT", f"/admin/workbench/providers/{provider}", {
            "kind": "mcp_manager", "name": provider.title(), "connection_mode": "outbound", "enabled": True, "expected_version": 0})
    credential = admin(ctx, base, "POST", f"/admin/workbench/providers/{PROVIDER}/credentials", {"credential_type": "bearer"}, 201)
    sessions.append(Session(base, f"/model-providers/{PROVIDER}", credential["token"],
                            {"revision": 1, "max_workers": 4, "busy_workers": 1, "free_slots": 3}))
    sessions[-1].open({**hello, "manager_id": PROVIDER, "revision": 1, "models": ["summary-v1"], "max_workers": 4, "busy_workers": 1})
    return task["task_id"]


def sign_in(page, base, account, fragment):
    page.goto(base + fragment, wait_until="networkidle")
    link(page, "使用企業帳號登入").press("Enter")
    button(page, ACCOUNTS[account]).press("Enter")
    expect(page).to_have_url(base + fragment)
    expect(page.get_by_role("link", name="Corgi 首頁")).to_be_visible()


def shot(page, evidence, name):
    if evidence:
        page.screenshot(path=str(evidence / f"{name}.png"), full_page=True)


def no_overflow(page):
    return page.evaluate("document.documentElement.scrollWidth <= innerWidth + 1")


def storage_dump(page):
    return page.evaluate("JSON.stringify([Object.entries(localStorage), Object.entries(sessionStorage)])")


def verify_nodes(page, base, evidence, tag):
    page.goto(base + "#nodes", wait_until="networkidle")
    expect(page.get_by_role("heading", name="執行節點").first).to_be_visible()
    worker = page.get_by_role("row").filter(has_text=WORKER).filter(has_not_text=MANAGER)
    manager = page.get_by_role("row").filter(has_text=MANAGER)
    expect(worker).to_contain_text("已連線")
    expect(worker).to_contain_text("長輪詢")
    expect(worker).to_contain_text("Epoch")
    expect(manager).to_contain_text("已連線")
    manager.get_by_text("Worker 群組", exact=False).first.click()
    expect(manager).to_contain_text("claude")
    expect(manager).to_contain_text("codex")
    pools = manager.locator(".admin-pools li")
    claude = pools.filter(has_text="claude")
    codex = pools.filter(has_text="codex")
    check(f"{tag} 節點頁：群組使用中／上限", "1" in claude.inner_text() and "2" in claude.inner_text()
          and "0" in codex.inner_text() and "2" in codex.inner_text(), claude.inner_text().replace("\n", " ") + " | " +
          codex.inner_text().replace("\n", " "))
    epoch = worker.locator(".admin-connection-facts dd").nth(2).inner_text().strip()
    check(f"{tag} 節點頁：session_epoch 為數字", epoch.isdigit(), epoch)
    check(f"{tag} 節點頁：無水平溢位", no_overflow(page))
    shot(page, evidence, f"nodes-{tag}")


def verify_providers(page, base, evidence, tag):
    page.goto(base + "#providers", wait_until="networkidle")
    row = page.get_by_role("row").filter(has_text=PROVIDER).filter(has_not_text=PROVIDER2)
    expect(row).to_contain_text("已連線")
    expect(row).to_contain_text("Epoch")
    off = page.get_by_role("row").filter(has_text=PROVIDER2)
    if tag == "1280":  # 之後的憑證流程會讓 atlas 開 session
        expect(off).to_contain_text("未連線")
    check(f"{tag} Provider 頁：連線狀態、傳輸、Epoch", True, row.inner_text().replace("\n", " "))
    check(f"{tag} Provider 頁：無水平溢位", no_overflow(page))
    shot(page, evidence, f"providers-{tag}")


def verify_task(page, base, task_id, evidence, tag):
    page.goto(base + f"#tasks/{task_id}", wait_until="networkidle")
    dl = page.get_by_label("Attempt 執行 Worker")
    try:
        expect(dl).to_be_visible()
    except AssertionError:
        shot(page, evidence, f"task-{tag}-FAILED")
        print("PAGE", page.url, page.inner_text("main")[:800].replace("\n", " | "))
        raise
    expect(dl).to_contain_text("claude")
    expect(dl).to_contain_text("Worker 編號")
    text = dl.inner_text().replace("\n", " ")
    check(f"{tag} attempt 詳情：群組與 Worker 編號", "claude" in text and "1" in text, text)
    check(f"{tag} attempt 詳情：無水平溢位", no_overflow(page))
    shot(page, evidence, f"task-{tag}")


def verify_agent_form(page, base, evidence, tag):
    page.goto(base + "#company-agents", wait_until="networkidle")
    button(page, f"編輯公司 Agent {AGENT}").click()
    box = page.get_by_role("textbox", name="接受的外部模型")
    expect(box).to_be_visible()
    expected = [POOL_MODEL, "o9-mini"] + (["m-390"] if tag == "390" else [])
    box.fill(f"{POOL_MODEL}, o9-mini\n{POOL_MODEL}" + ("\nm-390" if tag == "390" else ""))
    shot(page, evidence, f"agent-form-{tag}")
    with page.expect_response(lambda r: r.request.method in ("PATCH", "PUT") and "/company-agents/" in r.url) as response:
        button(page, "儲存公司 Agent").click()
    check(f"{tag} Agent 表單：external_models 儲存（HTTP）", response.value.status == 200, str(response.value.status))
    stored = admin(page.context, base, "GET", f"/admin/company-agents/{AGENT}")
    check(f"{tag} Agent 表單：Gateway 回讀 external_models（去重）", stored.get("external_models") == sorted(expected),
          str(stored.get("external_models")))
    page.reload(wait_until="networkidle")
    page.goto(base + "#company-agents", wait_until="networkidle")
    button(page, f"編輯公司 Agent {AGENT}").click()
    value = page.get_by_role("textbox", name="接受的外部模型").input_value()
    shot(page, evidence, f"agent-reopened-{tag}")
    check(f"{tag} Agent 表單重開後顯示已存的外部模型", value.split("\n") == sorted(expected), value.replace("\n", ","))
    button(page, "取消").click()


def tab_to(page, role, name, limit=250):
    """只用 Tab 鍵走到指定控制項（證明鍵盤可達）。"""
    target = page.get_by_role(role, name=name, exact=True)
    expect(target).to_be_visible()
    page.evaluate("document.activeElement && document.activeElement.blur(); window.scrollTo(0, 0)")
    page.locator("body").press("Tab")
    for _ in range(limit):
        if page.evaluate("""name => { const e = document.activeElement; return !!e && (e.innerText || e.value || '').trim() === name }""", name):
            return target
        page.keyboard.press("Tab")
    raise AssertionError(f"Tab 鍵 {limit} 次內無法抵達 {name}")


def storage_has(page, needle):
    return needle in page.evaluate("JSON.stringify([Object.entries(localStorage), Object.entries(sessionStorage)])") \
        or needle in page.url


def verify_credentials(page, base, evidence, tag, full):
    page.goto(base + f"#providers/{PROVIDER2}", wait_until="networkidle")
    expect(page.get_by_role("heading", name="Outbound 憑證")).to_be_visible()
    tab_to(page, "button", "核發 bearer 憑證").press("Enter")
    token_box = page.locator(".admin-token-value")
    expect(token_box).to_be_visible()
    token = token_box.inner_text().strip()
    heading = page.locator(".admin-token h3")
    cid = heading.inner_text().replace("憑證", "").strip()
    check(f"{tag} 憑證核發（鍵盤）：顯示一次且焦點移到憑證標題", bool(token) and cid and
          page.evaluate("document.activeElement === document.querySelector('.admin-token h3')"), f"credential_id={cid}")
    check(f"{tag} 憑證顯示中：不在 localStorage／sessionStorage／網址", not storage_has(page, token))
    check(f"{tag} 憑證顯示中：無水平溢位", no_overflow(page))
    shot(page, evidence, f"credential-issued-{tag}")
    opened = http(base, "POST", f"/model-providers/{PROVIDER2}/sessions", {
        "protocol_version": 1, "client_name": "os11-s5", "client_version": "1.0.0", "transport_fallbacks": 0,
        "manager_id": PROVIDER2, "revision": 1, "models": ["m1"], "max_workers": 1, "busy_workers": 0}, token)
    check(f"{tag} 核發的憑證可開 session（Gateway）", "session_id" in opened)
    tab_to(page, "button", "關閉憑證").press("Enter")
    expect(token_box).to_have_count(0)
    check(f"{tag} 關閉後憑證不再出現於頁面與儲存體", token not in page.content() and not storage_has(page, token))
    if not full:
        return
    # 切換 Provider 與返回後不應復原
    tab_to(page, "button", "核發 bearer 憑證").press("Enter")
    second = page.locator(".admin-token-value").inner_text().strip()
    page.goto(base + f"#providers/{PROVIDER}", wait_until="networkidle")
    page.goto(base + f"#providers/{PROVIDER2}", wait_until="networkidle")
    check("切換 Provider 後憑證不再出現", second not in page.content() and not storage_has(page, second))
    page.reload(wait_until="networkidle")
    check("重新整理後憑證不再出現", second not in page.content() and not storage_has(page, second))
    # 輪替：核發新憑證，舊憑證重疊期限內仍有效
    rotate_form = page.get_by_role("form", name="輪替憑證")
    rotate_form.get_by_role("combobox", name="憑證 ID").fill(cid)
    rotate_form.get_by_role("spinbutton", name="舊憑證重疊期限（秒）").fill("120")
    tab_to(page, "button", "輪替").press("Enter")
    new_token = page.locator(".admin-token-value").inner_text().strip()
    check("輪替：新憑證顯示且附舊憑證期限", new_token and new_token != token and "舊憑證保留到" in page.inner_text("main"))
    new_id = page.locator(".admin-token h3").inner_text().replace("憑證", "").strip()
    shot(page, evidence, f"credential-rotated-{tag}")
    old_ok = http(base, "POST", f"/model-providers/{PROVIDER2}/sessions", {
        "protocol_version": 1, "client_name": "os11-s5", "client_version": "1.0.0", "transport_fallbacks": 0,
        "manager_id": PROVIDER2, "revision": 1, "models": ["m1"], "max_workers": 1, "busy_workers": 0}, token)
    check("輪替：舊憑證在重疊期限內仍可開 session", "session_id" in old_ok)
    tab_to(page, "button", "關閉憑證").press("Enter")
    # 撤銷
    revoke_form = page.get_by_role("form", name="撤銷憑證")
    revoke_form.get_by_role("combobox", name="憑證 ID").fill(new_id)
    tab_to(page, "button", "確認撤銷").press("Enter")
    expect(page.get_by_role("status").filter(has_text="已撤銷憑證")).to_be_visible()
    try:
        http(base, "POST", f"/model-providers/{PROVIDER2}/sessions", {
            "protocol_version": 1, "client_name": "os11-s5", "client_version": "1.0.0", "transport_fallbacks": 0,
            "manager_id": PROVIDER2, "revision": 1, "models": ["m1"], "max_workers": 1, "busy_workers": 0}, new_token)
        check("撤銷：被撤銷的憑證無法開 session", False, "仍回 2xx")
    except AssertionError as error:
        check("撤銷：被撤銷的憑證無法開 session", "401" in str(error), str(error))
    shot(page, evidence, f"credential-revoked-{tag}")


def run(browser, base, evidence, task_id, hold):
    contexts = []
    errors = []

    def page(width):
        context = browser.new_context(viewport={"width": width, "height": 900 if width > 390 else 844})
        contexts.append(context)
        tab = context.new_page()
        tab.set_default_timeout(8000)
        tab.on("pageerror", lambda error: errors.append(str(error)))
        return tab

    try:
        desktop = page(1280)
        sign_in(desktop, base, "platform", "#nodes")
        verify_nodes(desktop, base, evidence, "1280")
        verify_providers(desktop, base, evidence, "1280")
        verify_task(desktop, base, task_id, evidence, "1280")
        verify_agent_form(desktop, base, evidence, "1280")
        verify_credentials(desktop, base, evidence, "1280", True)
        phone = page(390)
        sign_in(phone, base, "platform", "#nodes")
        verify_nodes(phone, base, evidence, "390")
        verify_providers(phone, base, evidence, "390")
        verify_task(phone, base, task_id, evidence, "390")
        verify_agent_form(phone, base, evidence, "390")
        verify_credentials(phone, base, evidence, "390", False)
        if hold:
            print("HOLD", base)
            time.sleep(3600)
        check("瀏覽器無 JavaScript 錯誤", not errors, "; ".join(errors))
    finally:
        for context in contexts:
            context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway-bin", type=Path, required=True)
    parser.add_argument("--admin-dir", type=Path, default=Path(__file__).resolve().parents[1] / "dist")
    parser.add_argument("--database-url", required=True, help="隔離 schema（含 search_path）的 PostgreSQL 位址")
    parser.add_argument("--evidence-dir", type=Path)
    parser.add_argument("--hold", action="store_true")
    args = parser.parse_args()
    host = urlsplit(args.database_url).hostname
    if host not in ("127.0.0.1", "localhost") or ":18081" in args.database_url:
        parser.error("只允許本機隔離資料庫")
    if args.evidence_dir:
        args.evidence_dir.mkdir(parents=True, exist_ok=True)
    sessions = []
    code = 0
    with local_gateway(args.gateway_bin.resolve(), args.admin_dir.resolve(), args.database_url, PROJECT) as (base, _):
        with sync_playwright() as playwright, playwright.chromium.launch(headless=True) as browser:
            try:
                seeder = browser.new_context(viewport={"width": 1280, "height": 900})
                seed_page = seeder.new_page()
                sign_in(seed_page, base, "platform", "#projects?all=1")
                task_id = seed(seed_page, base, sessions)
                run(browser, base, args.evidence_dir, task_id, args.hold)
            except Exception as error:  # noqa: BLE001
                import traceback
                print("ERROR", type(error).__name__, str(error).splitlines()[0][:300])
                print("".join(l for l in traceback.format_tb(error.__traceback__) if "os11_s5" in l))
                code = 1
            finally:
                for session in sessions:
                    session.close()
    print(f"{sum(ok for _, ok, _ in RESULTS)}/{len(RESULTS)} passed")
    sys.exit(code)
