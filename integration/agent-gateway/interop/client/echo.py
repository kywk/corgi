import json
import os
import uuid
from urllib.error import HTTPError
from urllib.parse import urlsplit, quote
from urllib.request import HTTPRedirectHandler, Request, build_opener

VERSION = "2026-07-28"
INPUT = {"text": "hello"}
OUTPUT = {"result": "hello"}


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def check(condition, label):
    if not condition:
        raise ValueError(label)


def request(url, token, body=None, headers=None, status=200):
    mime = "application/a2a+json" if headers is None else "application/json"
    fields = {"Authorization": "Bearer " + token, "Content-Type": mime, "Accept": mime}
    fields.update({"A2A-Version": "1.0"} if headers is None else headers)
    req = Request(url, json.dumps(body).encode() if body is not None else None, fields)
    try:
        response = build_opener(NoRedirect).open(req, timeout=60)
    except HTTPError as error:
        response = error
    with response:
        check(response.status == status, f"HTTP {response.status}, expected {status}")
        if status == 404:
            return
        text = response.read().decode()
        if response.headers.get_content_type() == "text/event-stream":
            for event in text.replace("\r\n", "\n").split("\n\n"):
                data = "\n".join(s[5:] for s in event.splitlines() if s.startswith("data:")).strip()
                if data and (message := json.loads(data)).get("id") == 1:
                    return message
            raise ValueError("missing SSE response")
        return json.loads(text)


def rpc(url, token, method, params, code=None):
    headers = {"A2A-Version": "1.0"}
    if method.startswith("tools/"):
        headers = {"Mcp-Method": method, "MCP-Protocol-Version": VERSION,
                   "Accept": "application/json, text/event-stream"}
        if "name" in params:
            headers["Mcp-Name"] = params["name"]
        params["_meta"] = {"io.modelcontextprotocol/protocolVersion": VERSION,
                           "io.modelcontextprotocol/clientInfo": {"name": "interop", "version": "1"},
                           "io.modelcontextprotocol/clientCapabilities": {}}
    reply = request(url, token, {"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, headers, 400 if code == -32602 else 200)
    check(reply["jsonrpc"] == "2.0" and reply["id"] == 1, method)
    if code is not None:
        check("result" not in reply and reply["error"]["code"] == code, method)
        return
    check("error" not in reply, method)
    return reply["result"]


def send():
    return {"message": {"messageId": uuid.uuid4().hex, "role": "ROLE_USER", "parts": [{"data": INPUT}]}}


def verify(task, key):
    artifact, = task["artifacts"]
    part, = artifact["parts"]
    check(key and task["id"] == key and task["status"]["state"] == "TASK_STATE_COMPLETED"
          and part["data"] == OUTPUT, "echo task")


def main():
    base = os.environ["HTTP_URL"].rstrip("/")
    card, mcp = os.environ["CARD_URL"], os.environ["MCP_URL"]
    web = os.environ["WEB_TOKEN"]
    web_id = request(base + "/message:send", web, send())["task"]["id"]
    verify(request(base + "/tasks/" + quote(web_id, safe=""), web), web_id)
    print("PASS python web HTTP+JSON")
    for role in ("SERVICE_TOKEN", "DELEGATED_TOKEN"):
        token = os.environ[role]
        interfaces = request(card, token, headers={})["supportedInterfaces"]
        endpoint = next(i["url"] for i in interfaces if i["protocolBinding"] == "JSONRPC"
                        and i["protocolVersion"] == "1.0")
        check(urlsplit(endpoint)[:2] == urlsplit(card)[:2], "untrusted card endpoint")
        key = rpc(endpoint, token, "SendMessage", send())["task"]["id"]
        verify(rpc(endpoint, token, "GetTask", {"id": key}), key)
        rpc(endpoint, token, "GetTask", {"id": web_id}, -32001)
        request(base + "/tasks/" + quote(key, safe=""), web, status=404)
        print("PASS python", role, "JSONRPC + isolation")
        tools = rpc(mcp, token, "tools/list", {})["tools"]
        check(any(t["name"] == "echo" for t in tools), "missing echo")
        out = rpc(mcp, token, "tools/call", {"name": "echo", "arguments": INPUT})
        check(not out.get("isError") and out["structuredContent"] == OUTPUT, "MCP result")
        rpc(mcp, token, "tools/call", {"name": "absent", "arguments": INPUT}, -32602)
        print("PASS python", role, "MCP + unknown tool")


if __name__ == "__main__":
    main()
