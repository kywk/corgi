"""Local classroom BFF. Run with Python 3.10+."""
import hashlib
import hmac
import json
import os
import mimetypes
import re
import secrets
import ssl
import tempfile
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

BASE = Path(__file__).resolve().parent
STATE = Path(os.environ.get("STEM_STATE_DIR", Path.home() / ".local/share/corgi-stem-demo"))
KEY = (STATE / "project.key").read_text().strip()
GATEWAY = os.environ["GATEWAY_URL"].rstrip("/")
AGENT_ID = os.environ.get("STEM_AGENT_ID", "stem-demo-tutor")
TLS = ssl.create_default_context(cafile=os.environ.get("GATEWAY_CA_FILE"))
PORT = int(os.environ.get("PORT", "8787"))
ORIGIN = os.environ.get("STEM_ORIGIN", f"http://127.0.0.1:{PORT}")
COOKIE_PATH = os.environ.get("STEM_COOKIE_PATH", "/")
SECRET = (STATE / "cookie.key").read_bytes() if (STATE / "cookie.key").exists() else secrets.token_bytes(32)
RESULT_TOKEN = (STATE / "result.key").read_text().strip() if (STATE / "result.key").exists() else None


class Classroom(BaseHTTPRequestHandler):
    def reply(self, status, body, mime="application/json; charset=utf-8"):
        data = body if isinstance(body, bytes) else json.dumps(body, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", mime)
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        if getattr(self, "new_cookie", None):
            self.send_header("Set-Cookie", f"classroom={self.new_cookie}; Path={COOKIE_PATH}; HttpOnly; SameSite=Strict{'; Secure' if ORIGIN.startswith('https://') else ''}")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def user(self):
        jar = SimpleCookie()
        jar.load(self.headers.get("Cookie", ""))
        token = jar["classroom"].value if "classroom" in jar else ""
        uid, _, sig = token.partition(".")
        def sign(value):
            return hmac.new(SECRET, value.encode(), hashlib.sha256).hexdigest()
        if not re.fullmatch("[a-f0-9]{32}", uid) or not hmac.compare_digest(sign(uid), sig):
            uid = secrets.token_hex(16)
            self.new_cookie = uid + "." + sign(uid)
        return uid

    def gateway(self, user_id, path, body=None):
        req = Request(GATEWAY + "/v1" + path, data=None if body is None else json.dumps(body).encode(),
                      headers={"Authorization": "Bearer " + KEY, "X-Gateway-User-ID": user_id,
                               "Content-Type": "application/json"})
        with urlopen(req, context=TLS, timeout=8) as resp:
            return json.load(resp)

    def do_GET(self):
        static = {"/": ("index.html", "text/html; charset=utf-8"), "/classroom.js": ("classroom.js", "text/javascript")}
        if self.path == "/render-answer.js" or re.fullmatch(r"/vendor/(?:[a-z-]+\.min\.(?:js|css)|fonts/KaTeX_[A-Za-z0-9_-]+\.(?:woff2?|ttf))", self.path):
            asset = BASE / self.path[1:]
            if asset.is_file():
                return self.reply(200, asset.read_bytes(), mimetypes.guess_type(asset.name)[0] or "application/octet-stream")
        if self.path in static:
            name, mime = static[self.path]
            self.user()
            return self.reply(200, (BASE / name).read_bytes(), mime)
        if not re.fullmatch(r"/api/tasks/[A-Za-z0-9_-]+", self.path):
            return self.reply(404, {})
        try:
            task = self.gateway(self.user(), self.path[4:])["task"]
            out = {"status": task["status"]}
            if out["status"] == "succeeded":
                ref = re.fullmatch(r"stem-results/(attempt-[A-Za-z0-9_-]+\.json)", task.get("result_ref", ""))
                if not ref:
                    raise ValueError()
                out["answer"] = json.loads((STATE / "results" / ref[1]).read_bytes())["answer"]
            self.reply(200, out)
        except HTTPError as exc:
            self.reply(exc.code, {"error": "無法讀取這筆任務"})
        except (OSError, ValueError, KeyError):
            self.reply(502, {"error": "無法讀取課堂結果"})

    def do_POST(self):
        result = re.fullmatch(r"/worker-results/(attempt-[A-Za-z0-9_-]+)", self.path)
        external = self.path == "/worker-results"
        if result or external:
            if not RESULT_TOKEN or not hmac.compare_digest(self.headers.get("Authorization", ""), "Bearer " + RESULT_TOKEN):
                return self.reply(403, {})
            try:
                size = int(self.headers.get("Content-Length", 0))
                if not 0 < size <= 1024 * 1024:
                    raise ValueError()
                body = self.rfile.read(size)
                value = json.loads(body)
                if external:
                    attempt = value.get("attempt_id")
                    if (value.get("project_id") != "stem-demo" or value.get("workspace_id") != "classroom"
                            or not isinstance(attempt, str) or not re.fullmatch(r"attempt-[A-Za-z0-9_-]+", attempt)):
                        return self.reply(400, {})
                    value = {"answer": value.get("output")}
                    body = json.dumps(value, ensure_ascii=False).encode()
                else:
                    attempt = result[1]
                if not isinstance(value.get("answer"), str):
                    raise ValueError()
            except (ValueError, AttributeError):
                return self.reply(400, {})
            dest = STATE / "results" / (attempt + ".json")
            with tempfile.NamedTemporaryFile(dir=dest.parent) as tmp:
                tmp.write(body)
                tmp.flush()
                try:
                    os.link(tmp.name, dest)
                except FileExistsError:
                    if dest.read_bytes() != body:
                        return self.reply(409, {})
            return self.reply(200, {"result_ref": "stem-results/" + dest.name} if external else {})
        if self.path != "/api/tasks":
            return self.reply(404, {})
        if self.headers.get("Origin") != ORIGIN or self.headers.get_content_type() != "application/json":
            return self.reply(403, {})
        try:
            size = int(self.headers.get("Content-Length", 0))
            if not 0 < size <= 4096:
                raise ValueError()
            data = json.loads(self.rfile.read(size))
            q, key = data["question"], data["request_id"]
            if not isinstance(q, str) or not 0 < len(q.strip()) <= 300 or not re.fullmatch(r"[a-f0-9-]{36}", key):
                raise ValueError()
        except (ValueError, KeyError, TypeError):
            return self.reply(400, {"error": "請輸入 1 到 300 字的題目"})
        try:
            user_id = self.user()
            target = {"type": "agent", "id": AGENT_ID}
            discovery = self.gateway(user_id, "/targets")
            if target not in discovery["targets"]:
                return self.reply(404, {"error": "目前沒有可使用的教室 Agent"})
            task = self.gateway(user_id, "/tasks", {"target": target, "input": {"question": q.strip()},
                                                    "idempotency_key": key})
            self.reply(202, {"task_id": task["task_id"]})
        except (OSError, ValueError, KeyError):
            self.reply(502, {"error": "送件未確認，請稍後再試"})


if __name__ == "__main__":
    print(f"http://127.0.0.1:{PORT}", flush=True)
    ThreadingHTTPServer((os.environ.get("STEM_BIND", "127.0.0.1"), PORT), Classroom).serve_forever()
