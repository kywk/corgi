import unittest

import verify


class WorkspaceKeys(unittest.TestCase):
    def test_environments(self):
        body = "A" * 43
        suffix = body + "_" + verify.checksum(body)
        for prefix in ("corgi_test_", "corgi_live_"):
            self.assertTrue(verify.valid_v2(prefix + suffix))
            self.assertFalse(verify.valid_v2(prefix + suffix[:-1]))
        self.assertFalse(verify.valid_v2("corgi_other_" + suffix))
