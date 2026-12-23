"""Single-assignment MCP host for a deployment-pinned local Python worker."""
import importlib.util
import os
from pathlib import Path
import sys

from worker import run_bridge

SCOPE = ("workspaceId", "projectId", "agentId", "alias")


def load_handler(filename):
    path = Path(filename)
    if not path.is_absolute() or path.suffix != ".py":
        raise ValueError("expected an absolute path to a trusted package")
    path = path.resolve(strict=True)
    spec = importlib.util.spec_from_file_location("product_host", path)
    module = importlib.util.module_from_spec(spec)
    sys.path.insert(0, str(path.parent))
    spec.loader.exec_module(module)
    return module.outbound


def assignment(wait, scope):
    if any(not scope.get(k) or wait.get(k) != scope[k] for k in SCOPE):
        raise ValueError("scope")
    data = wait["input"]
    if not isinstance(data, dict) or not wait["taskId"] or not wait["attemptId"]:
        raise ValueError("assignment")
    return dict(workspace_id=scope["workspaceId"], project_id=scope["projectId"],
                agent_id=scope["agentId"], alias=scope["alias"], task_id=wait["taskId"],
                attempt_id=wait["attemptId"], input=data,
                resources=wait.get("resources") or [])


def process(call, scope, handler):
    wait = call("corgi_wait_task", {})
    ids = dict(taskId=wait["taskId"], attemptId=wait["attemptId"])

    def running():
        ack = call("corgi_report_progress", dict(ids, statusText="working"))
        return ack.get("ok") is True and ack.get("taskId") == ids["taskId"]

    try:
        result = handler(assignment(wait, scope), running)
        if not isinstance(result, dict):
            raise ValueError("invalid result")
        status = "completed"
    except Exception:
        status, result = "failed", {"error": "execution_failed"}
    return call("corgi_complete_task", dict(ids, status=status, output=result))


def main():
    scope = dict(zip(SCOPE, (os.environ["EXPECTED_" + field]
                             for field in ("WORKSPACE_ID", "PROJECT_ID", "AGENT_ID", "ALIAS"))))
    if not all(v.strip() for v in scope.values()):
        raise ValueError("scope")
    env = dict(PATH=os.environ["PATH"], CORGI_AGENT_TOKEN=os.environ.pop("CORGI_AGENT_TOKEN"))
    handler = load_handler(os.environ["HOST_MODULE"])
    command = ["corgi-bridge", "mcp", "--role", "worker", "--max-slots", "1",
               "--gateway-url", os.environ["CORGI_GATEWAY_URL"], "--agent-card", os.environ["AGENT_CARD"]]
    run_bridge(command, env, lambda call: process(call, scope, handler))


if __name__ == "__main__":
    try:
        main()
    except Exception:
        sys.exit("outbound worker failed")
