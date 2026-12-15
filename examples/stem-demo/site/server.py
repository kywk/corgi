"""Local classroom BFF. Run with Python 3.10+."""
import hashlib
import hmac
import json
import os
import mimetypes
import re
import secrets
import ssl
from contextlib import closing
from http.client import HTTPConnection, HTTPSConnection, HTTPException
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Lock
from time import monotonic
from urllib.parse import quote, urlsplit

BASE = Path(__file__).resolve().parent
STATE = Path(os.environ.get("STEM_STATE_DIR", Path.home() / ".local/share/corgi-stem-demo"))
KEY = (STATE / "project.key").read_text().strip()
BASE_URL = os.environ["STEM_A2A_URL"].rstrip("/")
URL = urlsplit(BASE_URL)
MODE = os.environ.get("STEM_MODE", "immediate")
if (URL.scheme not in ("http", "https") or not URL.hostname or URL.username is not None
        or URL.query or URL.fragment
        or not re.search(r"/v1/projects/[a-z0-9][a-z0-9_-]{2,62}/agents/[a-z0-9][a-z0-9_-]*/http$", URL.path)
        or MODE not in ("wait", "immediate", "stream") or not KEY):
    raise ValueError("Check STEM_A2A_URL, STEM_MODE and project.key")
TLS = ssl.create_default_context(cafile=os.environ.get("GATEWAY_CA_FILE"))
PORT = int(os.environ.get("PORT", "8787"))
ORIGIN = os.environ.get("STEM_ORIGIN", f"http://127.0.0.1:{PORT}")
COOKIE_PATH = os.environ.get("STEM_COOKIE_PATH", "/")
SECRET = (STATE / "cookie.key").read_bytes() if (STATE / "cookie.key").exists() else secrets.token_bytes(32)

MEDIA = "application/a2a+json"
STATES = {"TASK_STATE_" + name.upper(): name for name in
          ("submitted", "working", "completed", "failed", "rejected", "canceled", "input_required", "auth_required")}
# One fixed classroom and publication per process. Never accept Gateway IDs from the browser.
lessons = {}
lock = Lock()


def events(response):
    lines = []
    for raw in response:
        line = raw.decode().rstrip("\r\n")
        if line.startswith("data:"):
            lines.append(line[5:].lstrip(" "))
        elif not line and lines:
            yield json.loads("\n".join(lines))
            lines.clear()


def gateway(path, body=None, stream=False):
    headers = {"Authorization": "Bearer " + KEY, "A2A-Version": "1.0",
               "Content-Type": MEDIA, "Accept": "text/event-stream" if stream else MEDIA}
    conn = (HTTPSConnection(URL.netloc, timeout=60, context=TLS) if URL.scheme == "https"
            else HTTPConnection(URL.netloc, timeout=60))
    with closing(conn):
        conn.request("POST" if body is not None else "GET", URL.path + path,
                     None if body is None else json.dumps(body).encode(), headers)
        with conn.getresponse() as response:
            if response.status != 200:
                raise OSError("A2A request failed")
            if not stream:
                return json.load(response)
            if response.headers.get_content_type() != "text/event-stream":
                raise ValueError()
            # Only a fresh, complete snapshot can release an answer.
            task = None
            try:
                for event in events(response):
                    if "task" in event:
                        task = event["task"]
                        status = task["status"]
                    elif "statusUpdate" in event:
                        status = event["statusUpdate"]["status"]
                    else:
                        continue
                    if STATES[status["state"]] not in ("submitted", "working"):
                        break
            except (OSError, HTTPException):
                if task is None:
                    raise
            if task is None:
                raise ValueError()
    return snapshot(identity(task))


def identity(task):
    pair = task["id"], task["contextId"]
    if not all(isinstance(value, str) and value and value not in (".", "..") for value in pair):
        raise ValueError()
    return pair


def snapshot(pair, cancel=False):
    path = "/tasks/" + quote(pair[0], safe="")
    task = gateway(path + ":cancel", {}) if cancel else gateway(path)
    if identity(task) != pair:
        raise ValueError()
    return task


def product(task):
    status = STATES[task["status"]["state"]]
    out = {"status": status}
    if status == "completed":
        artifact, = task["artifacts"]
        part, = artifact["parts"]
        answer = part["data"]["answer"] if "data" in part else part["text"]
        if not isinstance(answer, str) or not answer.strip() or len(answer.encode()) > 32768:
            raise ValueError()
        out["answer"] = answer
    return out


UPSTREAM_ERRORS = (OSError, HTTPException, ValueError, TypeError, KeyError, AttributeError)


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
        self.lesson()

    def do_POST(self):
        if self.headers.get("Origin") != ORIGIN or self.headers.get_content_type() != "application/json":
            return self.reply(403, {})
        self.lesson()

    def lesson(self):
        match = re.fullmatch(r"/api/lessons(?:/([a-f0-9]{32})(?:/(cancel|reply))?)?", self.path)
        if not match:
            return self.reply(404, {})
        ticket, action = match.groups()
        if (self.command == "GET") != bool(ticket and not action):
            return self.reply(405, {})
        owner = self.user()
        with lock:
            now = monotonic()
            while lessons and next(iter(lessons.values()))[0] <= now:
                lessons.pop(next(iter(lessons)))
            entry = lessons.get(ticket)
        if ticket and (not entry or entry[1] != owner):
            return self.reply(404, {})
        pair = entry[2] if entry else None
        if ticket and action != "reply":
            try:
                return self.reply(200, product(snapshot(pair, action == "cancel")))
            except UPSTREAM_ERRORS:
                return self.reply(502, {"error": "無法確認課堂結果"})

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

        # Scope retries to the signed visitor and operation, even with a shared service key.
        op = f"{BASE_URL}/{owner}/{ticket or 'new'}/{key}".encode()
        message_id = hmac.new(SECRET, op, hashlib.sha256).hexdigest()
        message = {"messageId": message_id, "role": "ROLE_USER", "parts": [{"data": {"question": q.strip()}}]}
        if pair:
            message.update(taskId=pair[0], contextId=pair[1])
        body = {"message": message}
        if MODE == "immediate":
            body["configuration"] = {"returnImmediately": True}
        try:
            task = (gateway("/message:stream", body, stream=True) if MODE == "stream"
                    else gateway("/message:send", body)["task"])
            actual = identity(task)
            if pair and actual != pair:
                raise ValueError()
            out = product(task)
        except UPSTREAM_ERRORS:
            return self.reply(502, {"error": "送件未確認，請稍後再試"})
        if not ticket:
            ticket = secrets.token_hex(16)
            with lock:
                lessons[ticket] = (monotonic() + 3600, owner, actual)
        self.reply(200, dict(out, lesson=ticket))


if __name__ == "__main__":
    print(f"http://127.0.0.1:{PORT}", flush=True)
    ThreadingHTTPServer((os.environ.get("STEM_BIND", "127.0.0.1"), PORT), Classroom).serve_forever()
