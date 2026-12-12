"""Offline check of the I5 host against the frozen handoff fixture."""
import json
from pathlib import Path
import runpy
import unittest

ROOT = Path(__file__).resolve().parents[1]
advance = runpy.run_path(ROOT / "examples/linear-workflow/host.py")["advance"]


class LinearHost(unittest.TestCase):
    def test_stop_at_review_and_resume(self):
        fixture = ROOT / "contracts/fixtures/linear-workflow/save.json"
        nodes = json.loads(fixture.read_text())["graph"]["nodes"]
        calls = []

        def state(index, status):
            return {"run_id": "example", "node_id": nodes[index]["id"], "status": status}

        replies = iter([state(1, "running"), state(2, "waiting_approval"),
                        state(3, "running"), state(4, "succeeded")])

        def call(path, body=None):
            calls.append((path, body))
            return next(replies)

        for index, status in ((1, "waiting_approval"), (3, "succeeded")):
            run = advance(state(index, "ready"), call, lambda _: None)
            self.assertEqual(run["status"], status)
        self.assertEqual(calls, [
            ("/example/dispatch", {"node_id": "summary"}), ("/example", None),
            ("/example/dispatch", {"node_id": "draft"}), ("/example", None),
        ])
        for status in ("reconciliation_required", "expired", "cancelled", "failed"):
            self.assertEqual(advance(state(3, status), call)["status"], status)


if __name__ == "__main__":
    unittest.main()
