import json
import subprocess
import sys
import unittest
from pathlib import Path

import replay


def row(i=1, **changes):
    return dict({"schema": 1, "service": "consumer-a", "version": "abcdef0",
                 "trace": f"{i:08x}", "group": "warm", "outcome": "ok",
                 "elapsedMs": 20000, "clockErrorMs": 0, "spans": []}, **changes)


def span(stage, start, end):
    return {"stage": stage, "startMs": start, "endMs": end}


def report(*rows):
    return replay.analyze(map(json.dumps, rows))


class Replay(unittest.TestCase):
    def test_union(self):
        spans = [span("policy", 10000, 14000), span("model", 2000, 12000),
                 span("model", 3000, 4000), span("business", 13000, 15000),
                 span("test", 16000, 17000)]
        group, = report(row(spans=spans))
        self.assertEqual(group["mainMs"]["p95"], 8000)
        self.assertEqual(group["orchestrationMs"]["max"], 6000)
        self.assertEqual(group["stagesMs"]["model"]["p50"], 10000)

    def test_eligibility(self):
        rows = [row(i, elapsedMs=i) for i in range(1, 101)]
        group, = report(*rows)
        self.assertEqual(group["mainMs"]["p95"], 95)
        self.assertTrue(group["warmSampleReady"])
        for change in (dict(clockErrorMs=None), dict(clockErrorMs=1),
                       dict(spans=None), dict(outcome="timeout")):
            group, = report(*rows, row(101, **change))
            self.assertFalse(group["warmSampleReady"])
            self.assertEqual(group["mainMs"]["n"], 100)
            self.assertEqual(group["elapsedMs"]["n"], 101)

    def test_counts(self):
        groups = report(row(tokens=5), row(2, outcome="error", tokens=4),
                        row(3, outcome="unknown", tokens=0), row(4, group="fault"),
                        row(version="1234567"), row(service="consumer-b"))
        self.assertEqual(len(groups), 4)
        group = next(g for g in groups if g["n"] == 3)
        self.assertEqual(group["tokensPerSuccess"], 9)
        self.assertEqual(group["unknownRate"], 1/3)
        self.assertIsNone(group["repeatGetsPerMinute"])
        self.assertIsNone(report(row(), row(2, tokens=3))[0]["tokensPerSuccess"])

    def test_reject(self):
        with self.assertRaises(ValueError):
            report(row(), row(group="cold"))
        for change in (dict(tokens=True), dict(repeatGets=-1), dict(schema=1.0),
                       dict(version="private"), dict(service="private"), dict(clockErrorMs=float("nan")),
                       dict(spans=[span("model", 1, 0)]), dict(elapsedMs=-1),
                       dict(spans=[span("policy", 0, 20001)])):
            with self.assertRaises(ValueError):
                report(row(**change))

    def test_cli_no_leak(self):
        for line in [json.dumps(row(spans=[dict(span("test", 1, 2), raw="private")])),
                     json.dumps(row(prompt="private")), '{"trace":"private","trace":1}']:
            proc = subprocess.run([sys.executable, "-B", Path(replay.__file__)],
                                  input=json.dumps(row(2))+"\n"+line, capture_output=True, text=True)
            self.assertEqual(proc.returncode, 2)
            self.assertEqual(proc.stdout, "")
            self.assertEqual(proc.stderr, "invalid input at line 2\n")

    def test_offline(self):
        proc = subprocess.run([sys.executable, "-B", Path(replay.__file__).with_name("measure.py")],
                              check=True, capture_output=True)
        group, = replay.analyze(proc.stdout.splitlines(), float(proc.stderr), 1)
        self.assertTrue(group["warmSampleReady"])
        self.assertGreater(group["successPerSecond"], 0)
        self.assertEqual(group["stagesMs"], {})
