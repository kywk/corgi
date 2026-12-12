"""provider.sh 的驗證驅動（只用 Python 3 標準函式庫）。

由 provider.sh 啟動；Gateway、隔離資料庫 與輔助工具都已就緒。每個案例有獨立的 Provider、專案、節點與假上游，並行執行。
輸出：每個案例一行 JSON（status、checks、evidence）。不輸出 token、Authorization 標頭或推論正文。
"""
import http.server
import json
import os
import re
import secrets
import signal
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

ENV = os.environ
TMP = ENV["OS_TMP"]
ADMIN = ENV["OS_ADMIN_TOKEN"]
GW = {1: ENV["OS_GW_URL_1"], 2: ENV["OS_GW_URL_2"]}
GW_PID = {1: int(ENV["OS_GW_PID_1"]), 2: int(ENV["OS_GW_PID_2"])}
GW_PORT = {1: int(ENV["OS_GW_PORT_1"]), 2: int(ENV["OS_GW_PORT_2"])}
DB_PORT = int(ENV["OS_DB_PORT"])
MANAGER_PY = ENV["OS_MANAGER_PY"]
PYTHONS = {"nows": ENV["OS_SYS_PYTHON"], "ws": ENV["OS_WS_PYTHON"]}
OSCTL, PROVIDERDB = TMP + "/osctl", TMP + "/providerdb"
PRINT_LOCK = threading.Lock()
CLEANUP = []  # 結束時要關閉的程序或伺服器

for _name in ("GATEWAY_DATABASE_URL",):
    assert _name not in ENV


def log(message):
    with PRINT_LOCK:
        print(message, file=sys.stderr, flush=True)


# ---- HTTP ----
def request(method, url, token=None, body=None, headers=None, timeout=40):
    """回傳 (status, json 或 None)。不記錄標頭與內容。"""
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(url, data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    for key, value in (headers or {}).items():
        req.add_header(key, value)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as response:
            status, raw = response.status, response.read()
    except urllib.error.HTTPError as error:
        status, raw = error.code, error.read()
    except OSError:
        return -1, None
    try:
        return status, (json.loads(raw) if raw else None)
    except ValueError:
        return status, None


def code_of(payload):
    error = payload.get("error") if isinstance(payload, dict) else None
    return error.get("code") if isinstance(error, dict) else None


def admin(method, path, body=None, expect=None, reviewer=False):
    headers = {"X-Integration-Actor": "fixture-reviewer"} if reviewer else None
    status, payload = request(method, GW[1] + "/v1" + path, ADMIN, body, headers=headers)
    if expect is not None and status != expect:
        raise RuntimeError("admin %s %s 回 %s %s" % (method, path, status, code_of(payload)))
    return status, payload


# ---- 假上游（Chat Completions 相容，只在 loopback） ----
class Upstream:
    """標籤在 messages 內容：`TAG=<名稱> DELAY=<秒> [BARRIER=<n>]`。只計次，不記錄也不輸出內容。"""

    def __init__(self):
        self.cond = threading.Condition()
        self.calls, self.inflight, self.peak = {}, 0, 0
        upstream = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                length = int(self.headers.get("Content-Length", "0"))
                try:
                    body = json.loads(self.rfile.read(length))
                    text = " ".join(str(m.get("content", "")) for m in body["messages"])
                except (ValueError, KeyError, TypeError):
                    self.send_response(400)
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                tag = (re.search(r"TAG=(\S+)", text) or [None, "none"])[1]
                delay = float((re.search(r"DELAY=([\d.]+)", text) or [None, "0"])[1])
                barrier = int((re.search(r"BARRIER=(\d+)", text) or [None, "0"])[1])
                with upstream.cond:
                    upstream.calls[tag] = upstream.calls.get(tag, 0) + 1
                    upstream.inflight += 1
                    upstream.peak = max(upstream.peak, upstream.inflight)
                    upstream.cond.notify_all()
                    if barrier:
                        upstream.cond.wait_for(lambda: upstream.inflight >= barrier, timeout=20)
                try:
                    time.sleep(delay)
                    payload = json.dumps({"id": "chatcmpl-fake", "object": "chat.completion", "model": body.get("model", ""),
                                          "choices": [{"index": 0, "message": {"role": "assistant", "content": "ok"},
                                                       "finish_reason": "stop"}],
                                          "usage": {"prompt_tokens": 2, "completion_tokens": 1, "total_tokens": 3}}).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(payload)))
                    self.end_headers()
                    self.wfile.write(payload)
                except OSError:
                    pass
                finally:
                    with upstream.cond:
                        upstream.inflight -= 1
                        upstream.cond.notify_all()

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.daemon_threads = True
        self.port = self.server.server_address[1]
        self.url = "http://127.0.0.1:%d/v1/chat/completions" % self.port
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        CLEANUP.append(self.server.shutdown)

    def count(self, tag):
        with self.cond:
            return self.calls.get(tag, 0)

    def wait_inflight(self, n, timeout=30):
        with self.cond:
            return self.cond.wait_for(lambda: self.inflight >= n, timeout=timeout)

    def wait_count(self, tag, n, timeout=30):
        with self.cond:
            return self.cond.wait_for(lambda: self.calls.get(tag, 0) >= n, timeout=timeout)


# ---- manager.py 程序 ----
class Manager:
    def __init__(self, scope, revision, models, max_workers, transport="auto"):
        self.scope = scope
        directory = "%s/%s" % (TMP, scope.name)
        os.makedirs(directory, exist_ok=True)
        self.tag = "%d-%d" % (revision, int(time.time() * 1000) % 100000)
        config = {"connection_mode": "outbound", "gateway_url": GW[scope.gateway], "manager_id": scope.name,
                  "revision": revision, "chat_url": scope.upstream.url, "models": models,
                  "max_workers": max_workers, "transport": transport}
        path = "%s/manager-%s.json" % (directory, self.tag)
        with open(path, "w") as target:
            json.dump(config, target)
        self.log_path = "%s/manager-%s.log" % (directory, self.tag)
        child_env = {k: v for k, v in ENV.items() if not k.startswith("OS_") and k != "PROVIDER_DSN"}
        child_env["CORGI_MANAGER_TOKEN"] = scope.token  # 只在子程序環境變數，不寫入檔案或命令列
        self.logfile = open(self.log_path, "wb")
        self.proc = subprocess.Popen([scope.python, MANAGER_PY, path], env=child_env,
                                     stdout=self.logfile, stderr=subprocess.STDOUT)
        CLEANUP.append(self.kill)

    def log_text(self):
        try:
            with open(self.log_path, errors="replace") as source:
                return source.read()
        except OSError:
            return ""

    def wait_exit(self, timeout):
        try:
            return self.proc.wait(timeout)
        except subprocess.TimeoutExpired:
            return None

    def stop(self, timeout=15):
        """SIGTERM：正常關閉 session。"""
        if self.proc.poll() is None:
            self.proc.send_signal(signal.SIGTERM)
        return self.wait_exit(timeout)

    def kill(self):
        if self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait()

    def listening_ports(self):
        out = subprocess.run(["lsof", "-nP", "-a", "-p", str(self.proc.pid), "-iTCP", "-sTCP:LISTEN"],
                             capture_output=True, text=True).stdout
        return [line for line in out.splitlines()[1:] if line.strip()]


# ---- 案例範圍：Provider、專案、節點、任務與領件 ----
class Scope:
    def __init__(self, name, gateway, which_python):
        self.name, self.gateway, self.python = name, gateway, PYTHONS[which_python]
        self.upstream = Upstream()
        self.project, self.team, self.agent, self.node = name + "-proj", name + "-team", name + "-agent", name + "-node"
        self.model = "summary-v1"
        self.token = None
        self.checks, self.evidence = [], {}
        self.stop_beat = threading.Event()
        self.n = 0

    def check(self, name, ok, detail=""):
        self.checks.append({"name": name, "ok": bool(ok), "detail": str(detail)})
        return ok

    # -- 管理端 --
    def create_provider(self):
        admin("PUT", "/admin/providers/" + self.name,
              {"kind": "mcp_manager", "name": self.name, "connection_mode": "outbound", "enabled": True,
               "expected_version": 0}, 200)
        _, issued = admin("POST", "/admin/providers/%s/credentials" % self.name, {"credential_type": "bearer"}, 201)
        self.token = issued["token"]

    def provider_view(self):
        _, listing = admin("GET", "/admin/providers")
        for item in listing.get("providers", []):
            if item["id"] == self.name:
                return item
        return {}

    def wait_connected(self, transport=None, timeout=30):
        deadline = time.time() + timeout
        view = {}
        while time.time() < deadline:
            view = self.provider_view()
            if view.get("connection_state") == "connected" and (transport is None or view.get("transport") == transport):
                return view
            time.sleep(0.5)
        return view

    def catalog(self):
        _, listing = admin("GET", "/admin/providers/%s/models" % self.name)
        return sorted(m["model_id"] for m in listing.get("models", []) if m.get("present"))

    def build_fixture(self):
        policy = {"capabilities": ["work"], "resource_pools": ["default"],
                  "max_concurrency": 1, "model_ids": [self.model], "model_request_budget": 1000}
        workspace = "/admin/workspaces/" + self.team
        project = workspace + "/projects/" + self.project
        admin("POST", "/admin/workspaces", {"id": self.team, "name": self.team}, 201)
        admin("POST", workspace + "/projects", {"id": self.project, "name": self.project,
                                                 "policy": policy, "limits": policy}, 201)
        admin("PUT", workspace + "/provider-grants/" + self.name, {"enabled": True}, 200)
        admin("POST", "/admin/company-agents", {"id": self.agent, "name": self.agent, "enabled": True,
                                                "capability": "work", "model_route": "gateway",
                                                "provider_id": self.name, "model_id": self.model, "model_requests": 500,
                                                "tools": [], "pricing": {"kind": "free"}}, 201)
        _, assignment = admin("PUT", project + "/agents/" + self.agent, {"allow_project_customization": False}, 200)
        contract = {"contract_id": "provider", "version": 1, "input_schema": {"type": "object"},
                    "output_schema": {"type": "object"}, "semantics": {"capability": "work"},
                    "capabilities": {"streaming": False, "multi_turn": False, "input_required": False, "cancel": True},
                    "side_effects": "none", "idempotency": "required", "timeout_seconds": 3600,
                    "retention": {"mode": "metadata_only"}}
        _, draft = admin("POST", project + "/publication/drafts", {
            "base_revision": 0, "change_reason_code": "provider_fixture",
            "settings": {"aliases": [{"target": {"type": "agent", "id": self.agent}, "alias": self.agent,
                                       "tool_name": "provider", "contract": contract}],
                         "direct_agent_ids": [self.agent], "groups": {}, "agents": {
                self.agent: {"contract": contract, "company_revision": assignment["agent"]["revision"], "assignment_revision": assignment["revision"]},
            }},
        }, 201)
        draft_path = project + "/publication/drafts/" + draft["draft_id"]
        expected = {"expected_draft_version": draft["draft_version"]}
        admin("POST", draft_path + "/preflight", expected, 200)
        admin("POST", draft_path + "/approve", expected, 200, reviewer=True)
        admin("POST", draft_path + "/publish", expected, 200)
        _, key = admin("POST", project + "/keys", {"name": "fixture", "environment": "non_prod",
                       "owner_actor_id": "fixture-author", "owning_team": "qa"}, 201)
        admin("PUT", project + "/consumers/" + key["key"]["lineage_id"],
              {"enabled": True, "actions": ["discover", "invoke", "read"], "targets": [self.agent]}, 200)
        _, node = admin("POST", "/admin/nodes", {"id": self.node, "name": self.node, "kind": "worker", "mode": "managed",
                                                 "pool_id": "default", "capacity": 1, "projects": [
                                                     {"workspace_id": self.team, "project_id": self.project}]}, 201)
        self.node_token = node["token"]
        base = GW[1] + "/v1/nodes/" + self.node
        registration = {"kind": "worker", "model_route": "gateway", "capabilities": ["work"],
                        "ready_model_ids": [self.model], "agent_resource_capabilities": {
                            "manifest_versions": [2], "content_formats": ["text/plain"],
                            "max_resolved_text_bytes": 131072, "runtime_capabilities": ["layered_load"]}}
        status, registered = request("POST", base + "/register", self.node_token, registration)
        if status != 200:
            raise RuntimeError("register 回 %s %s" % (status, code_of(registered)))
        status, opened = request("POST", base + "/sessions", self.node_token, {
            "protocol_version": 1, "client_name": "provider-fixture", "client_version": "1"})
        if status != 200:
            raise RuntimeError("open session 回 %s %s" % (status, code_of(opened)))
        self.node_session = opened["session_id"]
        status_task, task = request("POST", GW[1] + "/agents/" + self.agent + "/http/message:send", key["token"],
                                    {"message": {"messageId": "k-" + self.name, "role": "ROLE_USER",
                                                 "parts": [{"data": {"x": "synthetic-task", "y": 1}}]},
                                     "configuration": {"returnImmediately": True}},
                                    headers={"A2A-Version": "1.0", "Content-Type": "application/a2a+json",
                                             "Accept": "application/a2a+json"})
        if status_task != 200 or not (task or {}).get("task", {}).get("id"):
            raise RuntimeError("submit 回 %s %s" % (status_task, code_of(task)))
        status_claim, claim = request("POST", base + "/claim", self.node_token, {"request_id": "claim-" + self.name})
        if status_claim != 200:
            raise RuntimeError("claim 回 %s %s" % (status_claim, code_of(claim)))
        self.attempt = claim["assignment"]["attempt_id"]
        self.lease = claim["assignment"]["lease_version"]
        manifest = claim["assignment"]["agent_resources"]
        loaded, payload = request("POST", base + "/attempts/" + self.attempt + "/agent-resources/loaded", self.node_token, {
            "lease_version": self.lease, "event_id": "fixture-loaded", "status": "loaded",
            "manifest_sha256": manifest["manifest_sha256"], "policy_snapshot_digest": manifest["policy_snapshot_digest"],
        })
        if loaded != 200:
            raise RuntimeError("resource load 回 %s %s" % (loaded, code_of(payload)))
        threading.Thread(target=self.heartbeat_loop, args=(base,), daemon=True).start()

    def heartbeat_loop(self, base):
        """維持租約（預設 60 秒），長推論期間不能讓 attempt 過期。"""
        endpoint = base + "/sessions/" + self.node_session + "/poll"
        sequence = 0
        while not self.stop_beat.is_set():
            sequence += 1
            request("POST", endpoint, self.node_token, {
                "seq": sequence, "wait_seconds": 10,
                "leases": [{"attempt_id": self.attempt, "lease_version": self.lease}],
            }, timeout=15)
            self.stop_beat.wait(1)

    # -- /model --
    def next_id(self, label):
        self.n += 1
        return "%s-%s-%d" % (self.name, label, self.n)

    def model_call(self, request_id, content, wait=True, base=None, timeout=300):
        """傳送 /model。wait=True 帶 X-Gateway-Model-Wait 並以相同內容重送直到非 202。回傳摘要（不含正文）。"""
        url = "%s/v1/nodes/%s/attempts/%s/model" % (base or GW[self.gateway], self.node, self.attempt)
        body = {"lease_version": self.lease, "request_id": request_id,
                "request": {"messages": [{"role": "user", "content": content}]}}
        headers = {"X-Gateway-Model-Wait": "1"} if wait else {}
        start, polls = time.time(), 0
        while True:
            status, payload = request("POST", url, self.node_token, body, headers, timeout=min(80, timeout))
            if status == 202 and wait and time.time() - start < timeout:
                polls += 1
                time.sleep(max(0.2, float((payload or {}).get("retry_after_seconds", 1))))
                continue
            return {"request_id": request_id, "status": status, "code": code_of(payload),
                    "elapsed": round(time.time() - start, 1), "pending_replies": polls}

    def spawn(self, results, key, *args, **kwargs):
        def run():
            results[key] = self.model_call(*args, **kwargs)
        thread = threading.Thread(target=run, daemon=True)
        thread.start()
        return thread

    # -- 收據 --
    def receipts(self):
        done = subprocess.run([PROVIDERDB, "-attempt", self.attempt], capture_output=True, text=True,
                              env={**ENV, "PROVIDERDB_DSN": ENV["PROVIDER_DSN"]})
        if done.returncode != 0:
            return {"model_calls": [], "ledger": [], "provider_calls": []}
        return json.loads(done.stdout)

    def receipt(self, request_id):
        data = self.receipts()
        call = next((c for c in data["provider_calls"] if c["request_id"] == request_id), None)
        model = next((c for c in data["model_calls"] if c["request_id"] == request_id), None)
        entry = next((c for c in data["ledger"] if c["request_id"] == request_id), None)
        return {"call_id": call and call["call_id"], "provider_call": call and call["state"],
                "provider_reason": call and call["reason"], "error_code": call and call["error_code"],
                "offers": call and call["offer_count"], "receipt": model and model["status"],
                "ledger": entry and entry["outcome"], "input_tokens": entry and entry["input_tokens"],
                "output_tokens": entry and entry["output_tokens"]}

    def wait_receipt(self, request_id, field, values, timeout=30):
        deadline, view = time.time() + timeout, {}
        while time.time() < deadline:
            view = self.receipt(request_id)
            if view.get(field) in values:
                break
            time.sleep(0.5)
        return view


def summarize(scope):
    ok = all(c["ok"] for c in scope.checks) and bool(scope.checks)
    return {"case": scope.case, "status": "pass" if ok else "fail", "checks": scope.checks, "evidence": scope.evidence}


# ---- SA9 ----
def case_sa9(scope, expected_transport):
    up = scope.upstream
    scope.create_provider()
    manager = Manager(scope, 1, ["summary-v1"], 2)
    view = scope.wait_connected(expected_transport)
    scope.check("session 開啟後 connection_state=connected 且傳輸為 " + expected_transport,
                view.get("connection_state") == "connected" and view.get("transport") == expected_transport,
                "state=%s transport=%s" % (view.get("connection_state"), view.get("transport")))
    scope.check("清冊可用（models 含 summary-v1，max_workers=2，revision=1）",
                scope.catalog() == ["summary-v1"] and view.get("max_workers") == 2 and view.get("manager_revision") == 1,
                "models=%s max_workers=%s revision=%s" % (scope.catalog(), view.get("max_workers"), view.get("manager_revision")))
    scope.check("outbound Provider 沒有 endpoint", view.get("endpoint") in ("", None) and view.get("connection_mode") == "outbound")
    base = "/admin/providers/" + scope.name
    status, payload = admin("POST", base + "/sync", {})
    scope.check("outbound 拒絕主動同步", status == 409 and code_of(payload) == "invalid_state")
    scope.build_fixture()

    rid = scope.next_id("ok")
    result = scope.model_call(rid, "TAG=%s DELAY=0.5" % rid)
    receipt = scope.wait_receipt(rid, "receipt", ["succeeded"], 10)
    scope.check("完成一次推論（200）", result["status"] == 200, "status=%s code=%s" % (result["status"], result["code"]))
    scope.check("收據 succeeded、Provider 呼叫 succeeded", receipt["receipt"] == "succeeded" and receipt["provider_call"] == "succeeded",
                "receipt=%s provider_call=%s call_id=%s" % (receipt["receipt"], receipt["provider_call"], receipt["call_id"]))
    scope.check("用量正確（input=2、output=1）與上游只被呼叫一次",
                receipt["ledger"] == "succeeded" and receipt["input_tokens"] == 2 and receipt["output_tokens"] == 1 and up.count(rid) == 1,
                "ledger=%s input=%s output=%s upstream_calls=%s" % (receipt["ledger"], receipt["input_tokens"],
                                                                      receipt["output_tokens"], up.count(rid)))
    scope.evidence["inference"] = {"call_id": receipt["call_id"], **{k: receipt[k] for k in ("receipt", "provider_call", "ledger")},
                                   "input_tokens": receipt["input_tokens"], "output_tokens": receipt["output_tokens"],
                                   "upstream_calls": up.count(rid)}

    # revision：2 → 較舊的 1 與同 revision 不同清冊都要被拒絕。
    manager.stop()
    manager2 = Manager(scope, 2, ["summary-v1", "summary-v2"], 2)
    view = scope.wait_connected(expected_transport)
    scope.check("清冊變更遞增 revision 後重開成功（revision=2）", view.get("manager_revision") == 2 and scope.catalog() == ["summary-v1", "summary-v2"],
                "revision=%s models=%s" % (view.get("manager_revision"), scope.catalog()))
    change = {"model_id": "summary-v2", "enabled": False}
    _, preview = admin("POST", base + "/model-changes/preview", {"items": [change]}, 200)
    impact = preview["items"][0]
    scope.check("預檢可見完整影響", impact["impact_complete"] and impact["can_apply"])
    change.update(observed_version=impact["observed_version"], idempotency_key=scope.next_id("disable"))
    batch = {"preview_id": preview["preview_id"], "items": [change]}
    for replay in (False, True):
        _, applied = admin("POST", base + "/model-changes/apply", batch, 200)
        item = applied["items"][0]
        scope.check("重送讀回原收據" if replay else "停用第二個模型",
                    item["status"] == "succeeded" and item["replayed"] == replay)
    manager2.stop()
    older = Manager(scope, 1, ["summary-v1"], 2)
    older_exit = older.wait_exit(20)
    same = Manager(scope, 2, ["summary-v1"], 2)
    same_exit = same.wait_exit(20)
    conflict = "manager_revision_conflict" in older.log_text() and "manager_revision_conflict" in same.log_text()
    scope.check("manager.py 遇 revision 衝突停止（較舊 revision、同 revision 不同清冊）且不自動重開",
                older_exit not in (None, 0) and same_exit not in (None, 0) and conflict,
                "older_exit=%s same_exit=%s" % (older_exit, same_exit))
    status, payload = request("POST", "%s/v1/model-providers/%s/sessions" % (GW[scope.gateway], scope.name), scope.token,
                              {"protocol_version": 1, "client_name": "provider.sh", "client_version": "1", "manager_id": scope.name,
                               "revision": 1, "models": ["summary-v1"], "max_workers": 2, "busy_workers": 0})
    scope.check("Gateway 回 409 manager_revision_conflict", status == 409 and code_of(payload) == "manager_revision_conflict",
                "status=%s code=%s" % (status, code_of(payload)))

    # 服務停止：60 秒內 not_sent，之後模型不可用（403 policy_denied）。
    final = Manager(scope, 2, ["summary-v1", "summary-v2"], 2)
    scope.wait_connected(expected_transport)
    time.sleep(1)
    _, inventory = admin("GET", base + "/models", expect=200)
    scope.check("重連保留人工停用", any(m["model_id"] == "summary-v2" and m["present"] and not m["enabled"]
                                     for m in inventory["models"]))
    scope.check("重新連線後仍可推論", scope.model_call(scope.next_id("again"), "TAG=again DELAY=0")["status"] == 200)
    before = scope.provider_view().get("available_until")
    final.stop()
    stopped_at = time.time()
    rid = scope.next_id("gap")
    gap = scope.model_call(rid, "TAG=%s DELAY=0" % rid, wait=False, timeout=30)
    gap_receipt = scope.wait_receipt(rid, "receipt", ["not_sent", "failed", "unknown"], 10)
    scope.check("停止後 60 秒內新推論立即 not_sent（非 403，上游 0 次）",
                gap["status"] != 403 and gap_receipt["provider_call"] == "not_sent" and up.count(rid) == 0 and gap["elapsed"] < 10,
                "status=%s code=%s elapsed=%s provider_call=%s receipt=%s upstream_calls=%s call_id=%s" % (
                    gap["status"], gap["code"], gap["elapsed"], gap_receipt["provider_call"], gap_receipt["receipt"],
                    up.count(rid), gap_receipt["call_id"]))
    wait = max(0, 63 - (time.time() - stopped_at))
    time.sleep(wait)
    view = scope.provider_view()
    rid = scope.next_id("gone")
    gone = scope.model_call(rid, "TAG=%s DELAY=0" % rid, wait=False, timeout=30)
    scope.check("停止 60 秒後模型不可用（403 policy_denied，上游 0 次）",
                gone["status"] == 403 and gone["code"] == "policy_denied" and up.count(rid) == 0 and view.get("available") is False,
                "status=%s code=%s available=%s elapsed_since_stop=%.0f upstream_calls=%s" % (
                    gone["status"], gone["code"], view.get("available"), time.time() - stopped_at, up.count(rid)))
    scope.evidence["stop"] = {"available_until_before_stop": before, "gap": gap, "gone": gone}


# ---- SA10 ----
def case_sa10(scope):
    up, n = scope.upstream, 3
    scope.create_provider()
    manager = Manager(scope, 1, ["summary-v1"], n)
    view = scope.wait_connected()
    scope.check("max_workers=%d 的 session 已連線" % n, view.get("connection_state") == "connected" and view.get("max_workers") == n,
                "state=%s max_workers=%s transport=%s" % (view.get("connection_state"), view.get("max_workers"), view.get("transport")))
    scope.build_fixture()

    # (a) N 個推論同時完成
    results, ids = {}, [scope.next_id("par") for _ in range(n)]
    threads = [scope.spawn(results, i, i, "TAG=%s DELAY=1 BARRIER=%d" % (i, n)) for i in ids]
    for thread in threads:
        thread.join(60)
    receipts = [scope.wait_receipt(i, "receipt", ["succeeded"], 10) for i in ids]
    scope.check("%d 個推論同時進行並全部完成（上游同時在途峰值=%d）" % (n, n),
                all(results.get(i, {}).get("status") == 200 for i in ids) and up.peak == n,
                "statuses=%s peak=%s" % ([results.get(i, {}).get("status") for i in ids], up.peak))
    scope.check("每個推論上游只呼叫一次、收據 succeeded",
                all(up.count(i) == 1 for i in ids) and all(r["receipt"] == "succeeded" for r in receipts),
                "upstream_calls=%s receipts=%s call_ids=%s" % ([up.count(i) for i in ids], [r["receipt"] for r in receipts],
                                                               [r["call_id"] for r in receipts]))

    # (b) 第 N+1 個得到 not_sent
    results, held = {}, [scope.next_id("hold") for _ in range(n)]
    threads = [scope.spawn(results, i, i, "TAG=%s DELAY=10" % i) for i in held]
    full = up.wait_inflight(n, 30)
    over = scope.next_id("over")
    over_result = scope.model_call(over, "TAG=%s DELAY=0" % over, wait=False, timeout=30)
    over_receipt = scope.wait_receipt(over, "provider_call", ["not_sent", "failed", "unknown"], 15)
    scope.check("名額已滿（%d 個在途）時第 %d 個推論 not_sent，上游 0 次" % (n, n + 1),
                full and over_receipt["provider_call"] == "not_sent" and over_receipt["ledger"] == "not_sent" and up.count(over) == 0,
                "inflight_full=%s status=%s code=%s provider_call=%s ledger=%s receipt=%s upstream_calls=%s call_id=%s" % (
                    full, over_result["status"], over_result["code"], over_receipt["provider_call"], over_receipt["ledger"],
                    over_receipt["receipt"], up.count(over), over_receipt["call_id"]))
    for thread in threads:
        thread.join(60)
    scope.check("原本在途的 %d 個推論不受影響（200）" % n, all(results.get(i, {}).get("status") == 200 for i in held),
                "statuses=%s" % [results.get(i, {}).get("status") for i in held])

    # (c) 提供後 5 秒未接受回到佇列：暫停 manager（SIGSTOP），恢復後完成，上游只一次。
    stall = scope.next_id("stall")
    results = {}
    for _ in range(20):  # 等 Gateway 記錄的進行中數回到 0，否則會因「沒有名額」直接 not_sent
        if scope.provider_view().get("busy_workers") == 0:
            break
        time.sleep(0.5)
    os.kill(manager.proc.pid, signal.SIGSTOP)
    thread = scope.spawn(results, stall, stall, "TAG=%s DELAY=0" % stall)
    started, offers = time.time(), 0
    while time.time() - started < 20:
        offers = scope.receipt(stall).get("offers") or 0
        if offers >= 2:
            break
        time.sleep(0.5)
    requeued_after = round(time.time() - started, 1)
    os.kill(manager.proc.pid, signal.SIGCONT)
    thread.join(60)
    stall_receipt = scope.wait_receipt(stall, "receipt", ["succeeded"], 15)
    scope.check("提供後未接受：重新提供（offer 次數≥2，約 5 秒）",
                offers >= 2 and 4 <= requeued_after <= 15, "offers=%s after=%ss call_id=%s" % (offers, requeued_after, stall_receipt["call_id"]))
    scope.check("恢復後接受並完成，上游只被呼叫一次",
                results.get(stall, {}).get("status") == 200 and stall_receipt["receipt"] == "succeeded" and up.count(stall) == 1,
                "status=%s receipt=%s upstream_calls=%s" % (results.get(stall, {}).get("status"), stall_receipt["receipt"], up.count(stall)))

    # (d) 服務接受呼叫後被終止（SIGKILL）：收據 unknown，上游只一次。
    doomed = scope.next_id("kill")
    results = {}
    thread = scope.spawn(results, doomed, doomed, "TAG=%s DELAY=30" % doomed)
    reached = up.wait_count(doomed, 1, 30)
    scope.wait_receipt(doomed, "provider_call", ["accepted"], 10)
    manager.kill()
    killed_at = time.time()
    thread.join(150)
    doomed_receipt = scope.wait_receipt(doomed, "receipt", ["unknown", "failed", "not_sent"], 20)
    time.sleep(8)
    replay = scope.model_call(doomed, "TAG=%s DELAY=30" % doomed, wait=False, timeout=20)
    scope.evidence["killed_replay"] = replay
    scope.check("接受呼叫後終止服務：收據 unknown、Provider 呼叫 unknown",
                doomed_receipt["receipt"] == "unknown" and doomed_receipt["provider_call"] == "unknown",
                "status=%s code=%s receipt=%s provider_call=%s ledger=%s after=%.0fs call_id=%s" % (
                    results.get(doomed, {}).get("status"), results.get(doomed, {}).get("code"), doomed_receipt["receipt"],
                    doomed_receipt["provider_call"], doomed_receipt["ledger"], time.time() - killed_at, doomed_receipt["call_id"]))
    scope.check("上游只被呼叫一次（終止後不重送、重送同一 request_id 也不再呼叫）", reached and up.count(doomed) == 1,
                "upstream_calls=%s replay_status=%s replay_code=%s" % (up.count(doomed), replay["status"], replay["code"]))


# ---- SA11 ----
def start_proxy(upstream_port, read_timeout="60s"):
    import socket
    sock = socket.socket()
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
    sock.close()
    proc = subprocess.Popen([OSCTL, "proxy", "-listen", "127.0.0.1:%d" % port, "-upstream", "127.0.0.1:%d" % upstream_port,
                             "-read-timeout", read_timeout], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    CLEANUP.append(proc.kill)
    time.sleep(0.5)
    return port, proc


def case_sa11(scope):
    """A：G1（期限 300 秒）上的 70 秒推論；B 在 case_sa11_late 以另一個範圍執行。"""
    up = scope.upstream
    scope.create_provider()
    Manager(scope, 1, ["summary-v1"], 2)
    scope.wait_connected()
    scope.build_fixture()
    proxy_port, _ = start_proxy(GW_PORT[1])
    long_id = scope.next_id("long")
    result = scope.model_call(long_id, "TAG=%s DELAY=70" % long_id,
                              base="http://127.0.0.1:%d" % proxy_port, timeout=200)
    receipt = scope.receipt(long_id)
    scope.check("長推論（經 60 秒讀取逾時 proxy）以 202 輪詢後取得 200",
                result["status"] == 200 and result["elapsed"] >= 68 and result["pending_replies"] >= 2,
                "status=%s elapsed=%ss pending_202=%s" % (result["status"], result["elapsed"], result["pending_replies"]))
    scope.check("長推論收據 succeeded，上游只被呼叫一次",
                receipt["receipt"] == "succeeded" and up.count(long_id) == 1,
                "receipt=%s provider_call=%s upstream_calls=%s call_id=%s" % (receipt["receipt"], receipt["provider_call"],
                                                                             up.count(long_id), receipt["call_id"]))


def case_sa11_late(scope):
    """G2（期限 90 秒）：推論 100 秒超過截止時間，記為 unknown，上游只一次。"""
    up = scope.upstream
    scope.create_provider()
    Manager(scope, 1, ["summary-v1"], 2)
    scope.wait_connected()
    scope.build_fixture()
    late = scope.next_id("late")
    result = scope.model_call(late, "TAG=%s DELAY=100" % late, wait=True, timeout=200)
    receipt = scope.wait_receipt(late, "receipt", ["unknown", "failed", "succeeded", "not_sent"], 20)
    time.sleep(12)
    scope.check("超過截止時間（期限 90 秒、推論 100 秒）回 502 model_provider_failed",
                result["status"] == 502 and result["code"] == "model_provider_failed" and 80 <= result["elapsed"] <= 100,
                "status=%s code=%s elapsed=%ss" % (result["status"], result["code"], result["elapsed"]))
    scope.check("收據記為 unknown，Provider 呼叫 unknown",
                receipt["receipt"] == "unknown" and receipt["provider_call"] == "unknown",
                "receipt=%s provider_call=%s ledger=%s call_id=%s" % (receipt["receipt"], receipt["provider_call"],
                                                                    receipt["ledger"], receipt["call_id"]))
    scope.check("上游只被呼叫一次（不重送）", up.count(late) == 1, "upstream_calls=%s" % up.count(late))


# ---- SA1（推論部分） ----
def gateway_connections(pid):
    """回傳 Gateway 程序所有 TCP 連線的 (本地埠, 遠端埠)。"""
    out = subprocess.run(["lsof", "-nP", "-a", "-p", str(pid), "-iTCP"], capture_output=True, text=True).stdout
    pairs = []
    for line in out.splitlines()[1:]:
        match = re.search(r":(\d+)->[^:\s]+:(\d+)", line)
        if match:
            pairs.append((int(match.group(1)), int(match.group(2))))
    return pairs


def case_sa1(scope):
    up = scope.upstream
    scope.create_provider()
    manager = Manager(scope, 1, ["summary-v1"], 2)
    scope.wait_connected()
    scope.build_fixture()
    view = scope.provider_view()
    rid = scope.next_id("sa1")
    results = {}
    thread = scope.spawn(results, rid, rid, "TAG=%s DELAY=6" % rid)
    outbound, seen, port = set(), 0, GW_PORT[scope.gateway]
    while thread.is_alive():
        for local, remote in gateway_connections(GW_PID[scope.gateway]):
            seen += 1
            if local != port and remote != DB_PORT and local != DB_PORT:  # 不是入站、也不是連資料庫
                outbound.add(remote)
        time.sleep(0.2)
    receipt = scope.wait_receipt(rid, "receipt", ["succeeded"], 10)
    scope.check("outbound Provider 不設 endpoint，Gateway 沒有可連的 Provider 位址",
                view.get("endpoint") in ("", None) and view.get("connection_mode") == "outbound",
                "endpoint=%r mode=%s" % (view.get("endpoint"), view.get("connection_mode")))
    scope.check("推論期間 Gateway 沒有對外連線（只有入站與資料庫 %d；取樣 %d 筆連線）" % (DB_PORT, seen),
                not outbound and seen > 0, "outbound_remote_ports=%s samples=%d" % (sorted(outbound), seen))
    scope.check("manager.py 連出模式沒有任何監聽埠", manager.listening_ports() == [], "listening=%d" % len(manager.listening_ports()))
    scope.check("推論完成（200、收據 succeeded、上游一次）",
                results.get(rid, {}).get("status") == 200 and receipt["receipt"] == "succeeded" and up.count(rid) == 1,
                "status=%s receipt=%s upstream_calls=%s call_id=%s" % (results.get(rid, {}).get("status"), receipt["receipt"],
                                                                      up.count(rid), receipt["call_id"]))
    scope.evidence["note"] = "只驗證 Gateway 沒有對 Provider 發出連線；未在作業系統層封鎖 Gateway 對外連線（需要 root 的 pf/防火牆）。"


CASES = {
    "sa9_nows": ("sa9-nows", 1, "nows", lambda s: case_sa9(s, "long_poll")),
    "sa9_ws": ("sa9-ws", 1, "ws", lambda s: case_sa9(s, "websocket")),
    "sa10": ("sa10", 1, "ws", case_sa10),
    "sa11": ("sa11", 1, "ws", case_sa11),
    "sa11_late": ("sa11-late", 2, "ws", case_sa11_late),
    "sa1": ("sa1", 1, "ws", case_sa1),
}


def run_case(case):
    name, gateway, which, body = CASES[case]
    scope = Scope(name, gateway, which)
    scope.case = case
    started = time.time()
    try:
        body(scope)
    except Exception as error:  # 不輸出例外內容以外的資料
        scope.check("案例執行完成", False, "%s: %s" % (type(error).__name__, str(error)[:200]))
    result = summarize(scope)
    result["seconds"] = round(time.time() - started)
    scope.stop_beat.set()
    with PRINT_LOCK:
        print(json.dumps(result, ensure_ascii=False), flush=True)
    return result


def main():
    wanted = [c for c in ENV["OS_CASES"].split(",") if c]
    expanded = []
    for case in wanted:
        expanded.append(case)
        if case == "sa11":
            expanded.append("sa11_late")
    unknown = [c for c in expanded if c not in CASES]
    if unknown:
        print("未知案例：%s" % unknown, file=sys.stderr)
        return 2
    results, threads = [], []
    lock = threading.Lock()

    def worker(case):
        outcome = run_case(case)
        with lock:
            results.append(outcome)

    for case in expanded:
        thread = threading.Thread(target=worker, args=(case,))
        thread.start()
        threads.append(thread)
    for thread in threads:
        thread.join()
    for action in CLEANUP:
        try:
            action()
        except Exception:
            pass
    log("")
    for outcome in sorted(results, key=lambda r: r["case"]):
        log("[%s] %s（%ss）" % (outcome["status"], outcome["case"], outcome["seconds"]))
        for check in outcome["checks"]:
            log("   %s %s — %s" % ("✓" if check["ok"] else "✗", check["name"], check["detail"]))
    return 0 if all(r["status"] == "pass" for r in results) else 1


if __name__ == "__main__":
    sys.exit(main())
