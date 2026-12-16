"""Run one scoped classroom assignment through OpenCode."""

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time


def infer(opencode, model, role, system, prompt):
    # Use a private server with the workstation credentials, an empty working directory and a text-only agent.
    with tempfile.TemporaryDirectory(prefix="corgi-model-") as folder:
        env = {key: os.environ[key] for key in ("HOME", "PATH", "LANG", "TMPDIR") if key in os.environ}
        env.setdefault("HOME", str(Path.home()))
        profile = {"agents": {"classroom": {
            "mode": "primary", "description": "Classroom text response", "system": system,
            "permissions": [{"action": "*", "resource": "*", "effect": "deny"}],
        }}}
        (Path(folder) / "opencode.json").write_text(json.dumps(profile))
        args = [opencode, "run", "--standalone", "--agent", "classroom", "--archived", "--model", model,
                "--format", "json", "--title", "Corgi classroom " + role]
        # Keep the assignment out of argv and process listings.
        run = subprocess.run(args, input=prompt, text=True, capture_output=True, cwd=folder, env=env, timeout=180)
        pieces = []
        for line in run.stdout.splitlines():
            try:
                event = json.loads(line)
            except ValueError:
                continue
            part = event.get("part", {})
            if event.get("type") == "text" and isinstance(part.get("text"), str):
                pieces.append(part["text"])
            if event.get("type") == "error":
                code = event.get("error", {}).get("type", "unknown")
                raise RuntimeError("model_error_" + str(code))
        answer = "\n".join(pieces).strip()
        if run.returncode or not answer:
            raise RuntimeError("model_empty_or_failed")
        return answer


class Bridge:
    def __init__(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect(os.environ["CORGI_WORKER_ATTACH"])
        self.stream = self.sock.makefile("rb")
        self.seq = 0
        self.rpc("initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                "clientInfo": {"name": "classroom-opencode", "version": "1"}})
        self.sock.sendall(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')

    def rpc(self, method, params):
        self.seq += 1
        data = dict(jsonrpc="2.0", id=self.seq, method=method, params=params)
        self.sock.sendall(json.dumps(data).encode() + b"\n")
        reply = json.loads(self.stream.readline())
        return reply["result"]

    def tool(self, name, **args):
        while True:
            result = self.rpc("tools/call", {"name": "corgi_worker_" + name, "arguments": args})
            content = result["structuredContent"]
            if not result.get("isError"):
                return content
            if not content.get("retryable"):
                raise RuntimeError("bridge_" + name + "_" + str(content.get("code", "unknown")))
            time.sleep(2)


def record(task, role, model, status):
    # Log only operational metadata in the host's private working directory.
    entry = dict(at=datetime.now(timezone.utc).isoformat(), task=task, role=role, model=model, status=status)
    with open("activity.jsonl", "a", encoding="utf-8") as log:
        print(json.dumps(entry), file=log)


def load_instructions(bridge, task):
    manifest = task["agent_resources"]
    report = dict(attempt_id=task["attempt_id"], event_id="classroom-load",
                  manifest_sha256=manifest["manifest_sha256"], policy_snapshot_digest=manifest["policy_snapshot_digest"])
    try:
        layers = manifest["instruction_layers"]
        if manifest["manifest_version"] != 2 or [layer["layer"] for layer in layers] != ["platform_required", "standard"]:
            raise ValueError("unsupported_manifest")
        if (task.get("tools") or task.get("package_entrypoints")
                or manifest["result_mode"] != "gateway_verified"):
            raise ValueError("unsupported_resource")
        texts = []
        for layer in layers:
            entries = layer["entries"]
            if any(entry.get("package") or entry["content_format"] != "text/plain" for entry in entries):
                raise ValueError("unsupported_resource")
            texts.append("\n\n".join(f'{entry["source"]}:\n{entry["text_body"]}' for entry in entries))
    except (KeyError, TypeError, ValueError):
        bridge.tool("resources_loaded", **report, status="failed", error_code="load_failed")
        raise
    bridge.tool("resources_loaded", **report, status="loaded")
    return texts


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("worker_model", help="OpenCode model for the answer")
    parser.add_argument("--manager-model", required=True, help="OpenCode model for the lesson plan")
    parser.add_argument("--project-id", required=True)
    parser.add_argument("--workspace-id", required=True)
    parser.add_argument("--agent-id", action="append", required=True, help="Allowed Agent ID. May be repeated.")
    parser.add_argument("--opencode", default="opencode", help="Executable name or absolute path")
    config = parser.parse_args()

    bridge = Bridge()
    bridge.tool("check_in", agent_resource_capabilities={
        "manifest_versions": [2], "content_formats": ["text/plain"],
        "max_resolved_text_bytes": 131072, "runtime_capabilities": ["layered_load", "gateway_verified_finish"],
    })
    claim = bridge.tool("claim")
    if claim.get("status") == "empty":
        return
    task = claim["assignment"]
    attempt, task_id = task["attempt_id"], task["task_id"]
    try:
        scope = (task["project_id"], task["workspace_id"])
        if scope != (config.project_id, config.workspace_id) or task["agent_id"] not in config.agent_id:
            raise ValueError("wrong_scope")
        if bridge.tool("status", attempt_id=attempt)["status"] != "running":
            bridge.tool("finish", attempt_id=attempt, status="cancelled")
            return

        platform, project = load_instructions(bridge, task)
        system = "在國高中數理教室中工作。遵守下列平台指示。\n" + platform
        question = json.dumps(task["input"], ensure_ascii=False)
        context = "Project 教學指示：\n" + project + "\n學生輸入 JSON：\n" + question
        if task.get("resume_input") is not None:
            context += "\n學生補充 JSON：\n" + json.dumps(task["resume_input"], ensure_ascii=False)
        plan = infer(config.opencode, config.manager_model, "manager", system,
                     context + "\n為負責回答的老師整理簡短教學步驟，只輸出要點。")
        record(task_id, "manager", config.manager_model, "answered")
        if bridge.tool("status", attempt_id=attempt)["status"] != "running":
            bridge.tool("finish", attempt_id=attempt, status="cancelled")
            return

        answer = infer(config.opencode, config.worker_model, "worker", system,
                       context + "\n下列為教學助理建議，請自行核對。\n" + plan +
                       "\n請直接以繁體中文回答學生。")
        record(task_id, "worker", config.worker_model, "answered")
        if bridge.tool("status", attempt_id=attempt)["status"] == "running":
            output = json.dumps({"answer": answer}, ensure_ascii=False) if task.get("output_required") else answer
            bridge.tool("finish", attempt_id=attempt, status="succeeded", output=output)
        else:
            bridge.tool("finish", attempt_id=attempt, status="cancelled")
    except Exception as exc:
        diagnostic = type(exc).__name__
        if isinstance(exc, (RuntimeError, ValueError)):
            diagnostic += ":" + str(exc)[:80]
        record(task_id, "host", config.worker_model, diagnostic)
        if bridge.tool("status", attempt_id=attempt)["status"] == "running":
            bridge.tool("finish", attempt_id=attempt, status="failed")
        raise


if __name__ == "__main__":
    main()
