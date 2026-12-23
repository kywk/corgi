import json
import unittest
from dataclasses import replace

import worker


class HostTest(unittest.TestCase):
    def setUp(self):
        self.profile = worker.Profile("model-v1", "schema", 2048)

    def test_capabilities_share_validation_and_do_not_retry_rejections(self):
        for mode in ("schema", "text"):
            profile = replace(self.profile, mode=mode)
            calls = []

            def invoke(body):
                calls.append(json.loads(body))
                return {"model": profile.model, "choices": [{"finish_reason": "stop", "message": {
                    "content": '{"topic":"support","tool":"private"}'}}]}

            with self.assertRaises(ValueError):
                worker.classify(profile, "問題", invoke)
            self.assertEqual(len(calls), 1)
            self.assertEqual("response_format" in calls[0], mode == "schema")
            self.assertNotIn("tools", calls[0])

    def test_final_byte_budget_and_version(self):
        size = len(worker.request(self.profile, "中文"))
        p = replace(self.profile, limit=size)
        self.assertEqual(size, len(worker.request(p, "中文")))
        with self.assertRaises(ValueError):
            worker.classify(p, "中文!", self.fail)
        with self.assertRaises(ValueError):
            worker.classify(p, "中文", lambda _: {"model": "other"})

    def test_only_valid_output_completes(self):
        def call(method, args):
            if method == "corgi_wait_task":
                return {"taskId": "synthetic", "attemptId": "first", "input": {"text": "測試"}}
            self.assertEqual(method, "corgi_complete_task")
            return args

        for raw, status in [('{"topic":"support"}', "completed"), ('{"topic":"support","topic":"other"}', "failed")]:
            def invoke(body):
                return {"model": "model-v1", "choices": [{"finish_reason": "stop", "message": {"content": raw}}]}

            result = worker.once(call, self.profile, invoke)
            self.assertEqual(result["status"], status)
            self.assertEqual(result["taskId"], "synthetic")

    def test_mounted_resources_reach_the_model_and_count_toward_the_limit(self):
        sent = []

        def call(method, args):
            if method == "corgi_wait_task":
                return {"taskId": "t", "attemptId": "a", "input": {"text": "測試"},
                        "resources": [{"text": "規則"}, {"text": "方法"}]}
            return args

        def invoke(body):
            sent.append(json.loads(body)["messages"])
            return {"model": "model-v1", "choices": [{"finish_reason": "stop", "message": {"content": '{"topic":"other"}'}}]}

        self.assertEqual(worker.once(call, self.profile, invoke)["status"], "completed")
        self.assertEqual(sent[0][0]["content"], worker.INSTRUCTION + "\n\n規則\n\n方法")
        self.assertEqual(sent[0][1]["content"], "測試")
        with self.assertRaises(ValueError):
            worker.request(self.profile, "測試", ["x" * self.profile.limit])

    def test_scope_before_product_code_and_attempt_fencing(self):
        import dispatch
        scope = dict(workspaceId="w", projectId="p", agentId="a", alias="demo")
        task = dict(scope, taskId="t", attemptId="current", input={"text": "ask"}, resources=[{"text": "規則"}])

        def call(tool, args):
            if tool == "corgi_wait_task":
                return task
            self.assertEqual((args["taskId"], args["attemptId"]), ("t", "current"))
            if tool == "corgi_report_progress":
                return dict(ok=True, taskId="t")
            return args

        def invoke(data, running):
            return dict(active=running(), project=data["project_id"], resources=data["resources"])

        result = dispatch.process(call, scope, invoke)
        self.assertEqual(result["output"], dict(active=True, project="p", resources=[{"text": "規則"}]))
        for key in scope:
            denied = dispatch.process(call, dict(scope, **{key: "other"}), invoke)
            self.assertEqual(denied["status"], "failed")
