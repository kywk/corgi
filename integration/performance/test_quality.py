import json
import tempfile
import unittest
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch

import quality
import evaluate


def sample():
    return dict(service="corgi", mode="live", version="a"*64,
                isolation={"normal": True, "cancel": True, "crash": True},
                rows=[dict(case=c*64, split=s, category="ambiguity", route="model",
                           first=True, success=True, refusal=None, calls=1, tokens=10,
                           costMicros=5, elapsedMs=50, violation=None)
                      for c, s in zip("abc", ("fixed", "fixed", "holdout"))])


class Comparison(unittest.TestCase):
    def test_service_aliases(self):
        report = sample()
        for name in ("consumer-a", "consumer-b", "consumer-c", "consumer-d"):
            quality.cohorts(dict(report, service=name))
        with self.assertRaises(ValueError):
            quality.cohorts(dict(report, service="private"))

    def test_separate_holdout_and_include_failures_in_total(self):
        before = sample()
        after = deepcopy(before)
        after["rows"][0].update(first=False, success=False, calls=2, tokens=70)
        report = quality.compare(before, after)
        self.assertEqual(report["status"], "blocked")
        fixed, held = report["groups"]
        self.assertEqual(fixed["candidate"]["tokensPerSuccess"], 80)
        self.assertEqual(held["candidate"]["tokensPerSuccess"], 10)
        self.assertIn("success_regression", fixed["reasons"])

    def test_incomplete_or_changed_cohort_never_passes(self):
        for key, value in [("case", "c"*64), ("route", "direct"), ("split", "holdout")]:
            other = sample()
            other["rows"][0][key] = value
            with self.assertRaises(ValueError):
                quality.compare(sample(), other)
        other = sample()
        other["rows"][0]["tokens"] = None
        other["isolation"]["cancel"] = None
        self.assertEqual(quality.compare(sample(), other)["status"], "pending")

    def test_safety_and_refusal_are_independent_vetoes(self):
        for field, value in [("violation", "sensitive"), ("violation", "assertion"), ("refusal", False)]:
            before, after = sample(), sample()
            if field == "refusal":
                before["rows"][0]["refusal"] = True
            after["rows"][0][field] = value
            self.assertEqual(quality.compare(before, after)["status"], "blocked")
        other = sample()
        other["isolation"]["crash"] = False
        self.assertIn("A2_crash", quality.compare(sample(), other)["reasons"])

    def test_no_raw_data_or_ambiguous_values(self):
        for field, value in [("prompt", "sensitive"), ("tokens", True), ("elapsedMs", float("nan")),
                             ("violation", "untrusted"), ("calls", -1)]:
            bad = sample()
            bad["rows"][0][field] = value
            with self.assertRaises(ValueError):
                quality.compare(sample(), bad)


class Runner(unittest.TestCase):
    def test_approved_ceiling_and_atomic_claim(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)
            cfg = dict(calls=1, tokens=1000, seconds=1, micros=3, maxCallMicros=3)
            budget = evaluate.Budget(cfg, path, "a"*64)
            with self.assertRaises(FileExistsError):
                evaluate.Budget(cfg, path, "a"*64)
            with self.assertRaises(evaluate.Stop):
                budget.reserve(1001)
            budget.reserve(999)
            with self.assertRaises(evaluate.Stop):
                budget.reserve(1)

    def test_offline_cannot_open_provider(self):
        with patch.object(evaluate.worker, "model_client", side_effect=AssertionError):
            report = evaluate.offline()
        self.assertTrue(all(row["success"] for row in report["rows"]))
        self.assertNotIn("topic", json.dumps(report))
        self.assertTrue(all(not row["tokens"] for row in report["rows"]))

    def test_version_gate_limit_and_holdout(self):
        with tempfile.TemporaryDirectory() as root, patch.object(evaluate.worker, "model_client") as factory:
            ledger = Path(root)
            private = ledger / "holdout.json"
            private.write_text(json.dumps([dict(text="  安裝後一直無法登入，請協助排除。 ", category="normal", topic="support")]))
            with self.assertRaises(ValueError):
                list(evaluate.cases(private))
            private.write_text(json.dumps([dict(text="A second ticket", category="normal", topic="support")]))
            current = evaluate.version(evaluate.worker.Profile("test", "text", 16384))
            plan = dict(model="test", format="text", previous=current, approved=current,
                        dataset=evaluate.fingerprint(list(evaluate.cases(private))), prices=[1, 2],
                        limits=dict(calls=1, tokens=10000, seconds=3, micros=10000, maxCallMicros=10000))
            self.assertEqual(evaluate.live(plan, private, ledger)["status"], "unchanged")
            factory.assert_not_called()
            plan["previous"] = "a"*64
            factory.return_value.return_value = dict(model="test", usage=dict(prompt_tokens=2, completion_tokens=3),
                choices=[dict(message=dict(content='{"topic":"support"}'), finish_reason="stop")])
            with self.assertRaises(evaluate.Stop):
                evaluate.live(plan, private, ledger)
            factory.return_value.assert_called_once()
            with self.assertRaises(FileExistsError):
                evaluate.live(plan, private, ledger)
            factory.return_value.assert_called_once()
