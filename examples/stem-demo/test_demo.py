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
    def setUp(self):
        with tempfile.TemporaryDirectory() as folder:
            Path(folder, "project.key").write_text("example-key")
            env = {"STEM_STATE_DIR": folder, "STEM_A2A_URL": "https://gateway.example.invalid/site/v1/projects/stem-demo/agents/tutor/http/"}
            with patch.dict(os.environ, env, clear=True):
                server = runpy.run_path(str(Path(__file__).parent / "site" / "server.py"))
        self.app = object.__new__(server["Classroom"])
        self.app.reply = Mock()
        self.app.headers = Mock()
        self.app.headers.get_content_type.return_value = "application/json"
        self.app.user = Mock(return_value="visitor")
        self.conn = Mock()
        self.ns = server["gateway"].__globals__
        self.ns["HTTPSConnection"] = Mock(return_value=self.conn)
        self.task = {"id": "t", "contextId": "c", "status": {"state": "TASK_STATE_WORKING"}}

    def call(self, path, response, data=None):
        app = self.app
        app.path = "/api/lessons" + path
        app.command = "GET" if data is None else "POST"
        body = json.dumps(data).encode()
        app.headers.get.side_effect = {"Origin": self.ns["ORIGIN"], "Content-Length": str(len(body))}.get
        app.rfile = io.BytesIO(body)
        stream = io.BytesIO(json.dumps(response).encode())
        stream.status = 200
        self.conn.getresponse.return_value = stream
        app.reply.reset_mock()
        getattr(app, "do_" + app.command)()
        return app.reply.call_args.args

    def test_immediate_followup_cancel_and_owner(self):
        request = {"question": " 1 + 1 ", "request_id": "a" * 36}
        self.task["status"]["state"] = "TASK_STATE_INPUT_REQUIRED"
        code, result = self.call("", {"task": self.task}, request)
        self.assertEqual((code, result["status"]), (200, "input_required"))
        path = "/" + result["lesson"]
        method, url, body, headers = self.conn.request.call_args.args
        self.assertEqual((method, url), ("POST", "/site/v1/projects/stem-demo/agents/tutor/http/message:send"))
        self.assertEqual(headers, {"Authorization": "Bearer example-key", "A2A-Version": "1.0",
                                   "Content-Type": "application/a2a+json", "Accept": "application/a2a+json"})
        sent = json.loads(body)
        first = sent["message"]["messageId"]
        self.assertEqual(sent, {"message": {"messageId": first, "role": "ROLE_USER",
                                            "parts": [{"data": {"question": "1 + 1"}}]},
                                "configuration": {"returnImmediately": True}})
        self.app.user.return_value = "other"
        self.assertEqual(self.call(path, self.task)[0], 404)
        self.assertEqual(self.call(path + "/cancel", self.task, {})[0], 404)
        self.conn.request.assert_called_once()
        self.app.user.return_value = "visitor"
        self.task["status"]["state"] = "TASK_STATE_WORKING"
        self.call(path + "/reply", {"task": self.task}, {"question": "十進位", "request_id": "b" * 36})
        followup = json.loads(self.conn.request.call_args.args[2])["message"]
        self.assertNotEqual(first, followup["messageId"])
        self.assertEqual((followup["taskId"], followup["contextId"]), ("t", "c"))
        self.assertEqual(self.call(path + "/cancel", self.task, {}), (200, {"status": "working"}))
        self.assertEqual(self.conn.request.call_args.args[:2], ("POST", "/site/v1/projects/stem-demo/agents/tutor/http/tasks/t:cancel"))
        self.task["status"]["state"] = "TASK_STATE_CANCELED"
        self.assertEqual(self.call(path, self.task), (200, {"status": "canceled"}))

    def test_wait_retry_keeps_message_id(self):
        self.ns["MODE"] = "wait"
        request = {"question": "1+1", "request_id": "d" * 36}
        done = dict(self.task, status={"state": "TASK_STATE_COMPLETED"},
                    artifacts=[{"artifactId": "answer", "parts": [{"text": "2"}]}])
        self.assertEqual(self.call("", {}, request)[0], 502)
        code, out = self.call("", {"task": done}, request)
        self.assertEqual((code, out["answer"]), (200, "2"))
        first, retry = self.conn.request.call_args_list
        self.assertEqual(first.args, retry.args)
        self.assertNotIn("configuration", json.loads(first.args[2]))

    def test_stream_reads_validated_snapshot(self):
        stream = io.BytesIO(("data: " + json.dumps({"task": self.task}) + "\n\n"
                             'data: {"statusUpdate":{"status":{"state":"TASK_STATE_COMPLETED"}}}\n\n').encode())
        stream.status = 200
        stream.headers = Mock()
        stream.headers.get_content_type.return_value = "text/event-stream"
        done = dict(self.task, status={"state": "TASK_STATE_COMPLETED"}, history=["private"],
                    artifacts=[{"artifactId": "answer", "parts": [{"data": {"answer": "2"}}]}])
        snapshot = io.BytesIO(json.dumps(done).encode())
        snapshot.status = 200
        self.conn.getresponse.side_effect = [stream, snapshot]
        self.ns["MODE"] = "stream"
        code, out = self.call("", None, {"question": "1+1", "request_id": "c" * 36})
        self.assertEqual(code, 200)
        self.assertEqual(out, {"lesson": out["lesson"], "status": "completed", "answer": "2"})
        first, second = self.conn.request.call_args_list
        self.assertEqual(first.args[1], "/site/v1/projects/stem-demo/agents/tutor/http/message:stream")
        self.assertEqual(first.args[3]["Accept"], "text/event-stream")
        self.assertEqual(second.args[:2], ("GET", "/site/v1/projects/stem-demo/agents/tutor/http/tasks/t"))


class OpenCodeManifest(unittest.TestCase):
    def assignment(self):
        def entry(text, source):
            return {"source": source, "content_format": "text/plain", "text_body": text}

        return {
            "attempt_id": "attempt-example", "task_id": "task-example",
            "workspace_id": "classroom", "project_id": "prj_00000000-0000-4000-8000-000000000001", "agent_id": "tutor", "input": {"question": "1 + 1"},
            "agent_resources": {
                "manifest_version": 2, "manifest_sha256": "a" * 64, "policy_snapshot_digest": "b" * 64,
                "instruction_layers": [
                    {"layer": "platform_required", "entries": [entry("platform instruction", "platform_resource")]},
                    {"layer": "standard", "entries": [entry("first rule", "manual_harness"), entry("second rule", "manual_skill")]},
                ],
                "result_mode": "gateway_verified",
            },
        }

    def test_load_receipt_precedes_inference_and_preserves_instruction_layers(self):
        task = self.assignment()
        task["output_required"] = True
        task["resume_input"] = {"question": "十進位"}
        calls = []

        def tool(name, **args):
            calls.append((name, args))
            return {"claim": {"assignment": task}, "status": {"status": "running"}}.get(name, {})

        def infer(executable, model, role, system, prompt):
            calls.append((role, (system, prompt)))
            return "synthetic answer"

        argv = ["host.py", "example/worker", "--manager-model", "example/planner",
                "--workspace-id", "classroom", "--project-id", task["project_id"], "--agent-id", "tutor"]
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
            self.assertIn("十進位", prompt)
        self.assertEqual(calls[-1][1]["status"], "succeeded")
        self.assertEqual(json.loads(calls[-1][1]["output"]), {"answer": "synthetic answer"})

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
