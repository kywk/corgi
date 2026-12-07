"""rollback.sh 的驗證驅動（只用 Python 3 標準函式庫）。

SA12 退回演練：新版 Gateway → 前一版 Gateway（develop 建置，同一資料庫與位址）→ 新版 Gateway。
客戶端為新版 cmd/node（session，預設）與 worker-mcp（stdio）。判定：
  A 新版：cmd/node 與 worker-mcp 建立 session；worker-mcp 完成一件任務。
  B 前一版：POST /sessions 回 404；cmd/node 自動退回 /heartbeat 舊協定仍在線；worker-mcp 以舊協定完成一件任務。
  C 切回新版：客戶端恢復 session（新 epoch），worker-mcp 再完成一件任務。
SA13：跑完後掃描隔離資料庫、Gateway 日誌、客戶端日誌與 HTTP 回應（token 樣式、已知測試 token、合成提示詞）；
      credential_type "mtls" 回 400。
輸出：每個檢查一行 JSON。不輸出 token、Authorization 標頭或推論正文。
"""
import json
import os
import re
import secrets
import signal
import subprocess
import sys
import threading
import http.server
import time
import urllib.error
import urllib.request

ENV = os.environ
TMP = ENV["OS_TMP"]
ADMIN = ENV["OS_ADMIN_TOKEN"]
PORT = int(ENV["OS_RB_PORT"])
MPORT = PORT + 100
BASE = "http://127.0.0.1:%d" % PORT
NEW_BIN, OLD_BIN = ENV["OS_NEW_GATEWAY"], ENV["OS_OLD_GATEWAY"]
NODE_BIN, WORKER_BIN, OSCTL = ENV["OS_NODE_BIN"], ENV["OS_WORKER_BIN"], TMP + "/osctl"
RUN = secrets.token_hex(3)
PROMPT = "OS12-SYNTH-PROMPT-" + secrets.token_hex(8)  # 合成提示詞：只放在任務輸入
CAP = "notes.summarize"
results = []
captured = []  # (標籤, 回應文字)：供 SA13 掃描 HTTP 回應
known = {}  # 標籤 -> 已知字串（token 與合成提示詞）
procs = []
gateway = {"proc": None, "which": None}


def log(msg):
    print(msg, file=sys.stderr, flush=True)


def emit(name, ok, **detail):
    results.append(bool(ok))
    print(json.dumps({"scenario": name, "status": "pass" if ok else "fail", **detail}, ensure_ascii=False), flush=True)
    return ok


def http_call(method, path, token=None, body=None, tag=None, timeout=40, headers=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            status, raw = r.status, r.read()
    except urllib.error.HTTPError as e:
        status, raw = e.code, e.read()
    except OSError:
        return -1, None
    text = raw.decode("utf-8", "replace")
    if tag:
        captured.append((tag, text))
    try:
        return status, (json.loads(text) if text else None)
    except ValueError:
        return status, None


def code_of(p):
    e = p.get("error") if isinstance(p, dict) else None
    return e.get("code") if isinstance(e, dict) else None


def admin(method, path, body=None, expect=None, tag=None):
    s, p = http_call(method, "/v1" + path, ADMIN, body, tag=tag)
    if expect is not None and s != expect:
        raise RuntimeError("admin %s %s 回 %s %s" % (method, path, s, code_of(p)))
    return s, p


# ---- Gateway 啟停（同一位址、同一資料庫） ----
def gw_env():
    return {**{k: ENV[k] for k in ("PATH", "HOME", "TMPDIR") if k in ENV},
            "GATEWAY_DATABASE_URL": ENV["OS_DSN"], "GATEWAY_ADMIN_TOKEN": ADMIN, "GATEWAY_ENCRYPTION_KEY": ENV["OS_ENC_KEY"],
            "GATEWAY_ADDR": "127.0.0.1:%d" % PORT, "GATEWAY_METRICS_ADDR": "127.0.0.1:%d" % MPORT,
            "GATEWAY_METRICS_TOKEN": ENV["OS_METRICS_TOKEN"]}


def start_gateway(which):
    binary = NEW_BIN if which == "new" else OLD_BIN
    logf = open("%s/gateway-%s.log" % (TMP, which), "ab")
    p = subprocess.Popen([binary], env=gw_env(), stdout=logf, stderr=logf)
    gateway.update(proc=p, which=which)
    deadline = time.time() + 40
    while time.time() < deadline:
        if p.poll() is not None:
            return False
        s, _ = http_call("GET", "/healthz", timeout=2)
        if s == 200:
            return True
        time.sleep(0.3)
    return False


def stop_gateway():
    p = gateway["proc"]
    if p and p.poll() is None:
        p.send_signal(signal.SIGTERM)
        try:
            p.wait(15)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()
    gateway.update(proc=None, which=None)


# ---- 假結果端點 ----
class Results(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", "0")))
        body = b'{"result_ref":"results/os12"}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


# ---- 測試資料 ----
PROJECT, WS, POOL, AGENT = "os12-rb-" + RUN, "ws", "os12-rb-pool-" + RUN, "os12-rb-agent-" + RUN
WORKER_ID, NODE_ID = "os12-rb-worker-" + RUN, "os12-rb-node-" + RUN
consumer = {}
USER = {"X-Gateway-User-ID": "os12-user"}


def setup_fixture():
    policy = {"workspace_ids": [WS], "capabilities": [CAP], "resource_pools": [POOL], "model_ids": ["assistant"],
              "max_concurrency": 1000, "model_request_budget": 1000}
    admin("POST", "/admin/projects", {"id": PROJECT, "name": PROJECT, "limits": policy, "policy": policy}, 201)
    admin("PUT", "/admin/projects/%s/workspaces/%s" % (PROJECT, WS), {"name": WS, "enabled": True}, 200)
    admin("PUT", "/admin/resource-pools/" + POOL, {"capacity": 8}, 200)
    admin("POST", "/admin/company-agents", {"id": AGENT, "name": AGENT, "enabled": True, "capability": CAP, "model_id": "",
          "model_route": "external", "model_requests": 0, "tools": [], "harness": "", "skills": [],
          "pricing": {"kind": "free", "amount_minor": 0, "currency": ""}}, 201)
    admin("PUT", "/admin/projects/%s/workspaces/%s/agents/%s" % (PROJECT, WS, AGENT), {"allow_project_customization": False}, 200)
    _, key = admin("POST", "/admin/projects/%s/keys" % PROJECT, {"name": "os12", "workspace_ids": [WS]}, 201, tag="issue")
    consumer["token"] = key["token"]
    known["project_key"] = key["token"]
    _, w = admin("POST", "/admin/nodes", {"id": WORKER_ID, "name": WORKER_ID, "kind": "worker", "mode": "self_managed",
                 "model_route": "external", "capacity": 1, "pool_id": POOL, "project_ids": [PROJECT], "workspace_ids": [WS]}, 201, tag="issue")
    known["worker_node_token"] = w["token"]
    _, n = admin("POST", "/admin/nodes", {"id": NODE_ID, "name": NODE_ID, "kind": "worker", "mode": "managed",
                 "model_route": "gateway", "capacity": 1, "pool_id": POOL, "project_ids": [PROJECT]}, 201, tag="issue")
    known["node_token"] = n["token"]
    known["admin_token"], known["metrics_token"] = ADMIN, ENV["OS_METRICS_TOKEN"]
    known["synthetic_prompt"] = PROMPT


def submit(label):
    key = "os12-rb-%s-%s" % (label, RUN)
    s, p = http_call("POST", "/v1/tasks", consumer["token"], {"workspace_id": WS, "agent_id": AGENT,
                     "input": {"note": PROMPT, "case": key}, "idempotency_key": key}, tag="task", headers=USER)
    assert s == 202, "送件回 %s %s" % (s, code_of(p))
    return p["task_id"]


def task_status(tid):
    s, p = http_call("GET", "/v1/tasks/" + tid, consumer["token"], tag="task", headers=USER)
    return (p or {}).get("status") if s == 200 else "http_%s" % s


def wait_status(tid, want, timeout=30):
    end, st = time.time() + timeout, None
    while time.time() < end:
        st = task_status(tid)
        if st == want:
            return st
        time.sleep(0.5)
    return st


def node_view(node_id):
    s, p = admin("GET", "/admin/nodes", tag="admin")
    for n in (p or {}).get("nodes", []):
        if n.get("node_id") == node_id:
            return n
    return {}


def wait_node(node_id, pred, timeout=40):
    end, v = time.time() + timeout, {}
    while time.time() < end:
        v = node_view(node_id)
        if v and pred(v):
            return True, v
        time.sleep(0.5)
    return False, v


def brief(v):
    return {k: v.get(k) for k in ("status", "connection_state", "transport", "session_epoch") if k in v}


# ---- 客戶端 ----
def start_node_client(session_enabled=True):
    cfg = {"gateway_url": BASE, "node_id": NODE_ID, "kind": "worker", "model_route": "gateway", "capacity": 1,
           "capabilities": [CAP], "disable_session": not session_enabled,
           "projects": {PROJECT: {"result_url": "http://127.0.0.1:9/result"}}}
    path = TMP + "/node.json"
    with open(path, "w") as f:
        json.dump(cfg, f)
    os.chmod(path, 0o600)
    logf = open(TMP + "/cmd-node.log", "ab")
    p = subprocess.Popen([NODE_BIN, "-config", path, "-kind", "worker"],
                         env={"PATH": ENV["PATH"], "GATEWAY_NODE_TOKEN": known["node_token"]}, stdout=logf, stderr=logf)
    procs.append(p)
    return p


class Worker:
    """worker-mcp stdio（MCP JSON-RPC）。"""

    def __init__(self, result_url):
        state = TMP + "/worker-state"
        os.makedirs(state, mode=0o700, exist_ok=True)
        cfg = {"gateway_url": BASE, "node_id": WORKER_ID, "kind": "worker", "model_route": "external", "capacity": 1,
               "capabilities": [CAP], "state_dir": state, "projects": {PROJECT: {"result_url": result_url}}}
        path = TMP + "/worker.json"
        with open(path, "w") as f:
            json.dump(cfg, f)
        os.chmod(path, 0o600)
        self.errlog = open(TMP + "/worker-mcp.log", "ab")
        self.p = subprocess.Popen([WORKER_BIN, "-config", path], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=self.errlog,
                                  env={"PATH": ENV["PATH"], "GATEWAY_NODE_TOKEN": known["worker_node_token"]})
        procs.append(self.p)
        self.id = 0
        self.rpc("initialize", {"protocolVersion": "2025-11-25", "capabilities": {}, "clientInfo": {"name": "os12", "version": "1"}})
        self.p.stdin.write(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        self.p.stdin.flush()

    def rpc(self, method, params):
        self.id += 1
        self.p.stdin.write((json.dumps({"jsonrpc": "2.0", "id": self.id, "method": method, "params": params}) + "\n").encode())
        self.p.stdin.flush()
        line = self.p.stdout.readline()
        return json.loads(line) if line else {}

    def call(self, name, args):
        reply = self.rpc("tools/call", {"name": name, "arguments": args})
        result = reply.get("result", {})
        content = result.get("structuredContent")
        if content is None:
            try:
                content = json.loads(result["content"][0]["text"])
            except (KeyError, IndexError, ValueError, TypeError):
                content = {}
        return content

    def run_one(self, claim_timeout=60):
        """check_in → claim（重試到領到件）→ finish succeeded。回傳 (attempt_id, claim 次數)。"""
        ci = self.call("corgi_worker_check_in", {})
        self.diag = {"check_in": ci.get("status") or ci.get("error") or str(ci)[:80]}
        end, tries = time.time() + claim_timeout, 0
        while time.time() < end:
            tries += 1
            got = self.call("corgi_worker_claim", {})
            self.diag["last_claim"] = got.get("status") or got.get("error") or str(got)[:80]
            if got.get("status") == "assigned":
                attempt = got["assignment"]["attempt_id"]
                done = self.call("corgi_worker_finish", {"attempt_id": attempt, "status": "succeeded", "output": "ok"})
                self.diag["finish"] = done.get("status") or done.get("error") or str(done)[:80]
                return attempt, tries, done
            time.sleep(1)
        return None, tries, {}

    def stop(self):
        try:
            self.p.stdin.close()
            self.p.wait(8)
        except Exception:
            self.p.kill()


def main():
    status = 0
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Results)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    result_url = "http://127.0.0.1:%d/result" % srv.server_address[1]
    worker = None
    try:
        # ---- A：新版 Gateway ----
        assert start_gateway("new"), "新版 Gateway 沒有就緒"
        setup_fixture()
        node_proc = start_node_client()
        ok, v = wait_node(NODE_ID, lambda n: n.get("connection_state") == "connected" and n.get("session_epoch") is not None)
        epoch_a = v.get("session_epoch")
        emit("rb_a_node_session", ok, node=brief(v), client="cmd/node")
        worker = Worker(result_url)
        t_a = submit("a")
        attempt, tries, done = worker.run_one()
        ok_task = wait_status(t_a, "succeeded") == "succeeded"
        okw, vw = wait_node(WORKER_ID, lambda n: n.get("connection_state") == "connected")
        emit("rb_a_worker_task", attempt is not None and ok_task, attempt_id=attempt, diag=worker.diag, task_status=task_status(t_a), claim_tries=tries, node=brief(vw), client="worker-mcp")

        # ---- B：前一版 Gateway（develop）----
        stop_gateway()
        t0 = time.time()
        assert start_gateway("old"), "前一版 Gateway 沒有就緒（可能無法使用已升級的資料庫）"
        s, p = http_call("POST", "/v1/nodes/%s/sessions" % WORKER_ID, known["worker_node_token"],
                         {"protocol_version": 1, "client_name": "os12-rollback", "client_version": "0"}, tag="session_probe")
        emit("rb_b_sessions_404", s == 404, http_status=s, error_code=code_of(p))
        # cmd/node 退回舊協定：舊版 Gateway 只會看到 /heartbeat，節點持續在線（last_heartbeat_at 前進）。
        def hb_since(n):
            return n.get("last_heartbeat_at") is not None and n.get("status") not in ("offline", None)
        ok, v = wait_node(NODE_ID, hb_since, timeout=90)
        first = v.get("last_heartbeat_at")
        moved, v2, end = False, v, time.time() + 90
        while time.time() < end and not moved:
            time.sleep(3)
            v2 = node_view(NODE_ID)
            moved = v2.get("last_heartbeat_at") != first
        emit("rb_b_live_node_falls_back", ok and moved and node_proc.poll() is None, fell_back_after_seconds=round(time.time() - t0, 1),
             heartbeat_advanced=moved, client_alive=node_proc.poll() is None,
             known_defect="執行中的 session 客戶端重連遇 404 會無限重試而不退回舊協定（runtime/session_client.go：unsupported 只在 l.opened == nil 時成立）", node=brief(v2), client="cmd/node")
        worker.stop()
        worker = Worker(result_url)  # stdio 模式一個工作階段處理一件：每階段開新程序（沿用同一 state_dir）
        # B2：重新啟動 cmd/node（對前一版 Gateway 開 session 即回 404）→ 退回舊協定。
        node_proc.send_signal(signal.SIGTERM)
        try:
            node_proc.wait(15)
        except subprocess.TimeoutExpired:
            node_proc.kill()
        t2 = time.time()
        node_proc = start_node_client()
        base_hb = node_view(NODE_ID).get("last_heartbeat_at")
        ok2, v3 = wait_node(NODE_ID, lambda n: n.get("status") == "online" and n.get("last_heartbeat_at") not in (None, base_hb), timeout=90)
        emit("rb_b_node_restart_falls_back", ok2 and node_proc.poll() is None, fell_back_after_seconds=round(time.time() - t2, 1),
             node=brief(v3), client="cmd/node", note="重啟後對舊版開 session 回 404，自動改用 /heartbeat 舊協定並持續在線")
        worker.stop()
        worker = Worker(result_url)  # stdio 模式一個工作階段處理一件：每階段開新程序（沿用同一 state_dir）
        t_b = submit("b")
        attempt, tries, done = worker.run_one(claim_timeout=90)
        ok_task = wait_status(t_b, "succeeded") == "succeeded"
        emit("rb_b_worker_task_legacy", attempt is not None and ok_task, attempt_id=attempt, diag=worker.diag, task_status=task_status(t_b), claim_tries=tries, client="worker-mcp")

        # ---- C：切回新版 ----
        stop_gateway()
        t1 = time.time()
        assert start_gateway("new"), "切回新版 Gateway 失敗"
        ok, v = wait_node(NODE_ID, lambda n: n.get("connection_state") == "connected" and n.get("session_epoch") is not None, timeout=60)
        auto = ok
        if not ok:  # 舊協定客戶端不會自行升級：重啟後恢復 session
            node_proc.send_signal(signal.SIGTERM)
            try:
                node_proc.wait(15)
            except subprocess.TimeoutExpired:
                node_proc.kill()
            node_proc = start_node_client()
            ok, v = wait_node(NODE_ID, lambda n: n.get("connection_state") == "connected" and n.get("session_epoch") is not None, timeout=60)
        emit("rb_c_node_session_resumed", ok and node_proc.poll() is None, resumed_after_seconds=round(time.time() - t1, 1),
             resumed_without_restart=auto, epoch_before=epoch_a, epoch_after=v.get("session_epoch"), node=brief(v), client="cmd/node")
        worker.stop()
        worker = Worker(result_url)
        t_c = submit("c")
        attempt, tries, done = worker.run_one(claim_timeout=90)
        ok_task = wait_status(t_c, "succeeded") == "succeeded"
        okw, vw = wait_node(WORKER_ID, lambda n: n.get("connection_state") == "connected", timeout=60)
        emit("rb_c_worker_task_session", attempt is not None and ok_task, attempt_id=attempt, diag=worker.diag, task_status=task_status(t_c), claim_tries=tries, node=brief(vw), client="worker-mcp")

        # ---- SA13：mtls 與外洩掃描 ----
        pid = "os12-rb-prov-" + RUN
        admin("PUT", "/admin/workbench/providers/" + pid, {"kind": "mcp_manager", "name": pid, "connection_mode": "outbound",
              "enabled": True, "expected_version": 0}, 200)
        s, p = http_call("POST", "/v1/admin/workbench/providers/%s/credentials" % pid, ADMIN, {"credential_type": "mtls"}, tag="mtls")
        emit("sa13_mtls_400", s == 400 and code_of(p) == "invalid_request", http_status=s, error_code=code_of(p))
        s, p = http_call("POST", "/v1/admin/workbench/providers/%s/credentials" % pid, ADMIN, {"credential_type": "bearer"}, tag="issue")
        known["provider_token"] = (p or {}).get("token", "")
    except Exception as e:  # noqa: BLE001
        emit("rollback_error", False, reason=str(e)[:300])
    finally:
        if worker:
            worker.stop()
        for p in procs:
            if p.poll() is None:
                p.send_signal(signal.SIGTERM)
        for p in procs:
            try:
                p.wait(8)
            except subprocess.TimeoutExpired:
                p.kill()
        srv.shutdown()
    scan(status)
    # 結束前最後再停 Gateway（掃描需要資料庫，不需要 Gateway）
    stop_gateway()
    return 0 if all(results) else 1


def scan(_status):
    # HTTP 回應：token 只允許出現在核發回應（tag=issue）；合成提示詞只允許出現在任務回應（tag=task，為使用者自己的輸入）。
    tok = re.compile(r"gw_(node|project|session|provider)_[A-Za-z0-9_-]{8,}")
    leaks = {"token_in_non_issue_responses": 0, "prompt_in_non_task_responses": 0}
    for tag, text in captured:
        if tag != "issue" and (tok.search(text) or any(v and v in text for k, v in known.items() if k.endswith("token"))):
            leaks["token_in_non_issue_responses"] += 1
        if tag != "task" and PROMPT in text:
            leaks["prompt_in_non_task_responses"] += 1
    emit("sa13_http_responses", not any(leaks.values()), responses=len(captured), **leaks)
    lit = TMP + "/literals.tsv"
    fd = os.open(lit, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        for k, v in known.items():
            if v:
                f.write("%s\t%s\n" % (k, v))
    files = []
    for name in ("gateway-new.log", "gateway-old.log", "cmd-node.log", "worker-mcp.log"):
        if os.path.exists("%s/%s" % (TMP, name)):
            files += ["-file", "%s/%s" % (TMP, name)]
    out = subprocess.run([OSCTL, "scan", "-dsn", ENV["OS_DSN"], "-schema", ENV["OS_SCHEMA"], "-literals", lit, "-allow-literal", "gateway_tasks.input:synthetic_prompt"] + files,
                         capture_output=True, text=True, env={"PATH": ENV["PATH"], "OS_SCHEMA": ENV["OS_SCHEMA"]})
    for line in out.stdout.splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        if d.get("status") == "fail" or d.get("scenario") == "sa13_scan_db_coverage":
            results.append(d.get("status") != "fail")
            print(line, flush=True)
    emit("sa13_scan_summary", out.returncode == 0, exit_code=out.returncode, note="只列出有命中的位置；覆蓋範圍見 sa13_scan_db_coverage")
    os.remove(lit)


if __name__ == "__main__":
    sys.exit(main())
