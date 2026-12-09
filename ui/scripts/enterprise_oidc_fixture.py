"""Local synthetic OIDC issuer and lifecycle for the enterprise browser acceptance test."""

import base64
import hashlib
import json
import os
import secrets
import socket
import subprocess
import tempfile
import threading
import time
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.error import URLError
from urllib.parse import parse_qs, urlencode, urlsplit
from urllib.request import urlopen


CLIENT = "corgi-ea8"
ACCOUNTS = {
    "platform": "平台管理者",
    "reviewer": "審查管理者",
    "project": "Project 管理者",
    "operator": "值班人員",
    "auditor": "稽核人員",
}


def base64url(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()


def signed_token(key, claims):
    header = {"alg": "RS256", "kid": "ea8-test", "typ": "JWT"}
    payload = ".".join(base64url(json.dumps(part).encode()) for part in (header, claims))
    signature = subprocess.run(
        ["openssl", "dgst", "-sha256", "-sign", str(key)],
        input=payload.encode(), capture_output=True, check=True,
    ).stdout
    return payload + "." + base64url(signature)


def issuer_handler(key, modulus, issuer, callback, client_secret):
    authorizations = {}
    codes = {}
    basic = "Basic " + base64.b64encode(f"{CLIENT}:{client_secret}".encode()).decode()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def send(self, status, content, content_type):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(content.encode())

        def body(self):
            return {key: values[0] for key, values in
                    parse_qs(self.rfile.read(int(self.headers["Content-Length"])).decode()).items()}

        def redirect(self, url):
            self.send_response(303)
            self.send_header("Location", url)
            self.send_header("Cache-Control", "no-store")
            self.end_headers()

        def do_GET(self):
            parts = urlsplit(self.path)
            if parts.path == "/.well-known/openid-configuration":
                data = {
                    "issuer": issuer, "authorization_endpoint": issuer + "/authorize",
                    "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
                    "response_types_supported": ["code"], "subject_types_supported": ["public"],
                    "id_token_signing_alg_values_supported": ["RS256"],
                    "token_endpoint_auth_methods_supported": ["client_secret_basic"],
                }
                self.send(200, json.dumps(data), "application/json")
            elif parts.path == "/keys":
                self.send(200, json.dumps({"keys": [{
                    "kty": "RSA", "kid": "ea8-test", "use": "sig", "alg": "RS256", "n": modulus, "e": "AQAB",
                }]}), "application/json")
            elif parts.path == "/authorize":
                query = {key: values[0] for key, values in parse_qs(parts.query).items()}
                if (query.get("client_id") != CLIENT or query.get("redirect_uri") != callback
                        or query.get("code_challenge_method") != "S256"
                        or not all(query.get(key) for key in ("nonce", "state", "code_challenge"))):
                    self.send_error(400)
                    return
                handle = secrets.token_urlsafe(18)
                authorizations[handle] = query
                buttons = "".join(f'<p><button name="role" value="{role}">{label}</button></p>'
                                  for role, label in ACCOUNTS.items())
                self.send(200, '<!doctype html><html lang="zh-Hant"><meta charset="utf-8">'
                          '<title>EA8 合成身分</title><h1>選擇 EA8 合成身分</h1>'
                          f'<form method="post" action="/authorize"><input type="hidden" name="flow" value="{handle}">'
                          f'{buttons}</form></html>', "text/html; charset=utf-8")
            else:
                self.send_error(404)

        def do_POST(self):
            if self.path == "/authorize":
                body = self.body()
                query = authorizations.pop(body.get("flow"), None)
                role = body.get("role")
                if not query or role not in ACCOUNTS:
                    self.send_error(400)
                    return
                code = secrets.token_urlsafe(18)
                codes[code] = (role, query)
                self.redirect(callback + "?" + urlencode({"code": code, "state": query["state"]}))
                return
            if self.path != "/token" or not secrets.compare_digest(self.headers.get("Authorization", ""), basic):
                self.send_error(401)
                return
            body = self.body()
            pending = codes.pop(body.get("code"), None)
            challenge = base64url(hashlib.sha256(body.get("code_verifier", "").encode()).digest())
            if (not pending or body.get("redirect_uri") != callback
                    or body.get("grant_type") != "authorization_code" or challenge != pending[1]["code_challenge"]):
                self.send_error(400)
                return
            role, query = pending
            now = int(time.time())
            token = signed_token(key, {
                "iss": issuer, "sub": "synthetic-ea8-" + role, "aud": CLIENT, "iat": now,
                "exp": now + 300, "nonce": query["nonce"], "groups": [role],
            })
            self.send(200, json.dumps({
                "id_token": token, "access_token": secrets.token_urlsafe(18), "token_type": "Bearer", "expires_in": 300,
            }), "application/json")

    return Handler


def free_port():
    with socket.socket() as bound:
        bound.bind(("127.0.0.1", 0))
        return bound.getsockname()[1]


def await_health(process, origin):
    expire = time.monotonic() + 15
    while time.monotonic() < expire:
        if process.poll() is not None:
            raise RuntimeError(f"Gateway exited ({process.returncode}) before serving the EA8 fixture")
        try:
            with urlopen(origin + "/healthz", timeout=1) as response:
                if response.status == 200:
                    return
        except URLError:
            pass
        time.sleep(0.1)
    raise RuntimeError("Gateway health check timed out")


@contextmanager
def local_gateway(binary, admin_dir, database_url, project, alt_workspace="demo", base_path="/corgi", extra_admin=None,
                  group_permissions=None, project_wide=False):
    with tempfile.TemporaryDirectory(prefix="corgi-ea8-") as path:
        key = Path(path) / "issuer.pem"
        subprocess.run(["openssl", "genpkey", "-algorithm", "RSA", "-out", str(key)], capture_output=True, check=True)
        modulus = subprocess.check_output(["openssl", "rsa", "-in", str(key), "-noout", "-modulus"], text=True)
        modulus = base64url(bytes.fromhex(modulus.strip().split("=", 1)[1]))
        port = free_port()
        origin = f"http://127.0.0.1:{port}"
        callback = origin + base_path + "/v1/admin/session/oidc/callback"
        secret = secrets.token_urlsafe(24)
        bootstrap = secrets.token_urlsafe(32)
        issuer = f"http://127.0.0.1:{free_port()}"
        handler = issuer_handler(key, modulus, issuer, callback, secret)
        scope = {"project_id": project, "workspace_id": "qa"}
        with ThreadingHTTPServer(("127.0.0.1", urlsplit(issuer).port), handler) as identity:
            thread = threading.Thread(target=identity.serve_forever, daemon=True)
            thread.start()
            config = {
                "base_path": base_path,
                "oidc": {
                    "issuer": issuer, "redirect_url": callback, "client_id": CLIENT, "client_secret": secret,
                    "group_grants": {
                        "platform": [{"role": "platform_admin", "scope": {}}],
                        "reviewer": [{"role": "platform_admin", "scope": {}}],
                        "project": [{"role": "project_admin", "scope": {"project_id": project} if project_wide else scope}],
                        "operator": [{"role": "operator", "scope": selection} for selection in (
                            scope, {"project_id": project, "workspace_id": alt_workspace},
                        )],
                        "auditor": [{"role": "auditor", "scope": scope}],
                    },
                },
                **(extra_admin or {}),
            }
            for group, permissions in (group_permissions or {}).items():
                for grant in config["oidc"]["group_grants"][group]:
                    grant["permissions"] = permissions
            env = {**os.environ, "GATEWAY_DATABASE_URL": database_url, "GATEWAY_BOOTSTRAP_TOKEN": bootstrap,
                   "GATEWAY_ENCRYPTION_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
                   "GATEWAY_ADMIN_CONFIG": json.dumps(config), "GATEWAY_ADMIN_DIR": str(admin_dir),
                   "GATEWAY_ADMIN_ORIGIN": origin, "GATEWAY_ADDR": f"127.0.0.1:{port}"}
            with subprocess.Popen([str(binary)], env=env) as process:
                try:
                    await_health(process, origin)
                    yield origin + base_path + "/", bootstrap
                finally:
                    if process.poll() is None:
                        process.terminate()
                        try:
                            process.wait(timeout=8)
                        except subprocess.TimeoutExpired:
                            process.kill()
                            process.wait()
                    identity.shutdown()
                    thread.join()
