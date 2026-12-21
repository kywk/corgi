"""Go Bridge + MCP stdio + one real product handler. Loopback Gateway and inference fixtures only."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading

from websockets.sync.server import serve

ROOT = Path(__file__).resolve().parents[2]
HOST = ROOT / "examples/upstream-structured"
TASK = "A" * 26


def cases(cp, laddi):
    cp = cp / "cowyao/agent"
    demo = cp / "examples/answer-v2"
    catalog = demo / "catalog-demo.json"
    ref = json.loads(catalog.read_bytes())
    question = dict(turn_id="00000000-0000-4000-8000-000000000001", index_digest="sha256:" + "b"*64,
                    degraded=False, retrieval_status="MATCH", text="合成問題", input_mode="text", locale="zh-TW",
                    catalog=dict(version=ref["bundle_version"], digest=ref["digest"]),
                    candidates=[dict(kind="feature", id="demo-address", cards=[], parameters=[], executable=False)])
    yield "cp", cp / "opencode/host.py", question, json.loads((demo / "valid/navigation.json").read_bytes()), catalog
    dist = laddi / "rag/dist"
    data = json.loads((dist / "catalog.json").read_bytes())
    op = data["operations"][0]
    params = {k: {key: p.get(key) for key in ("type", "min", "max")} for k,p in op["params"].items()}
    root = dict(operationId=op["operationId"], params=params, allowedFields=op["allowedFields"], transforms=["sort", "limit"])
    meta = dict(catalogVersion=data["catalogVersion"], catalogDigest=(dist / "catalog.sha256").read_text().strip())
    payload = dict(meta, mode="create", text="我建立的活動", contract=dict(version="1.0", operations=[root]))
    draft = dict(meta, schemaVersion="1.0", title="近期活動",
                 queryPlan=dict(operationId=op["operationId"], fields=["title"], transforms=[], params={"size": 5}),
                 viewSpec=dict(kind="List", primaryField="title", secondaryFields=[]))
    yield "laddi", laddi / "agent/host/worker.py", payload, draft, catalog


def gateway(socket, assignment, events):
    assert json.loads(socket.recv(timeout=5))["frameType"] == "register"
    socket.send(json.dumps(dict(frameType="a2a.request", correlationId="attempt", payload=assignment)))
    while not events or not events[-1].get("final"):
        frame = json.loads(socket.recv(timeout=10))
        if frame["frameType"] == "a2a.event":
            event = frame["payload"]
            assert event["taskId"] == TASK and event["attemptId"] == "attempt"
            events.append(event)
            socket.send(json.dumps(dict(frameType="ack", correlationId=frame["correlationId"], payload={})))
    socket.close()


def model(folder, expected):
    program = folder / "opencode"
    program.write_text(f"""#!{sys.executable}
import json, os, sys
from pathlib import Path
assert "CORGI_AGENT_TOKEN" not in os.environ
prompt = sys.stdin.read()
assert "{TASK}" not in prompt and "turn_id" not in prompt
with Path({str(folder / 'calls')!r}).open("a") as log:
    print(len(prompt.encode()), file=log)
print(json.dumps(dict(type="text", part=dict(text={json.dumps(expected)!r}))))
""")
    program.chmod(0o700)


def run(bridge, name, module, data, expected, catalog, denied=False):
    events = []
    task = dict(taskId=TASK, attemptId="attempt", workspaceId="w", projectId="p", agentId="a",
                alias=name, operation="send", input=data, version=1)
    with tempfile.TemporaryDirectory() as temp:
        folder = Path(temp)
        model(folder, expected)
        (folder / "corgi-bridge").symlink_to(bridge)
        with serve(lambda ws: gateway(ws, task, events), "127.0.0.1", 0) as server:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            env = dict(PATH=str(folder) + os.pathsep + os.defpath, TMPDIR=temp, HOME=temp,
                       CORGI_AGENT_TOKEN="synthetic", CORGI_GATEWAY_URL=f"http://127.0.0.1:{server.socket.getsockname()[1]}",
                       AGENT_CARD=str(ROOT / "examples/upstream-opencode/agent-card.worker.json"),
                       HOST_MODULE=str(module), EXPECTED_ALIAS=name, EXPECTED_AGENT_ID="a",
                       EXPECTED_PROJECT_ID="other" if denied else "p", EXPECTED_WORKSPACE_ID="w",
                       COWYAO_CATALOG=str(catalog))
            subprocess.run([sys.executable, "-B", str(HOST / "dispatch.py")], env=env, check=True,
                           timeout=15, cwd=temp)
        assert len([e for e in events if e.get("final")]) == 1
        calls = folder / "calls"
        if denied:
            assert events[-1]["status"]["state"] == "failed" and not calls.exists()
        else:
            assert events[-1]["status"]["state"] == "completed" and events[-1]["output"] == expected
            assert len(calls.read_text().splitlines()) == 1
        print(name, "scope denied" if denied else "completed", "PASS")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("assertions required")
    parser = argparse.ArgumentParser()
    for name in ("bridge", "cp", "laddi"):
        parser.add_argument("--" + name, type=lambda p: Path(p).resolve(strict=True), required=True)
    args = parser.parse_args()
    for case in cases(args.cp, args.laddi):
        for denied in (False, True):
            run(args.bridge, *case, denied=denied)
