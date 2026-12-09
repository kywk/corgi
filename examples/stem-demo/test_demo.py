"""Verify classroom HTTP submission and OpenCode manifest loading with local fixtures."""

import io
import json
import os
from pathlib import Path
import runpy
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

from opencode import host


class ClassroomSubmission(unittest.TestCase):
    def classroom(self):
        with tempfile.TemporaryDirectory() as folder:
            Path(folder, "project.key").write_text("example-key")
            env = {"STEM_STATE_DIR": folder, "GATEWAY_URL": "https://gateway.example.invalid"}
            with patch.dict(os.environ, env, clear=True):
                server = runpy.run_path(str(Path(__file__).parent / "site" / "server.py"))
        classroom = object.__new__(server["Classroom"])
        classroom.reply = Mock()
        return classroom, server

    def test_discovery_and_submission_share_the_visitor_identity(self):
        classroom, server = self.classroom()
        body = json.dumps({"question": " 1 + 1 ", "request_id": "00000000-0000-0000-0000-000000000001"}).encode()
        classroom.path = "/api/tasks"
        classroom.headers = Mock()
        classroom.headers.get.side_effect = {
            "Origin": server["ORIGIN"], "Content-Length": str(len(body)), "Cookie": "",
        }.get
        classroom.headers.get_content_type.return_value = "application/json"
        classroom.rfile = io.BytesIO(body)
        target = {"type": "agent", "id": server["AGENT_ID"]}
        response = Mock()
        response.__enter__ = Mock(side_effect=[io.StringIO(json.dumps({"targets": [target]})), io.StringIO('{"task_id":"task-example"}')])
        response.__exit__ = Mock(return_value=False)
        with patch.dict(classroom.gateway.__globals__, {"urlopen": Mock(return_value=response)}) as namespace:
            classroom.do_POST()
            discovery, submission = [call.args[0] for call in namespace["urlopen"].call_args_list]

        self.assertEqual(discovery.full_url, "https://gateway.example.invalid/v1/targets")
        self.assertEqual(submission.full_url, "https://gateway.example.invalid/v1/tasks")
        self.assertEqual(discovery.headers["X-gateway-user-id"], submission.headers["X-gateway-user-id"])
        self.assertEqual(discovery.headers["Authorization"], submission.headers["Authorization"])
        self.assertEqual(json.loads(submission.data), {
            "target": target, "input": {"question": "1 + 1"}, "idempotency_key": "00000000-0000-0000-0000-000000000001",
        })
        classroom.reply.assert_called_once_with(202, {"task_id": "task-example"})

    def test_task_status_uses_the_task_envelope(self):
        classroom, _ = self.classroom()
        classroom.path = "/api/tasks/task-example"
        classroom.user = Mock(return_value="example-user")
        classroom.gateway = Mock(return_value={"task": {"status": "queued"}, "dispatch": {}})

        classroom.do_GET()

        classroom.gateway.assert_called_once_with("example-user", "/tasks/task-example")
        classroom.reply.assert_called_once_with(200, {"status": "queued"})


class OpenCodeManifest(unittest.TestCase):
    def assignment(self):
        def entry(text, source):
            return {"source": source, "content_format": "text/plain", "text_body": text}

        return {
            "attempt_id": "attempt-example", "task_id": "task-example",
            "workspace_id": "classroom", "project_id": "stem-demo", "agent_id": "tutor", "input": {"question": "1 + 1"},
            "agent_resources": {
                "manifest_version": 2, "manifest_sha256": "a" * 64, "policy_snapshot_digest": "b" * 64,
                "instruction_layers": [
                    {"layer": "platform_required", "entries": [entry("platform instruction", "platform_resource")]},
                    {"layer": "standard", "entries": [entry("first rule", "manual_harness"), entry("second rule", "manual_skill")]},
                ],
                "result_mode": "host_reference",
            },
        }

    def test_load_receipt_precedes_inference_and_preserves_instruction_layers(self):
        task = self.assignment()
        calls = []

        def tool(name, **args):
            calls.append((name, args))
            return {"claim": {"assignment": task}, "status": {"status": "running"}}.get(name, {})

        def infer(executable, model, role, system, prompt):
            calls.append((role, (system, prompt)))
            return "synthetic answer"

        argv = ["host.py", "example/worker", "--manager-model", "example/planner",
                "--workspace-id", "classroom", "--project-id", "stem-demo", "--agent-id", "tutor"]
        with (patch.object(sys, "argv", argv), patch.object(host, "Bridge", return_value=Mock(tool=tool)),
              patch.object(host, "infer", side_effect=infer), patch.object(host, "record")):
            host.main()

        self.assertEqual([name for name, _ in calls],
                         ["check_in", "claim", "status", "resources_loaded", "manager", "status", "worker", "status", "finish"])
        self.assertEqual(calls[0][1]["agent_resource_capabilities"]["manifest_versions"], [2])
        self.assertEqual(calls[3][1]["status"], "loaded")
        self.assertEqual(calls[3][1]["manifest_sha256"], task["agent_resources"]["manifest_sha256"])
        self.assertEqual(calls[3][1]["policy_snapshot_digest"], task["agent_resources"]["policy_snapshot_digest"])
        for index in (4, 6):
            system, prompt = calls[index][1]
            self.assertIn("platform instruction", system)
            self.assertNotIn("first rule", system)
            self.assertNotIn("platform instruction", prompt)
            self.assertLess(prompt.index("first rule"), prompt.index("second rule"))
            self.assertIn("1 + 1", prompt)
        self.assertEqual(calls[-1][1]["status"], "succeeded")

    def test_unsupported_manifest_reports_failed_load(self):
        task = self.assignment()
        task["agent_resources"]["instruction_layers"].reverse()
        bridge = Mock()
        with self.assertRaises(ValueError):
            host.load_instructions(bridge, task)
        bridge.tool.assert_called_once_with(
            "resources_loaded", attempt_id="attempt-example", event_id="classroom-load",
            manifest_sha256="a" * 64, policy_snapshot_digest="b" * 64, status="failed", error_code="load_failed",
        )


if __name__ == "__main__":
    unittest.main()
