"""CR01 fixture checks. Requires PyYAML. No Gateway or database."""
import itertools
import json
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parent


def load(name):
    return json.loads((ROOT / name).read_text(encoding="utf-8"))


def compact(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=True).encode()


LIMITS = load("checks.json")["limits"]


def maximum_manifest():
    # Fixed-width names keep the length stable. All agent defaults are explicit.
    doc = dict(manifestVersion="1.0", project="accounting", namespace="erp")
    for key in ("agents", "skills", "harnesses"):
        attrs = dict(required=True) if key == "agents" else dict(content="a")
        doc[key] = [dict(name=f"item-{i:03}", **attrs) for i in range(LIMITS[key][0])]
    remaining = LIMITS["manifestBytes"][0] - len(compact(doc))
    for skill in doc["skills"]:
        added = min(remaining, LIMITS["contentBytes"][0] - 1)
        skill["content"] += "a" * added
        remaining -= added
    return doc


class Fixtures(unittest.TestCase):
    def test_yaml_and_file(self):
        first = yaml.safe_load((ROOT / "first.yaml").read_text(encoding="utf-8"))
        self.assertEqual(first, load("first.json"))
        self.assertEqual((3, 5), (len(first["agents"]), len(first["skills"])))
        skill = first["skills"][1]
        skill.pop("content")
        skill["file"] = "skills/check.md"
        path = (ROOT / skill.pop("file")).resolve(strict=True)
        self.assertEqual(path.parent, ROOT / "skills")
        skill["content"] = path.read_bytes().decode()
        self.assertEqual(first, load("first.json"))

    def test_maximum(self):
        doc = maximum_manifest()
        self.assertEqual(len(compact(doc)), 2 ** 21)
        for key in ("agents", "skills", "harnesses"):
            self.assertEqual(len(doc[key]), LIMITS[key][0])
            self.assertEqual(len(doc[key]) + 1, LIMITS[key][1])
        maximum = max(len(r["content"].encode()) for r in doc["skills"])
        self.assertEqual(maximum, 32768)
        doc["skills"][-1]["content"] += "a"
        self.assertEqual(len(compact(doc)), LIMITS["manifestBytes"][1])
        body = "票" * 10922 + "ab"
        self.assertEqual([len(s.encode()) for s in (body, body + "a")], LIMITS["contentBytes"])

    def test_competing_versions(self):
        vectors = {v["id"]: v for v in load("cases.json")["vectors"]}
        case = load("competition.json")
        for order in itertools.permutations(case["submissions"]):
            labels = {}
            for item in order:
                for _ in range(item["copies"]):
                    labels.setdefault(item["version"], set()).add(vectors[item["vector"]]["hash"])
            self.assertEqual(len(set.union(*labels.values())), case["uniqueRevisions"])
            self.assertEqual(sorted(k for k, v in labels.items() if len(v) > 1), case["ambiguousVersions"])


if __name__ == "__main__":
    unittest.main()
