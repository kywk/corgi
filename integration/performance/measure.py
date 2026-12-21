"""Time the existing interop echo client and reference handler without sockets."""
import io
import json
import runpy
import subprocess
import sys
import uuid
from pathlib import Path
from time import perf_counter_ns
from types import SimpleNamespace

INTEROP = Path(__file__).resolve().parents[1] / "agent-gateway" / "interop"


def exchange(handler, path, data=None):
    payload = json.dumps(data).encode() if data is not None else b""
    handler.command = "POST" if data is not None else "GET"
    handler.path = path
    handler.headers = {"Content-Length": str(len(payload))}
    handler.rfile = io.BytesIO(payload)
    status, body = handler.dispatch()
    if status != 200:
        raise ValueError
    return json.loads(body)


def operation(client, handler):
    start = perf_counter_ns()
    try:
        key = exchange(handler, "/http/message:send", client["send"]())["task"]["id"]
        client["verify"](exchange(handler, "/http/tasks/" + key), key)
        outcome = "ok"
    except TimeoutError:
        outcome = "timeout"
    except (KeyError, TypeError, ValueError):
        outcome = "error"
    finally:
        handler.server.tasks.clear()
    return outcome, (perf_counter_ns() - start) / 1_000_000


def measure():
    client = runpy.run_path(str(INTEROP / "client/echo.py"))
    reference = runpy.run_path(str(INTEROP / "reference.py"))

    class Offline(reference["Handler"]):
        def __init__(self):
            self.server = SimpleNamespace(tasks={}, identities={None: "synthetic"})

        def reply(self, status, data):
            return status, json.dumps(data)

    handler = Offline()
    for _ in range(10):
        if operation(client, handler)[0] != "ok":
            raise SystemExit("warmup failed")
    start = perf_counter_ns()
    samples = [operation(client, handler) for _ in range(100)]
    return samples, (perf_counter_ns() - start) / 1_000_000


def main():
    version = subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=INTEROP, text=True).strip()
    samples, window = measure()
    for outcome, elapsed in samples:
        print(json.dumps({
            "schema": 1, "service": "corgi", "version": version,
            "trace": uuid.uuid4().hex, "group": "warm", "outcome": outcome,
            "elapsedMs": elapsed, "clockErrorMs": 0, "spans": [],
        }))
    print(window, file=sys.stderr)


if __name__ == "__main__":
    main()
