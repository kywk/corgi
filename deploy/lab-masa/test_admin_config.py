"""Check the lab admin configuration against Docker Compose's actual env-file parser."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


DEPLOY = Path(__file__).resolve().parent
CALLBACK = "https://lab-masa.nanshan.com.tw/corgi/v1/admin/session/oidc/callback"
LEGACY_ENV = "GATEWAY_ADMIN_TOKEN=fixture-token\nGATEWAY_ENCRYPTION_KEY=fixture-key\n"


class AdminConfigTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.config = self.root / "admin-config.json"
        # Redirect the deployed Compose file's env_file path to the fixture.
        compose = (DEPLOY / "compose.yml").read_text(encoding="utf-8")
        (self.root / "compose.yml").write_text(
            compose.replace("/nfs/src/corgi/secrets/service.env", "./service.env"), encoding="utf-8"
        )

    def render(self):
        return subprocess.run(
            [sys.executable, str(DEPLOY / "render_admin_config.py"), str(self.config)],
            check=False, capture_output=True, text=True,
        )

    def compose_env(self, database):
        rendered = self.render()
        self.assertEqual(rendered.returncode, 0, rendered.stderr)
        (self.root / "service.env").write_text(
            rendered.stdout + LEGACY_ENV + f"GATEWAY_DATABASE_URL={database}\n", encoding="utf-8"
        )
        compose = subprocess.run(
            ["docker", "compose", "-f", "compose.yml", "config", "--format", "json"], cwd=self.root,
            env={**os.environ, "CORGI_RELEASE": "lab-0123456789ab", "OIDC_FIXTURE": "interpolated"},
            check=True, capture_output=True, text=True,
        )
        return json.loads(compose.stdout)["services"]["corgi"]["environment"]

    def test_rebuild_preserves_named_config_and_legacy_token(self):
        config = {"base_path": "/corgi", "oidc": {
            "issuer": "https://issuer.example.invalid/realms/test",
            "client_id": "corgi-test",
            "client_secret": "fixture ${OIDC_FIXTURE} $$ # \\'\"\\n\n設定 ",
            "redirect_url": CALLBACK,
            "group_grants": {"test-admin": [{"role": "platform_admin", "scope": {}}]},
        }}
        source = json.dumps(config, indent=2, ensure_ascii=False)
        self.config.write_text(source, encoding="utf-8")
        for database in ("postgres://fixture/first", "postgres://fixture/second"):
            with self.subTest(database=database):
                env = self.compose_env(database)
                self.assertEqual(json.loads(env["GATEWAY_ADMIN_CONFIG"]), config)
                self.assertEqual(env["GATEWAY_DATABASE_URL"], database)
                self.assertEqual(env["GATEWAY_ADMIN_TOKEN"], "fixture-token")
                self.assertEqual(env["GATEWAY_ENCRYPTION_KEY"], "fixture-key")
        self.assertEqual(self.config.read_text(encoding="utf-8"), source)

    def test_missing_config_keeps_legacy_login(self):
        env = self.compose_env("postgres://fixture/first")
        self.assertNotIn("GATEWAY_ADMIN_CONFIG", env)
        self.assertEqual(env["GATEWAY_ADMIN_TOKEN"], "fixture-token")

    def test_bad_config_fails_without_printing_values(self):
        marker = "fixture-sensitive-value"
        for source in (
            "",
            '{"oidc": "' + marker + '"',
            json.dumps([marker]),
            json.dumps({"base_path": marker}),
            json.dumps({"oidc": {"redirect_url": "https://example.invalid/" + marker}}),
        ):
            with self.subTest(case=source):
                self.config.write_text(source, encoding="utf-8")
                rendered = self.render()
                self.assertNotEqual(rendered.returncode, 0)
                self.assertEqual(rendered.stdout, "")
                self.assertNotIn(marker, rendered.stderr)


if __name__ == "__main__":
    unittest.main()
