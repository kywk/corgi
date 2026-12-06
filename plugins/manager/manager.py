"""Corgi MCP model provider. Run one process per approved worker pool."""
import argparse
import hmac
import json
import os
import threading
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

VERSION = "2026-07-28"
EXTENSION = "com.github.whippet.corgi/model-provider"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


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
            return {**identity, "models": config["models"]}
        if method != "corgi/models/chat" or params["revision"] != config["revision"]:
            raise ValueError()
        request = params["request"]
        if request["model"] not in config["models"] or request.get("stream"):
            raise ValueError()
        if not self.server.slots.acquire(blocking=False):
            raise RuntimeError()
        try:
            upstream = urllib.request.Request(config["chat_url"], json.dumps(request).encode(),
                                              headers=self.server.upstream_headers)
            with urllib.request.build_opener(NoRedirect()).open(upstream, timeout=90) as response:
                body = json.load(response)
            if not isinstance(body, dict) or not isinstance(body.get("choices"), list):
                raise RuntimeError()
            return {**identity, "response": body}
        finally:
            self.server.slots.release()


def main():
    parser = argparse.ArgumentParser()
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
    token = os.environ.get("CORGI_MANAGER_TOKEN")
    if not token or not config["manager_id"].strip():
        parser.error("manager ID and CORGI_MANAGER_TOKEN required")
    server = ThreadingHTTPServer((config["listen"], config["port"]), Manager)
    server.config = config
    server.authorization = ("Bearer " + token).encode()
    server.slots = threading.BoundedSemaphore(config["max_workers"])
    server.upstream_headers = {"Content-Type": "application/json"}
    if config.get("upstream_token_env"):
        server.upstream_headers["Authorization"] = "Bearer " + os.environ[config["upstream_token_env"]]
    server.serve_forever()


if __name__ == "__main__":
    main()
