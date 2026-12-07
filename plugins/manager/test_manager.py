import os
import unittest
from types import SimpleNamespace
from unittest.mock import patch
from io import BytesIO

from manager import Manager, WorkerPool


class ManagerTest(unittest.TestCase):
    def setUp(self):
        self.manager = object.__new__(Manager)
        self.manager.server = SimpleNamespace(
            config=dict(manager_id="a", revision=2, models=["approved", "another"], chat_url="https://example.test/chat"),
            slots=WorkerPool(1), upstream_headers={})
        self.params = dict(manager_id="a", revision=2, request={"model": "approved"})

    def test_catalog_and_boundaries(self):
        self.assertEqual(self.manager.dispatch("corgi/models/list", self.params)["models"], ["approved", "another"])
        for change in ({"manager_id": "b"}, {"revision": 1}, {"request": {"model": "other"}}):
            with self.assertRaises(ValueError):
                self.manager.dispatch("corgi/models/chat", {**self.params, **change})

    def test_capacity_and_release(self):
        self.manager.server.slots.acquire()
        catalog = self.manager.dispatch("corgi/models/list", self.params)
        self.assertEqual((catalog["max_workers"], catalog["busy_workers"]), (1, 1))
        with self.assertRaises(RuntimeError):
            self.manager.dispatch("corgi/models/chat", self.params)
        self.manager.server.slots.release()
        with patch("manager.urllib.request.build_opener") as opener:
            opener.return_value.open.side_effect = [OSError(), BytesIO(b'{"choices":[],"usage":{}}')]
            with self.assertRaises(OSError):
                self.manager.dispatch("corgi/models/chat", self.params)
            result = self.manager.dispatch("corgi/models/chat", self.params)
            self.assertIn("usage", result["response"])


# ---------- 連出模式（fixture 驅動的本機假 Gateway） ----------
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import manager
from manager import Backoff, Fatal, OutboundClient, parse_time, upstream_timeout

FIXTURES = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "contracts", "fixtures", "node-sessions")
TOKEN = "test-token-not-secret"
DEADLINE_FAR = "2099-01-01T00:00:00Z"


def fixture(name):
    with open(os.path.join(FIXTURES, name)) as source:
        return json.load(source)


class FakeGateway:
    """依 provider-calls.json／session-open.json 的形狀回應；記錄請求供斷言。"""

    def __init__(self, calls, states=None, result_failures=0, open_status=None, poll_status=None, poll_delay=0.02):
        self.calls = calls          # call_id -> params
        self.states = list(states or [])   # 依序由 poll／WebSocket 回傳的 offers 清單
        self.result_failures = result_failures
        self.open_status = open_status      # [(status, code)]，依序回應開 session
        self.poll_status = poll_status
        self.poll_delay = poll_delay
        self.opens, self.accepts, self.results, self.auth_ok = [], [], {}, True
        self.result_posts = 0
        self.lock = threading.Lock()
        self.done = threading.Event()
        gateway = self
        sessions = fixture("session-open.json")["provider_open"]["response"]

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, *_):
                pass

            def reply(self, status, body=None, headers=()):
                data = b"" if body is None else json.dumps(body).encode()
                self.send_response(status)
                self.send_header("Connection", "close")
                for key, value in headers:
                    self.send_header(key, value)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def do_DELETE(self):
                self.reply(204)

            def do_GET(self):  # WebSocket 升級：假 Proxy 回 403
                self.reply(403, {"error": {"code": "forbidden"}})

            def do_POST(self):
                if self.headers.get("Authorization") != "Bearer " + TOKEN:
                    gateway.auth_ok = False
                    return self.reply(401, {"error": {"code": "unauthenticated"}})
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])) or b"{}")
                path = self.path
                if path.endswith("/sessions"):
                    with gateway.lock:
                        gateway.opens.append(body)
                        scripted = gateway.open_status.pop(0) if gateway.open_status else None
                    if scripted:
                        return self.reply(scripted[0], {"error": {"code": scripted[1]}})
                    return self.reply(200, sessions)
                if path.endswith("/poll"):
                    if gateway.poll_status:
                        status, code = gateway.poll_status.pop(0)
                        return self.reply(status, {"error": {"code": code}})
                    time.sleep(gateway.poll_delay)
                    return self.reply(200, gateway.next_state(body))
                if path.endswith("/accept"):
                    call_id = path.split("/")[-2]
                    with gateway.lock:
                        gateway.accepts.append(call_id)
                    return self.reply(200, {"call_id": call_id, "method": "corgi/models/chat",
                                            "params": gateway.calls[call_id][0], "deadline": gateway.calls[call_id][1]})
                if path.endswith("/result"):
                    call_id = path.split("/")[-2]
                    with gateway.lock:
                        gateway.result_posts += 1
                        if gateway.result_posts <= gateway.result_failures:
                            return self.reply(503, {"error": {"code": "unavailable"}}, [("Retry-After", "0")])
                        gateway.results.setdefault(call_id, []).append(body)
                    return self.reply(200, {"call_id": call_id, "status": "ok"})
                self.reply(404)

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = "http://127.0.0.1:%d" % self.server.server_address[1]
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def next_state(self, request=None):
        with self.lock:
            offers = self.states.pop(0) if self.states else []
        return {"available_until": DEADLINE_FAR, "offers": [{"call_id": c, "deadline": DEADLINE_FAR} for c in offers],
                "session": {"session_id": "msess-2", "epoch": 7, "transport": "long_poll", "wake_reason": "call"}}

    def close(self):
        self.server.shutdown()
        self.server.server_close()


class FakeUpstream:
    """上游 Chat Completions；mode: ok / http500 / hang。barrier 用來證明並行。"""

    def __init__(self, mode="ok", barrier=None):
        self.mode, self.barrier, self.hits = mode, barrier, 0
        upstream = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                self.rfile.read(int(self.headers["Content-Length"]))
                upstream.hits += 1
                if upstream.barrier:
                    upstream.barrier.wait(5)
                if upstream.mode == "hang":
                    time.sleep(3)
                status, body = (500, b"{}") if upstream.mode == "http500" else (
                    200, b'{"choices":[],"usage":{"total_tokens":1}}')
                try:
                    self.send_response(status)
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                except OSError:
                    pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = "http://127.0.0.1:%d/v1/chat/completions" % self.server.server_address[1]
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def close(self):
        self.server.shutdown()
        self.server.server_close()


def params(model="approved", **extra):
    return {"manager_id": "boreal", "revision": 2, "request": {"model": model, "messages": [], "stream": False}, **extra}


class OutboundTest(unittest.TestCase):
    def start(self, gateway, upstream, max_workers=2, transport="long_poll", ws_base=None):
        config = dict(connection_mode="outbound", gateway_url=gateway.url, manager_id="boreal", revision=2,
                      models=["approved"], max_workers=max_workers, chat_url=upstream.url, transport=transport)
        self.client = OutboundClient(config, TOKEN, {"Content-Type": "application/json"})
        self.client.log = self.logs.append
        self.client.backoff = Backoff(lambda: 0)
        if ws_base:
            self.client.ws_base = ws_base
        self.addCleanup(gateway.close)
        self.addCleanup(upstream.close)
        self.addCleanup(self.client.stop.set)
        self.exit = []
        self.thread = threading.Thread(target=lambda: self.exit.append(self.client.run()), daemon=True)
        self.thread.start()
        return self.client

    def setUp(self):
        self.logs = []

    def wait_for(self, condition, timeout=8):
        end = time.time() + timeout
        while time.time() < end:
            if condition():
                return True
            time.sleep(0.02)
        return False

    def finish(self):
        self.client.stop.set()
        self.thread.join(5)

    def test_open_accept_result_and_secrets(self):
        gateway = FakeGateway({"call-1": (params(), DEADLINE_FAR)}, states=[["call-1"]])
        self.start(gateway, FakeUpstream())
        self.assertTrue(self.wait_for(lambda: "call-1" in gateway.results))
        self.finish()
        opened = gateway.opens[0]
        self.assertEqual({k: opened[k] for k in ("protocol_version", "manager_id", "revision", "max_workers", "busy_workers")},
                         {"protocol_version": 1, "manager_id": "boreal", "revision": 2, "max_workers": 2, "busy_workers": 0})
        self.assertEqual(opened["models"], ["approved"])
        result = gateway.results["call-1"][0]
        self.assertEqual(set(result), {"session_id", "result"})
        self.assertEqual((result["session_id"], result["result"]["manager_id"], result["result"]["revision"]),
                         ("msess-2", "boreal", 2))
        self.assertTrue(gateway.auth_ok)
        self.assertNotIn(TOKEN, "\n".join(self.logs))

    def test_result_resend_is_idempotent_with_same_content(self):
        gateway = FakeGateway({"call-1": (params(), DEADLINE_FAR)}, states=[["call-1"]], result_failures=2)
        self.start(gateway, FakeUpstream())
        self.assertTrue(self.wait_for(lambda: "call-1" in gateway.results))
        self.finish()
        self.assertEqual(gateway.result_posts, 3)
        self.assertEqual(len(gateway.results["call-1"]), 1)

    def test_parallel_by_slots_and_not_sent_when_full(self):
        barrier = threading.Barrier(2)
        gateway = FakeGateway({c: (params(), DEADLINE_FAR) for c in ("c1", "c2", "c3")}, states=[["c1", "c2", "c3"]])
        upstream = FakeUpstream(barrier=barrier)
        self.start(gateway, upstream, max_workers=2)
        self.assertTrue(self.wait_for(lambda: len(gateway.results) == 3))
        self.finish()
        self.assertEqual(upstream.hits, 2)  # 兩筆同時進入上游（barrier 才會放行）
        kinds = sorted("result" if "result" in r[0] else r[0]["error"]["code"] for r in gateway.results.values())
        self.assertEqual(kinds, ["not_sent", "result", "result"])

    def test_duplicate_offer_accepted_once(self):
        gateway = FakeGateway({"call-1": (params(), DEADLINE_FAR)}, states=[["call-1"], ["call-1"], ["call-1"]])
        self.start(gateway, FakeUpstream(mode="hang"))
        self.assertTrue(self.wait_for(lambda: not gateway.states))
        time.sleep(0.2)
        self.assertEqual(gateway.accepts, ["call-1"])
        self.finish()

    def error_code_for(self, upstream, call_params, deadline=DEADLINE_FAR):
        gateway = FakeGateway({"call-1": (call_params, deadline)}, states=[["call-1"]])
        self.start(gateway, upstream)
        self.assertTrue(self.wait_for(lambda: "call-1" in gateway.results))
        self.finish()
        body = gateway.results["call-1"][0]
        return body.get("error", {}).get("code", "result")

    def test_upstream_error_mapping(self):
        upstream = FakeUpstream(mode="http500")
        self.assertEqual(self.error_code_for(upstream, params()), "upstream_failed")

    def test_not_sent_never_contacts_upstream(self):
        for case, call_params, deadline in (("model", params("other"), DEADLINE_FAR),
                                            ("revision", {**params(), "revision": 1}, DEADLINE_FAR),
                                            ("stream", {**params(), "request": {"model": "approved", "stream": True}}, DEADLINE_FAR),
                                            ("deadline", params(), time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 3)))):
            with self.subTest(case):
                self.logs = []
                upstream = FakeUpstream()
                self.assertEqual(self.error_code_for(upstream, call_params, deadline), "not_sent")
                self.assertEqual(upstream.hits, 0)

    def test_upstream_timeout_is_unknown(self):
        deadline = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 7.5))  # 上游逾時約 2 秒
        self.assertEqual(self.error_code_for(FakeUpstream(mode="hang"), params(), deadline), "unknown")

    def test_fatal_and_reopen(self):
        for status, code in ((401, "unauthenticated"), (409, "manager_revision_conflict")):
            with self.subTest(code):
                gateway = FakeGateway({}, open_status=[(status, code)])
                self.start(gateway, FakeUpstream())
                self.thread.join(5)
                self.assertEqual(self.exit, [1])
        gateway = FakeGateway({}, poll_status=[(409, "session_superseded")])
        self.start(gateway, FakeUpstream())
        self.thread.join(5)
        self.assertEqual((self.exit, len(gateway.opens)), ([1], 1))  # 被取代：不重開
        gateway = FakeGateway({}, poll_status=[(409, "session_expired")])
        self.start(gateway, FakeUpstream())
        self.assertTrue(self.wait_for(lambda: len(gateway.opens) >= 2))  # 過期：重開
        self.finish()
        self.assertEqual(self.exit, [0])

    def test_stop_interrupts_a_pending_long_poll(self):
        gateway = FakeGateway({}, poll_delay=30)  # 假 Gateway 掛住長輪詢 30 秒
        self.start(gateway, FakeUpstream())
        self.assertTrue(self.wait_for(lambda: len(gateway.opens) >= 1))
        time.sleep(0.5)
        began = time.time()
        self.client.stop.set()
        self.thread.join(5)
        self.assertFalse(self.thread.is_alive())
        self.assertLess(time.time() - began, 3)
        self.assertEqual(self.exit, [0])

    def test_open_retries_with_retry_after(self):
        gateway = FakeGateway({}, open_status=[(503, "overloaded")])
        self.start(gateway, FakeUpstream())
        self.assertTrue(self.wait_for(lambda: len(gateway.opens) >= 2))
        self.finish()

    def test_websocket_upgrade_rejected_uses_long_poll(self):
        if manager.ws_connect is None:
            self.skipTest("websockets 未安裝")
        gateway = FakeGateway({"call-1": (params(), DEADLINE_FAR)}, states=[["call-1"]])
        self.start(gateway, FakeUpstream(), transport="auto")  # 假 Gateway 的 /stream 回 403
        self.assertTrue(self.wait_for(lambda: "call-1" in gateway.results))
        self.finish()


    def websocket_server(self, handler):
        from websockets.sync.server import serve
        server = serve(handler, "127.0.0.1", 0, subprotocols=["corgi.session.v1"])
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        return "ws://127.0.0.1:%d" % server.socket.getsockname()[1]

    def test_websocket_heartbeat_offer_and_result(self):
        if manager.ws_connect is None:
            self.skipTest("websockets 未安裝")
        gateway = FakeGateway({"call-1": (params(), DEADLINE_FAR)})
        seen = []

        def handler(connection):
            self.assertEqual(connection.subprotocol, "corgi.session.v1")
            first = True
            for raw in connection:
                beat = json.loads(raw)
                seen.append(beat)
                offers = [{"call_id": "call-1", "deadline": DEADLINE_FAR}] if first else []
                first = False
                connection.send(json.dumps({"type": "state", "ack": beat["seq"], "available_until": DEADLINE_FAR,
                                            "offers": offers, "session": {"wake_reason": "call"}}))

        self.start(gateway, FakeUpstream(), transport="auto", ws_base=self.websocket_server(handler))
        self.assertTrue(self.wait_for(lambda: "call-1" in gateway.results))
        self.assertTrue(self.wait_for(lambda: len(seen) >= 3))  # 名額改變時立即再送心跳
        self.finish()
        self.assertEqual(seen[0]["type"], "heartbeat")
        self.assertEqual([seen[0]["seq"], seen[1]["seq"]], [1, 2])
        self.assertEqual({k: seen[0][k] for k in ("revision", "max_workers", "busy_workers", "free_slots")},
                         {"revision": 2, "max_workers": 2, "busy_workers": 0, "free_slots": 2})
        self.assertEqual(gateway.auth_ok, True)

    def test_websocket_close_codes(self):
        if manager.ws_connect is None:
            self.skipTest("websockets 未安裝")
        for code, expect_exit in ((4009, 1), (4001, 1)):
            with self.subTest(code=code):
                gateway = FakeGateway({})
                self.start(gateway, FakeUpstream(), transport="auto",
                           ws_base=self.websocket_server(lambda c, code=code: c.close(code, "x")))
                self.thread.join(5)
                self.assertEqual((self.exit, len(gateway.opens)), ([expect_exit], 1))
        gateway = FakeGateway({})  # 4010：重開 session
        self.start(gateway, FakeUpstream(), transport="auto",
                   ws_base=self.websocket_server(lambda c: c.close(4010, "x")))
        self.assertTrue(self.wait_for(lambda: len(gateway.opens) >= 2))
        self.finish()

    def test_three_drops_without_state_fall_back_to_long_poll(self):
        if manager.ws_connect is None:
            self.skipTest("websockets 未安裝")
        gateway = FakeGateway({"call-1": (params(), DEADLINE_FAR)}, states=[["call-1"]])
        self.start(gateway, FakeUpstream(), transport="auto",
                   ws_base=self.websocket_server(lambda c: c.close(1011, "x")))
        self.assertTrue(self.wait_for(lambda: "call-1" in gateway.results))
        self.finish()


class OutboundUnitTest(unittest.TestCase):
    def test_backoff_full_jitter_and_retry_after(self):
        values = iter([1.0] * 8)
        backoff = Backoff(lambda: next(values))
        self.assertEqual([backoff.next() for _ in range(7)], [1, 2, 4, 8, 16, 30, 30])
        self.assertEqual(backoff.next(retry_after=5), 5)
        backoff.reset()
        self.assertEqual(Backoff(lambda: 0.5).next(), 0.5)
        self.assertEqual(Backoff(lambda: 0).next(), 0)

    def test_backoff_caps_at_two_seconds_while_holding_calls(self):
        backoff = Backoff(lambda: 1.0)
        self.assertEqual([backoff.next(holding=True) for _ in range(4)], [1.0, 2.0, 2.0, 2.0])
        self.assertEqual(backoff.next(7, holding=True), 2.0)
        self.assertEqual(backoff.next(1.5, holding=True), 1.5)
        idle = Backoff(lambda: 1.0)
        self.assertEqual([idle.next() for _ in range(7)], [1.0, 2.0, 4.0, 8.0, 16.0, 30.0, 30.0])
        self.assertEqual(idle.next(7), 7.0)

    def test_upstream_timeout_from_deadline(self):
        timing = fixture("provider-calls.json")["timing"]
        self.assertEqual(upstream_timeout(timing["deadline"], parse_time(timing["accepted_at"])),
                         timing["upstream_timeout_seconds_at_accept"])
        self.assertIsNone(upstream_timeout(timing["deadline"], parse_time(timing["deadline"]) - 5.5))

    def test_default_transport_without_websockets(self):
        config = dict(gateway_url="https://gw.example", manager_id="a", revision=1, models=["m"], max_workers=1)
        with patch.object(manager, "ws_connect", None):
            self.assertFalse(OutboundClient(config, TOKEN, {}).use_websocket)

    def test_token_not_in_repr_or_config_check(self):
        import subprocess, sys, tempfile
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "m.json")
            with open(path, "w") as target:
                json.dump(dict(connection_mode="outbound", gateway_url="https://gw.example", manager_id="a", revision=1,
                               models=["m"], max_workers=1, chat_url="https://up.example/v1/chat/completions"), target)
            script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "manager.py")
            env = {**os.environ, "CORGI_MANAGER_TOKEN": TOKEN}
            done = subprocess.run([sys.executable, script, "--check-config", path], env=env, capture_output=True, text=True)
            self.assertEqual((done.returncode, done.stdout.strip()), (0, "Configuration valid"))
            self.assertNotIn(TOKEN, done.stdout + done.stderr)
            env.pop("CORGI_MANAGER_TOKEN")
            done = subprocess.run([sys.executable, script, "--check-config", path], env=env, capture_output=True, text=True)
            self.assertNotEqual(done.returncode, 0)
