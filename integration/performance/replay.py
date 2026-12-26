"""W0 v1 JSONL replay. Only aggregate validated records."""
import argparse
import json
import math
import re
import sys
from collections import Counter, defaultdict
from pathlib import Path

SERVICES = ("corgi", "consumer-a", "consumer-b", "consumer-c", "consumer-d")
REQUIRED = frozenset("schema service version trace group outcome elapsedMs clockErrorMs spans".split())
OPTIONAL = frozenset(("tokens", "repeatGets"))
STAGES = tuple("model policy business test accept ready claim dispatch receipt commit paint".split())
OUTCOMES = ("ok", "timeout", "error", "unknown")


def require(condition):
    if not condition:
        raise ValueError


def unique(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs))
    return obj


def milliseconds(value):
    require(type(value) in (float, int) and math.isfinite(value) and value >= 0)
    return value


def validate_spans(spans, elapsed):
    if spans is None:
        return
    require(isinstance(spans, list))
    for span in spans:
        require(isinstance(span, dict) and span.keys() == {"stage", "startMs", "endMs"})
        require(span["stage"] in STAGES)
        require(milliseconds(span["startMs"]) <= milliseconds(span["endMs"]) <= elapsed)


def validate_labels(row):
    require(type(row["schema"]) is int and row["schema"] == 1)
    require(row["service"] in SERVICES)
    require(row["group"] in ("cold", "warm", "takeover", "fault"))
    require(row["outcome"] in OUTCOMES)
    require(re.fullmatch("[0-9a-f]{7,40}", row["version"]))
    require(re.fullmatch("[0-9a-f]{8,32}", row["trace"]))


def validate(row):
    require(isinstance(row, dict) and REQUIRED <= row.keys() <= REQUIRED | OPTIONAL)
    validate_labels(row)
    for key in OPTIONAL & row.keys():
        require(type(row[key]) is int and row[key] >= 0)
    if row["clockErrorMs"] is not None:
        milliseconds(row["clockErrorMs"])
    validate_spans(row["spans"], milliseconds(row["elapsedMs"]))


def union(spans, stages):
    intervals = sorted((s["startMs"], s["endMs"]) for s in spans if s["stage"] in stages)
    total = right = 0
    for start, end in intervals:
        total += max(0, end - max(right, start))
        right = max(right, end)
    return total


def distribution(values):
    data = sorted(values)
    n = len(data)
    if not n:
        return None
    return {"n": n, "p50": data[(n-1)//2], "p95": data[(95*n-1)//100], "max": data[-1]}


def observed(rows):
    return {
        outcome: distribution(r["elapsedMs"] for r in rows if r["outcome"] == outcome)
        for outcome in OUTCOMES
    }


def timing(rows):
    eligible = [r for r in rows if r["outcome"] == "ok"
                and r["clockErrorMs"] == 0 and r["spans"] is not None]
    stages = defaultdict(list)
    main, pure = [], []
    for row in eligible:
        spans = row["spans"]
        for stage in {s["stage"] for s in spans}:
            stages[stage].append(union(spans, {stage}))
        excluded = {"model", "policy"}
        main.append(max(0, row["elapsedMs"] - union(spans, excluded)))
        pure.append(max(0, row["elapsedMs"] - union(spans, excluded | {"business", "test"})))
    return {
        "warmSampleReady": rows[0]["group"] == "warm" and len(eligible) == len(rows) >= 100,
        "eligible": len(eligible), "missingSpans": sum(r["spans"] is None for r in rows),
        "unknownClock": sum(r["clockErrorMs"] is None for r in rows),
        "uncertainClock": sum(bool(r["clockErrorMs"]) for r in rows),
        "clockErrorMs": distribution(r["clockErrorMs"] for r in rows if r["clockErrorMs"] is not None),
        "elapsedByOutcomeMs": observed(rows),
        "elapsedMs": distribution(r["elapsedMs"] for r in rows),
        "mainMs": distribution(main), "orchestrationMs": distribution(pure),
        "stagesMs": {stage: distribution(data) for stage, data in stages.items()},
    }


def summary(key, rows, window, concurrency):
    service, version, group = key
    n = len(rows)
    counts = Counter(r["outcome"] for r in rows)
    ok = counts["ok"]
    tokens = [r["tokens"] for r in rows if "tokens" in r]
    gets = [r["repeatGets"] for r in rows if "repeatGets" in r]
    return {
        "service": service, "version": version, "group": group, "n": n,
        "outcomes": {name: counts[name] for name in OUTCOMES},
        "completionRate": ok/n, "failureRate": (counts["timeout"] + counts["error"])/n,
        "unknownRate": counts["unknown"]/n, "timeoutRate": counts["timeout"]/n,
        "tokensMissing": n-len(tokens), "knownTokens": sum(tokens) if tokens else None,
        "tokensPerSuccess": sum(tokens)/ok if ok and len(tokens) == n else None,
        "repeatGets": sum(gets) if len(gets) == n else None,
        "repeatGetsPerMinute": sum(gets)*60000/window if window and len(gets) == n else None,
        "windowMs": window, "concurrency": concurrency,
        "successPerSecond": ok*1000/window if window else None,
        "cpu": None, "memory": None, "sqlCount": None, "poolWaitMs": None, "reconnects": None,
        **timing(rows),
    }


def parse(lines):
    groups = defaultdict(list)
    seen = set()
    for number, line in enumerate(lines, 1):
        try:
            row = json.loads(line, object_pairs_hook=unique)
            validate(row)
            identity = row["service"], row["version"], row.pop("trace")
            require(identity not in seen)
            seen.add(identity)
            groups[row["service"], row["version"], row["group"]].append(row)
        except (ValueError, TypeError, OverflowError, RecursionError):
            raise ValueError(number) from None
    require(groups)
    return groups


def analyze(lines, window=None, concurrency=None):
    groups = parse(lines)
    if window is not None or concurrency is not None:
        require(len(groups) == 1)
    return [summary(k, groups[k], window, concurrency) for k in sorted(groups)]


class SafeParser(argparse.ArgumentParser):
    def error(self, message):
        self.exit(2, "invalid arguments\n")


def main():
    parser = SafeParser(description=__doc__)
    parser.add_argument("file", nargs="?", type=Path)
    parser.add_argument("--window-ms", type=float)
    parser.add_argument("--concurrency", type=int)
    args = parser.parse_args()
    try:
        if args.window_ms is not None:
            require(milliseconds(args.window_ms) > 0)
        require(args.concurrency is None or args.concurrency > 0)
        with args.file.open("rb") if args.file else sys.stdin.buffer as lines:
            result = analyze(lines, args.window_ms, args.concurrency)
        print(json.dumps(result, sort_keys=True, allow_nan=False))
    except (ValueError, OverflowError, OSError) as exc:
        number = exc.args[0] if type(exc) is ValueError and exc.args else None
        suffix = f" at line {number}" if type(number) is int else ""
        print("invalid input" + suffix, file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
