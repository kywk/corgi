"""Cross-check the released CR00 schema and CR01 SDK inputs together.

Run with uv run --with jsonschema --with pyyaml python contracts/test_registration_bundle.py
"""
import hashlib
import json
import runpy
import unittest
from decimal import Decimal
from pathlib import Path

from jsonschema import Draft202012Validator

ROOT = Path(__file__).resolve().parents[1]
DATA = ROOT / "integration/testdata/consumer-registration"
DESIGN = ROOT / "docs/requirements/consumer-registration"


def load(path):
    return json.loads(path.read_text(), parse_float=Decimal)


def wire(obj):
    return json.dumps(obj, ensure_ascii=False, separators=(",", ":")).encode()


class RegistrationBundle(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.schema = Draft202012Validator(load(ROOT / "contracts/consumer-manifest.schema.json"))

    def test_shared_examples(self):
        for name in ("first.yaml", "export.json", "hash.json"):
            with self.subTest(name=name):
                self.assertEqual((DATA / name).read_bytes(), (DESIGN / "fixtures" / name).read_bytes())
        hashes = load(DATA / "cases.json")["manifests"]
        for name in ("first.json", "export.json", "development.json"):
            with self.subTest(name=name):
                self.schema.validate(load(DATA / name))
                self.assertIn(hashes[name]["hash"], (DESIGN / "manifest.md").read_text())

    def test_wire_projection(self):
        components = load(ROOT / "contracts/openapi-consumer-registration.json")["components"]

        def validator(name):
            return Draft202012Validator({"components": components, "$ref": "#/components/schemas/" + name})

        def digest(obj):
            return "sha256:" + hashlib.sha256(wire(obj)).hexdigest()

        for record in load(DATA / "cases.json")["manifests"].values():
            # The fixture already contains cr-json-1 bytes in canonical order.
            index = json.loads(record["canonical"])
            self.assertEqual(digest(index), record["hash"])
            index["manifestHash"] = record["hash"]
            for agent in index["agents"]:
                agent["requirementHash"] = digest(agent)
            validator("Register").validate(index)
            index["ref"] = index.pop("project")
            index["source"] = "manifest"
            validator("ProjectRequest").validate(index)

        maximum = runpy.run_path(str(DATA / "verify.py"))["maximum_manifest"]()
        self.schema.validate(maximum)
        selectors = [{"name": a["name"], "requirementHash": digest(a)} for a in maximum["agents"]]
        resources = [{"contentHash": digest({"content": r["content"]}), "kind": kind, "name": "erp." + r["name"]}
                     for kind, key in (("skill", "skills"), ("harness", "harnesses")) for r in maximum[key]]
        index = {"agents": maximum["agents"], "manifestVersion": maximum["manifestVersion"],
                 "project": maximum["project"], "resources": sorted(resources, key=wire)}
        query = {"manifestHash": digest(index), "agents": selectors}
        self.assertGreater(len(wire(query)), 8192)
        validator("Query").validate(query)
        self.assertFalse(validator("Query").is_valid(query | {"agents": selectors + [selectors[0]]}))
        self.assertFalse(validator("Query").is_valid(query | {"agents": maximum["agents"]}))

    def test_cli_outputs(self):
        samples = (DESIGN / "sdk.md").read_text().split("```json\n")[1:]
        register, wait = [json.loads(sample.split("```")[0]) for sample in samples]
        self.assertEqual((register["command"], register["ok"], register["code"]),
                         ("manifest register", True, "submitted"))
        self.assertEqual((wait["command"], wait["ok"], wait["code"]), ("agent wait", False, "timeout"))
        self.assertEqual(register["items"], wait["items"])
        self.assertEqual(wait["items"][0]["status"], "pending_review")


if __name__ == "__main__":
    unittest.main()
