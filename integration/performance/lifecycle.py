"""Offline G41 lifecycle probe. Never load a real model, task or credential."""
import contextlib
import io
import json
import math
import os
from pathlib import Path
import resource
import subprocess
import sys
import tempfile
from time import perf_counter_ns as clock

HERE = Path(__file__).resolve()
HOST = HERE.parents[2] / "examples/upstream-structured"
sys.path.insert(0, str(HOST))
import worker


def fake_model(payload):
    assert json.loads(payload)["model"] == "fixture-v1"
    return {"model": "fixture-v1", "choices": [
        {"finish_reason": "stop", "message": {"content": '{"topic":"support"}'}}]}


def child():
    profile = worker.Profile("fixture-v1", "schema", 1024)
    marker = Path("tool-output")
    print("ready", flush=True)
    for line in sys.stdin:
        operation = line.strip()
        if operation.startswith("A"):
            marker.write_text("A")
            os.environ["TEST_CREDENTIAL"] = "A"
        if operation == "A-crash":
            os._exit(7)
        if operation == "A-cancel":
            print("active", flush=True)
            sys.stdin.readline()
            return
        with contextlib.redirect_stderr(io.StringIO()):
            output = worker.classify(profile, operation, fake_model)
        rss = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
        print(json.dumps(dict(topic=output["topic"], file=marker.exists(),
                              credential="TEST_CREDENTIAL" in os.environ,
                              rss_kib=rss // 1024 if sys.platform == "darwin" else rss)), flush=True)


@contextlib.contextmanager
def launch():
    with tempfile.TemporaryDirectory() as directory:
        env = dict(HOME=directory, TMPDIR=directory, PATH=os.defpath)
        with subprocess.Popen([sys.executable, "-I", "-B", str(HERE), "--child"], cwd=directory,
                              env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as proc:
            try:
                assert proc.stdout.readline().strip() == "ready"
                yield proc
            finally:
                proc.stdin.close()
                try:
                    proc.wait(timeout=2)
                except subprocess.TimeoutExpired:
                    proc.kill()


def run(proc, op):
    proc.stdin.write(op + "\n")
    proc.stdin.flush()
    if op == "A-cancel":
        assert proc.stdout.readline().strip() == "active"
        proc.terminate()
        assert proc.wait(timeout=2) != 0
    elif op == "A-crash":
        assert proc.wait(timeout=2) == 7
    else:
        row = json.loads(proc.stdout.readline())
        assert row["topic"] == "support"
        return row


def isolate():
    result = {}
    for op in ("A", "A-cancel", "A-crash"):
        with launch() as proc:
            run(proc, op)
            if op == "A":
                control = run(proc, "B")
                assert control["file"] and control["credential"]
                result["shared_control"] = "residue"
        with launch() as other:
            fresh = run(other, "B")
            assert not fresh["file"] and not fresh["credential"]
            result[op] = "clean"
    return result


def benchmark(mode, count):
    latency, peaks, total = [], [], []
    with contextlib.ExitStack() as stack:
        if mode == "resident":
            shared = stack.enter_context(launch())
        for _ in range(count):
            start = clock()
            context = contextlib.nullcontext(shared) if mode == "resident" else launch()
            with context as proc:
                admitted = start if mode == "cold" else clock()
                row = run(proc, "B")
                latency.append(clock() - admitted)
                peaks.append(row["rss_kib"])
            total.append(clock() - start)
    rank = math.ceil(0.95 * count) - 1
    return dict(mode=mode, count=count, p95_ms=round(sorted(latency)[rank] / 1e6, 3),
                cycle_p95_ms=round(sorted(total)[rank] / 1e6, 3), peak_kib=max(peaks))


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("assertions required")
    if sys.argv[1:] == ["--child"]:
        child()
    else:
        print(json.dumps(isolate()))
        for mode in ("cold", "blank", "resident"):
            print(json.dumps(benchmark(mode, 100)))
