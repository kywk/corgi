"""Local synthetic LDAPS directory and lifecycle for the enterprise browser acceptance test."""

import base64
import io
import json
import os
import secrets
import socket
import ssl
import subprocess
import tempfile
import threading
import time
from contextlib import contextmanager
from socketserver import StreamRequestHandler, ThreadingTCPServer
from pathlib import Path
from urllib.error import URLError
from urllib.request import Request, urlopen


BASE_DN = "dc=example,dc=test"
READER = "cn=reader," + BASE_DN
ACCOUNTS = {"platform", "reviewer", "project", "operator", "auditor"}


def submit_login(page, account):
    assert account in ACCOUNTS
    page.locator('input[name="username"]').fill(account)
    page.locator('input[name="password"]').fill("test-password")
    with page.expect_response("**/v1/admin/session/ldap") as response:
        page.get_by_role("button", name="使用企業帳號登入", exact=True).press("Enter")
    assert response.value.status == 200


# The loopback fixture only implements LDAP simple bind, uid equality search and unbind.
def packet(tag, value):
    size = len(value)
    length = bytes([size]) if size < 128 else bytes([0x82]) + size.to_bytes(2, "big")
    return bytes([tag]) + length + value


def field(stream, expected=None):
    header = stream.read(2)
    if len(header) != 2:
        raise EOFError
    tag, size = header
    if expected is not None and tag != expected:
        raise ValueError("Unexpected LDAP field")
    if size >= 128:
        if size not in (129, 130):
            raise ValueError("Unsupported LDAP field size")
        size = int.from_bytes(stream.read(size - 128), "big")
    return tag, stream.read(size)


def attribute(name, value):
    return packet(0x30, packet(4, name) + packet(0x31, packet(4, value)))


class Directory(StreamRequestHandler):
    timeout = 5

    def handle(self):
        reader = False
        found = None
        while True:
            try:
                message = io.BytesIO(field(self.rfile, 0x30)[1])
            except EOFError:
                return
            identifier = packet(2, field(message, 2)[1])
            operation, data = field(message)
            request = io.BytesIO(data)

            def send(tag, payload):
                self.wfile.write(packet(0x30, identifier + packet(tag, payload)))

            if operation == 0x42:  # unbind
                return
            if operation == 0x60:
                field(request, 2)
                name = field(request, 4)[1]
                password = field(request, 0x80)[1]
                reader = name == READER.encode() and password == self.server.reader_password
                accepted = reader or (name == found and password == b"test-password")
                send(0x61, packet(10, bytes([0 if accepted else 49])) + packet(4, b"") * 2)
            elif operation == 0x63 and reader:
                assert field(request, 4)[1] == BASE_DN.encode()
                for tag in (10, 10, 2, 2, 1):
                    field(request, tag)
                match = io.BytesIO(field(request, 0xA3)[1])
                assert field(match, 4)[1] == b"uid"
                role = field(match, 4)[1]
                if role.decode() in ACCOUNTS:
                    found = b"uid=" + role + b"," + BASE_DN.encode()
                    attrs = attribute(b"entryUUID", b"synthetic-ea8-" + role) + attribute(b"memberOf", role)
                    send(0x64, packet(4, found) + packet(0x30, attrs))
                send(0x65, packet(10, bytes([0])) + packet(4, b"") * 2)
            else:
                raise ValueError("Unexpected LDAP operation")


@contextmanager
def local_directory(path):
    key = Path(path) / "directory.key"
    cert = Path(path) / "directory.pem"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-subj", "/CN=localhost", "-addext", "subjectAltName=IP:127.0.0.1",
                    "-keyout", str(key), "-out", str(cert)], capture_output=True, check=True)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    with ThreadingTCPServer(("127.0.0.1", 0), Directory) as identity:
        identity.socket = context.wrap_socket(identity.socket, server_side=True)
        identity.reader_password = secrets.token_urlsafe(24).encode()
        thread = threading.Thread(target=identity.serve_forever, daemon=True)
        thread.start()
        try:
            yield {
                "url": f"ldaps://127.0.0.1:{identity.server_address[1]}",
                "base_dn": BASE_DN, "bind_dn": READER,
                "bind_password": identity.reader_password.decode(), "ca_file": str(cert),
            }
        finally:
            identity.shutdown()
            thread.join()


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


def register_group(base, bootstrap, group, role, scope, permissions=()):
    request = Request(base + "v1/admin/role-assignments/fixture-" + secrets.token_hex(8), method="PUT",
                      headers={"Authorization": f"Bearer {bootstrap}", "Content-Type": "application/json"},
                      data=json.dumps({"group_id": group, "role": role, "scope": scope,
                                       "permissions": list(permissions), "reason": "fixture-setup"}).encode())
    with urlopen(request, timeout=5) as response:
        if response.status != 201:
            raise RuntimeError(f"Unable to register synthetic group (HTTP {response.status})")


@contextmanager
def local_gateway(binary, admin_dir, database_url, *, base_path="/corgi", extra_admin=None):
    with tempfile.TemporaryDirectory(prefix="corgi-ea8-") as path:
        port = free_port()
        origin = f"http://127.0.0.1:{port}"
        bootstrap = secrets.token_urlsafe(32)
        with local_directory(path) as directory:
            config = {"base_path": base_path, "ldap": directory, **(extra_admin or {})}
            env = {**os.environ, "GATEWAY_DATABASE_URL": database_url, "GATEWAY_BOOTSTRAP_TOKEN": bootstrap,
                   "GATEWAY_ENCRYPTION_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
                   "GATEWAY_ADMIN_CONFIG": json.dumps(config), "GATEWAY_ADMIN_DIR": str(admin_dir),
                   "GATEWAY_ADMIN_ORIGIN": origin, "GATEWAY_ADDR": f"127.0.0.1:{port}"}
            (Path(path) / "artifacts").mkdir(mode=0o700)
            env.pop("GATEWAY_ARTIFACT_BUCKET", None)
            env.update(GATEWAY_PUBLIC_BASE_URL="https://gateway.example.invalid" + base_path,
                       GATEWAY_ARTIFACT_DIR=str(Path(path) / "artifacts"))
            with subprocess.Popen([str(binary)], env=env) as process:
                try:
                    await_health(process, origin)
                    base = origin + base_path + "/"
                    for group in ("platform", "reviewer"):
                        register_group(base, bootstrap, group, "superadmin", {})
                    yield base, bootstrap
                finally:
                    if process.poll() is None:
                        process.terminate()
                        try:
                            process.wait(timeout=8)
                        except subprocess.TimeoutExpired:
                            process.kill()
                            process.wait()
