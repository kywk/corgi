"""Standalone, in-memory echo fixture. No identity or gateway dependencies."""
import json
import os
import ssl
import sys
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

VERSION = "2026-07-28"


def schema(key):
    return {"type": "object", "required": [key], "properties": {key: {"type": "string"}},
            "additionalProperties": False}


def echo(data):
    if not isinstance(data, dict) or list(data) != ["text"] or not isinstance(data["text"], str):
        raise ValueError
    return {"result": data["text"]}


def card(base, upstream):
    interfaces = [{"url": base + "/http", "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}]
    if not upstream:
        interfaces.append({"url": base + "/rpc", "protocolBinding": "JSONRPC", "protocolVersion": "1.0"})
    return {"name": "echo", "description": "Echo text", "version": "1.0.0",
            "supportedInterfaces": interfaces, "capabilities": {},
            "defaultInputModes": ["application/json"], "defaultOutputModes": ["application/json"],
            "skills": [{"id": "echo", "name": "echo", "description": "Echo text", "tags": ["echo"]}],
            "securitySchemes": {"bearer": {"httpAuthSecurityScheme": {"scheme": "bearer"}}},
            "securityRequirements": [{"schemes": {"bearer": {}}}]}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, status, data):
        body = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        if status == 401:
            self.send_header("WWW-Authenticate", "Bearer")
        self.end_headers()
        self.wfile.write(body)

    def send_message(self, params):
        msg = params["message"]
        part, = msg["parts"]
        if not msg["messageId"] or msg["role"] != "ROLE_USER":
            raise ValueError
        output = echo(part["data"])
        key = uuid.uuid4().hex
        task = {"id": key, "contextId": uuid.uuid4().hex, "status": {"state": "TASK_STATE_COMPLETED"},
                "artifacts": [{"artifactId": "answer", "parts": [{"data": output}]}]}
        self.server.tasks[self.owner, key] = task
        return {"task": task}

    def mcp(self, method, params):
        meta = params["_meta"]
        if (self.headers.get("Mcp-Method") != method or
                self.headers.get("MCP-Protocol-Version") != VERSION or
                meta["io.modelcontextprotocol/protocolVersion"] != VERSION):
            raise ValueError
        if method == "tools/list":
            return {"tools": [{"name": "echo", "inputSchema": schema("text"), "outputSchema": schema("result")}]}
        if method == "tools/call" and self.headers.get("Mcp-Name") == params["name"] == "echo":
            output = echo(params["arguments"])
            return {"resultType": "complete", "structuredContent": output, "content": [{"type": "text", "text": json.dumps(output)}]}
        raise ValueError

    def rpc(self, body):
        response = {"jsonrpc": "2.0", "id": body["id"]}
        try:
            method, params = body["method"], body["params"]
            if body["jsonrpc"] != "2.0":
                raise ValueError
            if self.path == "/mcp":
                response["result"] = self.mcp(method, params)
            elif method == "SendMessage":
                response["result"] = self.send_message(params)
            elif method == "GetTask":
                task = self.server.tasks.get((self.owner, params["id"]))
                if task is None:
                    response["error"] = {"code": -32001, "message": "Task not found"}
                else:
                    response["result"] = task
            else:
                response["error"] = {"code": -32601, "message": "Unknown method"}
        except (KeyError, TypeError, ValueError):
            response["error"] = {"code": -32602, "message": "Invalid parameters"}
        self.reply(400 if self.path == "/mcp" and "error" in response else 200, response)

    def dispatch(self):
        self.owner = self.server.identities.get(self.headers.get("Authorization"))
        if self.owner is None:
            return self.reply(401, {})
        if self.command == "GET" and self.path == "/.well-known/agent-card.json":
            return self.reply(200, self.server.card)
        if self.command == "GET" and self.path.startswith("/http/tasks/"):
            task = self.server.tasks.get((self.owner, self.path.removeprefix("/http/tasks/")))
            return self.reply(200, task) if task else self.reply(404, {"status": "NOT_FOUND", "code": 404})
        if self.command == "POST":
            try:
                size = int(self.headers.get("Content-Length", 0))
                if not 0 < size <= 65536:
                    raise ValueError
                body = json.loads(self.rfile.read(size))
                if self.path == "/http/message:send":
                    return self.reply(200, self.send_message(body))
                if not self.server.upstream and self.path in ("/rpc", "/mcp"):
                    return self.rpc(body)
            except (ValueError, TypeError, KeyError):
                return self.reply(400, {})
        self.reply(404, {})

    do_GET = do_POST = dispatch


if __name__ == "__main__":
    upstream = sys.argv[1:] == ["upstream"]
    names = ["UPSTREAM_TOKEN"] if upstream else ["WEB_TOKEN", "SERVICE_TOKEN", "DELEGATED_TOKEN"]
    identities = {"Bearer " + os.environ[n]: n for n in names if os.environ.get(n)}
    if len(identities) != len(names):
        sys.exit("Provide distinct tokens for " + ", ".join(names))
    with ThreadingHTTPServer(("127.0.0.1", int(os.getenv("PORT", "0"))), Handler) as server:
        scheme = "http"
        if os.getenv("TLS_CERT") or os.getenv("TLS_KEY"):
            ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            ctx.load_cert_chain(os.environ["TLS_CERT"], os.environ["TLS_KEY"])
            server.socket = ctx.wrap_socket(server.socket, server_side=True)
            scheme = "https"
        url = f"{scheme}://127.0.0.1:{server.server_port}"
        server.card = card(os.getenv("PUBLIC_URL", url).rstrip("/"), upstream)
        server.upstream, server.tasks, server.identities = upstream, {}, identities
        print(url, flush=True)
        server.serve_forever()
