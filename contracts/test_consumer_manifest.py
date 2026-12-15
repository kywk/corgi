"""uv run --with jsonschema --with pyyaml python contracts/test_consumer_manifest.py"""
import json
import unittest
from decimal import Decimal
from pathlib import Path

import yaml
from jsonschema import Draft202012Validator

ROOT = Path(__file__).resolve().parent
FIXTURES = ROOT.parent / "docs/requirements/consumer-registration/fixtures"
SCHEMA = json.loads((ROOT / "consumer-manifest.schema.json").read_text(), parse_float=Decimal)
VALIDATOR = Draft202012Validator(SCHEMA)
BASE = {"manifestVersion": "1.0", "project": "accounting"}


class ManifestTest(unittest.TestCase):
    def test_examples(self):
        Draft202012Validator.check_schema(SCHEMA)
        first = yaml.safe_load((FIXTURES / "first.yaml").read_text())
        export = json.loads((FIXTURES / "export.json").read_text())
        for doc in (first, export, export | {"namespace": "erp", "skills": first["skills"]}):
            VALIDATOR.validate(doc)

    def reject(self, **fields):
        self.assertFalse(VALIDATOR.is_valid(BASE | fields), str(fields)[:120])

    def test_closed_fields(self):
        for fields in (dict(project={"slug": "abc"}), dict(project="prj_bad"),
                       dict(accessClient="erp"), dict(manifestVersion=1), dict(apiKey=""),
                       dict(agents=None), dict(namespace="system.auth"), dict(namespace="platform"),
                       dict(namespace="corgi"), dict(namespace="erp..app")):
            self.reject(**fields)
        for resource in (dict(content=None), dict(content="a", file="a"), {},
                         dict(file="../b"), dict(file="https://example.invalid/a"),
                         dict(file="/b"), dict(file="C:\\b"), dict(script="a"),
                         dict(content="a", version="^1.2.3"), dict(content="a" * 32769)):
            self.reject(namespace="erp", skills=[dict(name="a", **resource)])
        self.reject(skills=[dict(name="a", content="a")])
        VALIDATOR.validate(BASE | dict(namespace="erp.ui", skills=[
            dict(name="a", file="./skills/check.md", version="0.1.2"),
            dict(name="b", content="a" * 32768)]))

    def test_agent(self):
        pin = dict(bindingId="bind_a", bindingRevision=1)
        for fields in (dict(bindingId="bind_a"), dict(bindingRevision=1),
                       pin | dict(preferredAgent="a"), pin | dict(bindingRevision=0),
                       dict(required=None), dict(execute=True), dict(requiredTools=["a", "a"]),
                       dict(inputSchema={"default": Decimal("0.0000001")}),
                       dict(outputSchema={"const": -9007199254740992})):
            self.reject(agents=[dict(name="a", **fields)])
        self.reject(agents=[dict(name="erp.a")])
        VALIDATOR.validate(BASE | dict(agents=[dict(name="a", **pin, inputSchema={
            "examples": [None, Decimal("-0.000001"), 9007199254740991]})]))

    def test_refs(self):
        for condition in (dict(version="^1.2.3"), dict(version="0.0.0"), dict(revision=1)):
            VALIDATOR.validate(BASE | dict(agents=[dict(name="a", requiredSkills=[
                "erp.read", dict(name="platform.docs.check", **condition)])]))
        for condition in (dict(version="1.2"), dict(version="01.2.3"), dict(version="~1.2.3"),
                          dict(version="1.2.3", revision=1), dict(revision=0),
                          dict(revision=1.5), dict(revision=True)):
            self.reject(agents=[dict(name="a", harnesses=[dict(name="erp.check", **condition)])])
        self.reject(agents=[dict(name="a", optionalSkills=["missing-prefix"])])

    def test_limits(self):
        for key, limit in (("agents", 100), ("skills", 200), ("harnesses", 50)):
            extra = {} if key == "agents" else {"content": "a"}
            items = [dict(name=f"a{i}", **extra) for i in range(limit + 1)]
            VALIDATOR.validate(BASE | {"namespace": "erp", key: items[:-1]})
            self.reject(namespace="erp", **{key: items})


if __name__ == "__main__":
    unittest.main()
