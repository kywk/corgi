import os
import unittest
from unittest.mock import patch

import host


class ProjectRoutes(unittest.TestCase):
    @patch.dict(os.environ, GATEWAY_TOKEN="sample", GATEWAY_URL="https://gateway.example/site/",
                GATEWAY_PROJECT="reports")
    @patch("urllib.request.build_opener")
    def test_project(self, opener):
        opener.return_value.open.return_value.__enter__.return_value.read.return_value = b"{}"
        for path in ("", "/run", "/run/dispatch", "/run/cancel", "/run/reports"):
            host.request(path, None if path == "/run" else {})
            req = opener.return_value.open.call_args.args[0]
            self.assertEqual(req.full_url, "https://gateway.example/site/v1/projects/reports/linear-runs" + path)
            self.assertEqual(req.get_header("Authorization"), "Bearer sample")
        opener.reset_mock()
        for project in ("", "..", "a/b", "bad?query"):
            os.environ["GATEWAY_PROJECT"] = project
            with self.assertRaises(ValueError):
                host.request("")
        opener.assert_not_called()

    def test_version_conflict_stops_dispatch(self):
        from urllib.error import HTTPError
        from unittest.mock import Mock

        call = Mock(side_effect=HTTPError("https://gateway.example", 409, "version_mismatch", {}, None))
        with self.assertRaises(HTTPError) as failure:
            host.advance({"run_id": "run", "status": "ready", "node_id": "summary"}, call)
        self.assertEqual(failure.exception.code, 409)
        call.assert_called_once_with("/run/dispatch", {"node_id": "summary"})
