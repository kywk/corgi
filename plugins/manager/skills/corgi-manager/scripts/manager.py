"""Corgi MCP model provider. Run one process per approved worker pool."""
import argparse
import hmac
import json
import os
import random
import signal
import ssl
import sys
import threading
import time
import urllib.error
import urllib.request
from datetime import datetime, timezone
from urllib.parse import urlsplit
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

try:  # 選用：未安裝時連出模式自動使用長輪詢
    from websockets.sync.client import connect as ws_connect
    import websockets.exceptions as ws_exc
except ImportError:
    ws_connect = ws_exc = None

VERSION = "2026-07-28"
EXTENSION = "com.github.whippet.corgi/model-provider"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class WorkerPool:
    def __init__(self, limit):
        self.limit = limit
        self.busy = 0
        self.lock = threading.Lock()

    def acquire(self):
        with self.lock:
            if self.busy >= self.limit:
                return False
            self.busy += 1
            return True

    def release(self):
        with self.lock:
            self.busy -= 1

    def snapshot(self):
        with self.lock:
            return {"max_workers": self.limit, "busy_workers": self.busy}


def chat_upstream(config, headers, request, timeout=90):
    """呼叫上游 Chat Completions。inbound 與 outbound 共用；HTTPError、逾時等由呼叫端分類。"""
    upstream = urllib.request.Request(config["chat_url"], json.dumps(request).encode(), headers=headers)
    with urllib.request.build_opener(NoRedirect()).open(upstream, timeout=timeout) as response:
        body = json.load(response)
    if not isinstance(body, dict) or not isinstance(body.get("choices"), list):
        raise RuntimeError()
    return body


class Manager(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != "/mcp":
            return self.send_error(404)
        if not hmac.compare_digest(self.headers.get("Authorization", "").encode(),
                                   self.server.authorization):
            return self.send_error(401)
        request_id = None
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 4 * 1024 * 1024:
                return self.send_error(413)
            message = json.loads(self.rfile.read(length))
            request_id = message["id"]
            params = message["params"]
            meta = params["_meta"]
            if (message["jsonrpc"] != "2.0" or meta["io.modelcontextprotocol/protocolVersion"] != VERSION
                    or meta["io.modelcontextprotocol/clientCapabilities"]["extensions"][EXTENSION]["version"] != 1):
                raise ValueError()
            result = self.dispatch(message["method"], params)
            reply = {"result": {"resultType": "complete", **result}}
        except (KeyError, TypeError, ValueError):
            reply = {"error": {"code": -32602, "message": "Invalid parameters"}}
        except (OSError, RuntimeError):
            reply = {"error": {"code": -32000, "message": "Worker unavailable"}}
        data = json.dumps({"jsonrpc": "2.0", "id": request_id, **reply}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def dispatch(self, method, params):
        config = self.server.config
        identity = {"manager_id": config["manager_id"], "revision": config["revision"]}
        if method == "server/discover":
            extension = {"version": 1, "manager_id": config["manager_id"]}
            return {"supportedVersions": [VERSION], "capabilities": {"extensions": {EXTENSION: extension}}}
        if params["manager_id"] != config["manager_id"]:
            raise ValueError()
        if method == "corgi/models/list":
            return {**identity, "models": config["models"], **self.server.slots.snapshot()}
        if method != "corgi/models/chat" or params["revision"] != config["revision"]:
            raise ValueError()
        request = params["request"]
        if request["model"] not in config["models"] or request.get("stream"):
            raise ValueError()
        if not self.server.slots.acquire():
            raise RuntimeError()
        try:
            body = chat_upstream(config, self.server.upstream_headers, request)
            return {**identity, "response": body}
        finally:
            self.server.slots.release()


SUBPROTOCOL = "corgi.session.v1"
UPSTREAM_MARGIN = 5      # 秒：依截止時間計算上游逾時時預留
IDLE_TIMEOUT = 45        # 秒：WebSocket 沒收到任何訊息就重連
WS_RETRY_SECONDS = 1800  # 長輪詢期間重試 WebSocket 的間隔


class Fatal(Exception):
    """不可自動復原：停止並回報部署者。"""


class Reopen(Exception):
    """session 已失效：重開 session。"""


class Retry(Exception):
    def __init__(self, message="", retry_after=None):
        super().__init__(message)
        self.retry_after = retry_after


def parse_time(value):
    return datetime.strptime(value.split(".")[0].rstrip("Z"), "%Y-%m-%dT%H:%M:%S").replace(
        tzinfo=timezone.utc).timestamp()


def upstream_timeout(deadline, now):
    """上游逾時 = deadline − 現在 − 5 秒；不足 1 秒代表來不及，回傳 None。"""
    remaining = parse_time(deadline) - now - UPSTREAM_MARGIN
    return None if remaining < 1 else min(remaining, 3600)


class Backoff:
    """完全隨機抖動的指數退避：sleep = random(0, min(30, 2^n))；收到狀態後歸零。"""

    def __init__(self, rng=random.random):
        self.n = 0
        self.rng = rng

    def next(self, retry_after=None, holding=False):
        """holding：持有已接受的呼叫時上限 2 秒（含 Retry-After），否則上限 30 秒（契約 1.0.3）。"""
        if retry_after is not None:
            return min(float(retry_after), 2.0) if holding else float(retry_after)
        delay = self.rng() * min(2 if holding else 30, 2 ** self.n)
        self.n += 1
        return delay

    def reset(self):
        self.n = 0


def error_code(data):
    error = data.get("error") if isinstance(data, dict) else None
    return error.get("code") if isinstance(error, dict) else None


class OutboundClient:
    def __init__(self, config, token, upstream_headers):
        self.config = config
        self.provider = config["manager_id"]
        self.base = config["gateway_url"].rstrip("/")
        self.ws_base = "ws" + self.base[4:]  # http→ws、https→wss（測試可覆寫）
        self.token = token
        self.upstream_headers = upstream_headers
        self.slots = WorkerPool(config["max_workers"])
        self.stop = threading.Event()
        self.wake = threading.Event()   # 本機狀態改變：立即送心跳
        self.backoff = Backoff()
        self.exit_code = 0
        self.fallbacks = 0
        self.inflight = set()
        self.done = []
        self.lock = threading.Lock()
        self.idle_timeout = IDLE_TIMEOUT
        self.ws_retry_seconds = WS_RETRY_SECONDS
        self.use_websocket = ws_connect is not None and config.get("transport", "auto") != "long_poll"
        self.log = lambda message: print(message, file=sys.stderr, flush=True)
        context = None
        if self.base.startswith("https"):
            context = ssl.create_default_context(cafile=config.get("gateway_ca_file"))
        self.ssl_context = context
        self.opener = urllib.request.build_opener(NoRedirect(), urllib.request.HTTPSHandler(context=context))

    # ---- HTTP ----
    def http(self, method, path, body=None, timeout=30):
        """回傳 (status, headers, data)；網路層錯誤以 Retry 拋出。不記錄標頭與內容。"""
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(self.base + path, data, method=method, headers={
            "Authorization": "Bearer " + self.token, "Content-Type": "application/json"})
        try:
            with self.opener.open(request, timeout=timeout) as response:
                status, headers, raw = response.status, response.headers, response.read(8 * 1024 * 1024)
        except urllib.error.HTTPError as error:
            status, headers, raw = error.code, error.headers, error.read(1024 * 1024)
        except (OSError, ValueError) as error:
            raise Retry(type(error).__name__)
        try:
            return status, headers, (json.loads(raw) if raw else None)
        except ValueError:
            return status, headers, None

    def check(self, status, headers, data, opening=False):
        """把非成功回應對應到客戶端動作（見契約「新增錯誤碼」）。"""
        if 200 <= status < 300:
            return data
        code = error_code(data)
        retry_after = None
        try:
            retry_after = float(headers.get("Retry-After")) if headers.get("Retry-After") else None
        except ValueError:
            pass
        if status == 401:
            raise Fatal("unauthenticated：憑證無效、已撤銷或已到期")
        if code == "session_superseded":
            raise Fatal("session_superseded：已有較新的 session，停止以免互搶")
        if code == "session_expired" or (status == 404 and not opening):
            raise Reopen(code or "not_found")
        if status == 409 and code == "manager_revision_conflict":
            raise Fatal("manager_revision_conflict：請以較新的 revision 重開")
        if opening and status in (400, 404, 409):
            raise Fatal("開 session 失敗：%s %s" % (status, code))
        raise Retry("http %s %s" % (status, code), retry_after if status in (429, 503) else None)

    # ---- session ----
    def heartbeat_body(self):
        snapshot = self.slots.snapshot()
        return {"revision": self.config["revision"], "max_workers": snapshot["max_workers"],
                "busy_workers": snapshot["busy_workers"],
                "free_slots": snapshot["max_workers"] - snapshot["busy_workers"]}

    def open_session(self):
        snapshot = self.heartbeat_body()
        body = {"protocol_version": 1, "client_name": "manager.py", "client_version": "2.0.0",
                "transport_fallbacks": self.fallbacks, "manager_id": self.provider,
                "revision": self.config["revision"], "models": self.config["models"],
                "max_workers": snapshot["max_workers"], "busy_workers": snapshot["busy_workers"]}
        self.fallbacks = 0
        data = self.check(*self.http("POST", "/v1/model-providers/%s/sessions" % self.provider, body), opening=True)
        if not isinstance(data, dict) or not data.get("session_id"):
            raise Retry("invalid session response")
        data.setdefault("heartbeat_interval_seconds", 10)
        data.setdefault("poll_wait_max_seconds", 25)
        self.log("session opened (epoch %s)" % data.get("epoch"))
        return data

    def close_session(self, session):
        try:
            self.http("DELETE", "/v1/model-providers/%s/sessions/%s" % (self.provider, session["session_id"]), timeout=5)
        except Retry:
            pass

    # ---- 狀態與呼叫 ----
    def handle_state(self, session, state):
        self.backoff.reset()
        offers = state.get("offers") if isinstance(state, dict) else None
        for offer in offers if isinstance(offers, list) else []:
            call_id = offer.get("call_id") if isinstance(offer, dict) else None
            if not isinstance(call_id, str) or not call_id:
                continue
            with self.lock:
                if call_id in self.inflight or call_id in self.done:
                    continue  # 重複提供：已在處理或剛處理完
                self.inflight.add(call_id)
            threading.Thread(target=self.handle_call, args=(session["session_id"], call_id), daemon=True).start()

    def handle_call(self, session_id, call_id):
        slot = self.slots.acquire()
        self.wake.set()
        try:
            accepted = self.accept(session_id, call_id)
            if accepted is not None:
                self.respond(session_id, call_id, accepted, slot)
        finally:
            if slot:
                self.slots.release()
            with self.lock:
                self.inflight.discard(call_id)
                self.done.append(call_id)
                del self.done[:-1024]
            self.wake.set()

    def accept(self, session_id, call_id):
        path = "/v1/model-providers/%s/calls/%s/accept" % (self.provider, call_id)
        for attempt in range(4):  # accept 對同一 session 冪等
            try:
                data = self.check(*self.http("POST", path, {"session_id": session_id}))
                if isinstance(data, dict) and isinstance(data.get("params"), dict) and data.get("deadline"):
                    return data
                return None
            except Retry:
                if self.stop.wait(self.backoff.next(None, True) if attempt else 0.2):
                    return None
            except Reopen:
                return None
            except Fatal as error:
                self.fail(error)
                return None
        return None

    def respond(self, session_id, call_id, accepted, slot):
        deadline = accepted["deadline"]
        try:
            timeout = upstream_timeout(deadline, time.time())
            if not slot or timeout is None:
                payload = {"error": {"code": "not_sent"}}  # 名額已滿或來不及：沒有聯絡上游
            else:
                payload = self.call_upstream(accepted["params"], timeout)
        except ValueError:
            payload = {"error": {"code": "unknown"}}
        self.post_result(session_id, call_id, {"session_id": session_id, **payload}, deadline)

    def call_upstream(self, params, timeout):
        config = self.config
        try:
            request = params["request"]
            valid = (params["manager_id"] == self.provider and params["revision"] == config["revision"]
                     and request["model"] in config["models"] and not request.get("stream"))
        except (KeyError, TypeError):
            valid = False
        if not valid:
            return {"error": {"code": "not_sent"}}
        try:
            body = chat_upstream(config, self.upstream_headers, request, timeout)
        except urllib.error.HTTPError:
            return {"error": {"code": "upstream_failed"}}
        except (OSError, RuntimeError, ValueError):
            return {"error": {"code": "unknown"}}  # 逾時、中斷或回覆無法驗證
        return {"result": {"manager_id": self.provider, "revision": config["revision"], "response": body}}

    def post_result(self, session_id, call_id, payload, deadline):
        """同一內容重送直到成功或超過截止時間；Gateway 以冪等鍵吸收重複。"""
        path = "/v1/model-providers/%s/calls/%s/result" % (self.provider, call_id)
        backoff = Backoff()
        while not self.stop.is_set():
            try:
                self.check(*self.http("POST", path, payload))
                return
            except Retry as error:
                if time.time() >= parse_time(deadline):
                    self.log("result for %s not delivered before deadline" % call_id)
                    return
                self.stop.wait(backoff.next(error.retry_after, True))
            except Reopen:
                self.log("result for %s dropped: session no longer valid" % call_id)
                return
            except Fatal as error:
                self.fail(error)
                return

    def holding(self):
        with self.lock:
            return bool(self.inflight)

    def fail(self, error):
        self.log("fatal: %s" % error)
        self.exit_code = 1
        self.stop.set()

    # ---- 傳輸 ----
    def run(self):
        while not self.stop.is_set():
            try:
                session = self.open_session()
                try:
                    self.serve(session)
                finally:
                    self.close_session(session)
            except Fatal as error:
                self.fail(error)
            except Reopen as reason:
                self.log("session invalid (%s)，重開" % reason)
                self.stop.wait(self.backoff.next(None, self.holding()))
            except Retry as error:
                delay = self.backoff.next(error.retry_after, self.holding())
                self.log("連線失敗 (%s)，%.1f 秒後重試" % (error, delay))
                self.stop.wait(delay)
        return self.exit_code

    def serve(self, session):
        use_ws, drops, next_ws = self.use_websocket, [], 0.0
        while not self.stop.is_set():
            if use_ws:
                try:
                    self.run_websocket(session, drops)
                except Retry as error:
                    self.stop.wait(self.backoff.next(error.retry_after, self.holding()))
                now = time.time()
                drops = [t for t in drops if now - t < 300]
                if len(drops) >= 3 or self.ws_unavailable:
                    use_ws, drops, self.ws_unavailable = False, [], False
                    self.fallbacks += 1
                    next_ws = now + self.ws_retry_seconds * (0.9 + 0.2 * random.random())
                    self.log("改用長輪詢")
            else:
                if self.run_poll(session, next_ws):
                    use_ws = True

    ws_unavailable = False

    def interruptible(self, call):
        """在背景執行緒做阻塞的 HTTP 請求；收到停止訊號就放棄等待（回傳 None），否則 SIGTERM 要等長輪詢（最長 25 秒）。"""
        box = {}

        def run():
            try:
                box["value"] = call()
            except BaseException as error:  # 交回呼叫端依原本的分類處理
                box["error"] = error

        thread = threading.Thread(target=run, daemon=True)
        thread.start()
        while thread.is_alive():
            thread.join(0.25)
            if self.stop.is_set():
                return None
        if "error" in box:
            raise box["error"]
        return box["value"]

    def run_poll(self, session, next_ws):
        """長輪詢直到該重試 WebSocket（回傳 True）或停止。"""
        wait = int(max(1, min(25, session["poll_wait_max_seconds"])))
        path = "/v1/model-providers/%s/sessions/%s/poll" % (self.provider, session["session_id"])
        while not self.stop.is_set():
            if self.use_websocket and time.time() >= next_ws:
                return True
            try:
                reply = self.interruptible(lambda: self.http(
                    "POST", path, {**self.heartbeat_body(), "wait_seconds": wait}, timeout=wait + 15))
                if reply is None:
                    break  # 停止中：不必等長輪詢回來
                state = self.check(*reply)
            except Retry as error:
                self.stop.wait(self.backoff.next(error.retry_after, self.holding()))
                continue
            self.wake.clear()
            if isinstance(state, dict):
                self.handle_state(session, state)
        return False

    def run_websocket(self, session, drops):
        url = "%s/v1/model-providers/%s/sessions/%s/stream" % (self.ws_base, self.provider, session["session_id"])
        options = {"additional_headers": {"Authorization": "Bearer " + self.token},
                   "subprotocols": [SUBPROTOCOL], "open_timeout": 10, "max_size": 1 << 20}
        try:
            if url.startswith("wss"):
                try:
                    connection = ws_connect(url, ssl=self.ssl_context, **options)
                except TypeError:
                    connection = ws_connect(url, ssl_context=self.ssl_context, **options)
            else:
                connection = ws_connect(url, **options)
        except Exception as error:  # 升級失敗：依狀態碼處理
            response = getattr(error, "response", None)
            status = getattr(response, "status_code", None) or getattr(error, "status_code", None)
            if status is None:
                if isinstance(error, ws_exc.InvalidHandshake):  # Proxy 回了不合規的回應
                    self.ws_unavailable = True
                    return
                raise Retry(type(error).__name__)
            body = getattr(response, "body", None)
            try:
                data = json.loads(body) if body else None
            except ValueError:
                data = None
            if status == 401 or (status == 409 and error_code(data)):
                self.check(status, {}, data)
            if status in (429, 503):
                raise Retry("upgrade %s" % status)
            self.ws_unavailable = True  # 其他狀態（Proxy 的 400/403/426/502…）立即改用長輪詢
            return
        seq, last_beat, last_recv, got_state = 0, 0.0, time.time(), False
        interval = session["heartbeat_interval_seconds"]
        try:
            while not self.stop.is_set():
                now = time.time()
                if self.wake.is_set() or now - last_beat >= interval:
                    self.wake.clear()
                    seq += 1
                    connection.send(json.dumps({"type": "heartbeat", "seq": seq, **self.heartbeat_body()}))
                    last_beat = now
                try:
                    message = connection.recv(timeout=0.25)
                except TimeoutError:
                    if time.time() - last_recv > self.idle_timeout:
                        raise Retry("idle timeout")
                    continue
                last_recv = time.time()
                try:
                    state = json.loads(message)
                except ValueError:
                    continue
                if isinstance(state, dict) and state.get("type") == "state":
                    got_state = True
                    self.handle_state(session, state)
        except ws_exc.ConnectionClosed as closed:
            code = closed.rcvd.code if getattr(closed, "rcvd", None) else 1006
            if code == 4001:
                raise Fatal("unauthenticated：憑證無效、已撤銷或已到期")
            if code == 4009:
                raise Fatal("session_superseded：已有較新的 session，停止以免互搶")
            if code in (4010, 4011, 4400):
                raise Reopen("close %s" % code)  # 單一程序沒有另一條傳輸，以重開 session 收斂
            if not got_state:
                drops.append(time.time())
            if code == 1013:
                raise Retry("capacity", 5)
        except (OSError, Retry):
            if not got_state:
                drops.append(time.time())
            raise Retry("websocket dropped")
        finally:
            connection.close()


def read_token(config, parser):
    """連出模式的 token 只從環境變數（預設 CORGI_MANAGER_TOKEN）或 token_file 讀取，不印出。"""
    name = config.get("token_env", "CORGI_MANAGER_TOKEN")
    token = os.environ.get(name) if isinstance(name, str) else None
    path = config.get("token_file")
    if not token and path:
        try:
            if os.stat(path).st_mode & 0o077:
                parser.error("token_file must not be accessible by group or others")
            with open(path) as source:
                token = source.read().strip()
        except OSError:
            parser.error("token_file cannot be read")
    return token


def check_outbound(config, parser):
    gateway = urlsplit(str(config.get("gateway_url", "")))
    if not gateway.hostname or gateway.username or gateway.password or gateway.fragment or gateway.query:
        parser.error("gateway_url must be an absolute Gateway URL without credentials, query or fragment")
    if gateway.scheme != "https" and not (gateway.scheme == "http" and gateway.hostname in
                                          {"localhost", "127.0.0.1", "::1"}):
        parser.error("Gateway requires HTTPS or loopback HTTP")
    if config.get("transport", "auto") not in ("auto", "long_poll"):
        parser.error("transport must be auto or long_poll")
    ca = config.get("gateway_ca_file")
    if ca is not None and not (isinstance(ca, str) and os.path.isfile(ca)):
        parser.error("gateway_ca_file must be an existing file")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check-config", action="store_true", help="validate configuration and credentials, then exit")
    parser.add_argument("config")
    args = parser.parse_args()
    with open(args.config) as source:
        config = json.load(source)
    models = config["models"]
    if not (isinstance(models, list) and 0 < len(models) <= 4096 and
            all(isinstance(m, str) and m.strip() for m in models) and len(set(models)) == len(models)):
        parser.error("models must contain distinct approved model IDs")
    for key in ("revision", "max_workers"):
        if type(config[key]) is not int or config[key] < 1:
            parser.error(key + " must be a positive integer")
    outbound = config.get("connection_mode", "inbound")
    if outbound not in ("inbound", "outbound"):
        parser.error("connection_mode must be inbound or outbound")
    outbound = outbound == "outbound"
    token = read_token(config, parser) if outbound else os.environ.get("CORGI_MANAGER_TOKEN")
    if not token or not config["manager_id"].strip():
        parser.error("manager ID and CORGI_MANAGER_TOKEN required")
    endpoint = urlsplit(config["chat_url"])
    if not endpoint.hostname or endpoint.username or endpoint.password or endpoint.fragment:
        parser.error("chat_url must be an absolute upstream URL without credentials or fragment")
    if endpoint.scheme != "https" and not (endpoint.scheme == "http" and endpoint.hostname in
                                           {"localhost", "127.0.0.1", "::1"}):
        parser.error("upstream requires HTTPS or loopback HTTP")
    if outbound:
        check_outbound(config, parser)
    elif type(config["port"]) is not int or not 1 <= config["port"] <= 65535 or not config["listen"]:
        parser.error("listen and TCP port required")
    upstream_token = None
    if config.get("upstream_token_env"):
        upstream_token = os.environ.get(config["upstream_token_env"])
        if not upstream_token:
            parser.error("configured upstream credential is missing")
    if args.check_config:
        print("Configuration valid")
        return
    if outbound:
        headers = {"Content-Type": "application/json"}
        if upstream_token:
            headers["Authorization"] = "Bearer " + upstream_token
        client = OutboundClient(config, token, headers)
        for name in (signal.SIGINT, signal.SIGTERM):
            signal.signal(name, lambda *_: client.stop.set())
        sys.exit(client.run())
    server = ThreadingHTTPServer((config["listen"], config["port"]), Manager)
    server.config = config
    server.authorization = ("Bearer " + token).encode()
    server.slots = WorkerPool(config["max_workers"])
    server.upstream_headers = {"Content-Type": "application/json"}
    if upstream_token:
        server.upstream_headers["Authorization"] = "Bearer " + upstream_token
    server.serve_forever()


if __name__ == "__main__":
    main()
