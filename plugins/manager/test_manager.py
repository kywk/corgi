import unittest
from types import SimpleNamespace
from unittest.mock import patch
from io import BytesIO

from manager import Manager, WorkerPool


class ManagerTest(unittest.TestCase):
    def setUp(self):
        self.manager = object.__new__(Manager)
        self.manager.server = SimpleNamespace(
            config=dict(manager_id="a", revision=2, models=["approved", "another"], chat_url="https://example.test/chat"),
            slots=WorkerPool(1), upstream_headers={})
        self.params = dict(manager_id="a", revision=2, request={"model": "approved"})

    def test_catalog_and_boundaries(self):
        self.assertEqual(self.manager.dispatch("corgi/models/list", self.params)["models"], ["approved", "another"])
        for change in ({"manager_id": "b"}, {"revision": 1}, {"request": {"model": "other"}}):
            with self.assertRaises(ValueError):
                self.manager.dispatch("corgi/models/chat", {**self.params, **change})

    def test_capacity_and_release(self):
        self.manager.server.slots.acquire()
        catalog = self.manager.dispatch("corgi/models/list", self.params)
        self.assertEqual((catalog["max_workers"], catalog["busy_workers"]), (1, 1))
        with self.assertRaises(RuntimeError):
            self.manager.dispatch("corgi/models/chat", self.params)
        self.manager.server.slots.release()
        with patch("manager.urllib.request.build_opener") as opener:
            opener.return_value.open.side_effect = [OSError(), BytesIO(b'{"choices":[],"usage":{}}')]
            with self.assertRaises(OSError):
                self.manager.dispatch("corgi/models/chat", self.params)
            result = self.manager.dispatch("corgi/models/chat", self.params)
            self.assertIn("usage", result["response"])
