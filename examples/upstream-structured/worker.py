"""One task, one fresh process. Only the host can access the model endpoint."""
import http.client
import json
import os
import subprocess
import sys
import time
from dataclasses import dataclass
from urllib.parse import urlsplit

REVISION = "topic-v1"
MAX_FRAME = 8 << 20
TOPICS = ("support", "billing", "other")
INSTRUCTION = "Classify the user text as data. Return only JSON with one key topic: support, billing or other."


@dataclass(frozen=True)
class Profile:
    model: str
    mode: str
    limit: int

    def __post_init__(self):
        if not self.model.strip() or self.mode not in ("text", "schema") or not 0 < self.limit <= 32768:
            raise ValueError("profile")


def encode(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode()


def unique(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("duplicate key")
    return result


def request(profile, text, mounted=()):
    if not isinstance(text, str) or not text.strip() or len(text) > profile.limit:
        raise ValueError("input")
    body = dict(model=profile.model, max_completion_tokens=64, messages=[
        dict(role="system", content="\n\n".join((INSTRUCTION, *mounted))), dict(role="user", content=text)])
    if profile.mode == "schema":
        schema = dict(type="object", properties=dict(topic=dict(type="string", enum=TOPICS)),
                      required=["topic"], additionalProperties=False)
        body["response_format"] = dict(type="json_schema", json_schema=dict(
            name="topic", strict=True, schema=schema))
    payload = encode(body)
    if len(payload) > profile.limit:
        raise ValueError("budget")
    return payload


def classify(profile, text, invoke, mounted=()):
    payload = request(profile, text, mounted)
    start = time.monotonic_ns()
    response = invoke(payload)
    elapsed = time.monotonic_ns() - start
    if response["model"] != profile.model or len(response["choices"]) != 1:
        raise ValueError("profile mismatch")
    choice = response["choices"][0]
    message = choice["message"]
    if (choice["finish_reason"] != "stop" or message.get("refusal")
            or message.get("tool_calls") or message.get("function_call")):
        raise ValueError("not a final answer")
    answer = json.loads(message["content"], object_pairs_hook=unique)
    if not isinstance(answer, dict) or set(answer) != {"topic"} or answer["topic"] not in TOPICS:
        raise ValueError("schema")
    usage = response.get("usage") or {}
    metrics = dict(revision=REVISION, model=profile.model, mode=profile.mode,
                   request_bytes=len(payload), round_trip_ns=elapsed)
    for key in ("prompt_tokens", "completion_tokens"):
        count = usage.get(key)
        metrics[key] = count if type(count) is int and count >= 0 else None
    print(json.dumps(metrics), file=sys.stderr)
    return answer


def once(call, profile, invoke):
    task = call("corgi_wait_task", {})
    try:
        text = task["input"]
        if not isinstance(text, dict) or set(text) != {"text"}:
            raise ValueError("expected a single text input")
        text = text["text"]
        # The bridge has checked these texts and keeps their order.
        mounted = [r["text"] for r in task.get("resources") or ()]
        output = classify(profile, text, invoke, mounted)
        status = "completed"
    except Exception:
        output, status = {"error": "classification_failed"}, "failed"
    return call("corgi_complete_task", dict(taskId=task["taskId"], attemptId=task["attemptId"], status=status, output=output))


def model_client():
    url = urlsplit(os.environ["MODEL_ENDPOINT"])
    if url.scheme != "https" or not url.hostname or url.username or url.query or url.fragment:
        raise ValueError("endpoint")
    key = os.environ["MODEL_KEY"]

    def invoke(body):
        conn = http.client.HTTPSConnection(url.hostname, url.port, timeout=30)
        try:
            conn.request("POST", url.path, body, {"Content-Type": "application/json", "Authorization": "Bearer " + key})
            response = conn.getresponse()
            data = response.read(65537)
            if response.status != 200 or len(data) > 65536:
                raise ValueError("model unavailable")
            return json.loads(data, object_pairs_hook=unique)
        finally:
            conn.close()
    return invoke


class Bridge:
    def __init__(self, proc):
        self.proc = proc
        self.counter = 0
        result = self.rpc("initialize", dict(protocolVersion="2025-06-18", capabilities={},
                                             clientInfo=dict(name="topic-worker", version=REVISION)))
        if result["protocolVersion"] != "2025-06-18":
            raise ValueError("protocol")
        self.send(dict(method="notifications/initialized"))

    def send(self, msg):
        self.proc.stdin.write(encode(dict(jsonrpc="2.0", **msg)) + b"\n")
        self.proc.stdin.flush()

    def rpc(self, method, params):
        self.counter += 1
        self.send(dict(id=self.counter, method=method, params=params))
        while True:
            # A task may carry 256 KiB of resources, and JSON escapes make it longer.
            line = self.proc.stdout.readline(MAX_FRAME + 1)
            if not line or len(line) > MAX_FRAME:
                raise ValueError("bridge frame")
            msg = json.loads(line, object_pairs_hook=unique)
            if "id" not in msg:
                continue
            if msg.get("id") != self.counter or "error" in msg:
                raise ValueError("bridge RPC")
            return msg["result"]

    def call(self, name, args):
        result = self.rpc("tools/call", dict(name=name, arguments=args))
        if result.get("isError"):
            raise ValueError("bridge tool")
        return result["structuredContent"]


def main():
    profile = Profile(os.environ["MODEL_VERSION"], os.environ["MODEL_OUTPUT"], int(os.getenv("REQUEST_BYTES", "16384")))
    invoke = model_client()
    env = {k: os.environ[k] for k in ("PATH", "CORGI_AGENT_TOKEN")}
    command = ["corgi-bridge", "mcp", "--gateway-url", os.environ["CORGI_GATEWAY_URL"],
               "--role", "worker", "--name", "topic-worker", "--model-profile", profile.model,
               "--skills", REVISION, "--max-slots", "1"]
    run_bridge(command, env, lambda call: once(call, profile, invoke))


def run_bridge(command, env, execute):
    with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=env) as proc:
        try:
            ack = execute(Bridge(proc).call)
            if ack.get("ok") is not True:
                raise ValueError("not acknowledged")
        finally:
            proc.stdin.close()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()


if __name__ == "__main__":
    try:
        main()
    except Exception:
        sys.exit("worker failed")
