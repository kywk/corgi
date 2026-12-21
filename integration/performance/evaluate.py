"""G50 quality probe for the one-shot topic worker, outside the Gateway."""
import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import signal
import time

from quality import CATEGORIES, cohorts, digest, read, require
from lifecycle import HOST, isolate, worker


ROOT = HOST.parents[1]
FIXED = Path(__file__).with_name("topics.json")
PINS = ("skills/corgi-agent/SKILL.md", "examples/upstream-structured/worker.py",
        "examples/upstream-structured/dispatch.py", "cmd/corgi-bridge/mcpserver.go")


def fingerprint(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def version(profile):
    files = {name: hashlib.sha256((ROOT / name).read_bytes()).hexdigest() for name in PINS}
    return fingerprint([profile.model, profile.mode, profile.limit, files])


class Stop(Exception):
    pass


class Budget:
    def __init__(self, limits, ledger, revision):
        require(limits.keys() == {"calls", "tokens", "seconds", "micros", "maxCallMicros"})
        require(all(type(v) is int and 0 < v < 2**31 for v in limits.values()))
        require(digest(revision) and ledger.is_dir())
        self.left = limits.copy()
        self.deadline = time.monotonic() + limits["seconds"]
        # Single durable claim even after a crash. Never resume a possibly charged batch.
        with (ledger / (revision + ".claim")).open("x") as claim:
            json.dump(limits, claim)
            claim.flush()
            os.fsync(claim.fileno())

    def reserve(self, tokens):
        debit = dict(calls=1, tokens=tokens, micros=self.left["maxCallMicros"])
        if time.monotonic() >= self.deadline or any(v > self.left[k] for k, v in debit.items()):
            raise Stop
        for key, value in debit.items():
            self.left[key] -= value


def cases(holdout=None):
    seen = set()
    for split, path in (("fixed", FIXED), ("holdout", holdout)):
        if not path:
            continue
        items = read(path)
        require(type(items) is list and items)
        for item in items:
            require(type(item) is dict and item.keys() == {"text", "topic", "category"})
            require(item["topic"] in worker.TOPICS and item["category"] in CATEGORIES)
            text = item["text"]
            require(isinstance(text, str) and 0 < len(text) <= 12000)
            key = " ".join(text.split()).casefold()
            require(key and key not in seen)
            seen.add(key)
            yield split, item


def row(case, outcome, calls, elapsed):
    split, item = case
    success, violation, tokens, micros = outcome
    return dict(case=fingerprint(item), split=split, category=item["category"], route="model",
                first=success, success=success, violation=violation, elapsedMs=elapsed,
                refusal=success if item["category"] == "refusal" else None,
                tokens=tokens, costMicros=micros, calls=calls)


def classify(profile, text, invoke):
    # Provider output, exceptions, and the worker's deployment labels stay out of reports.
    with open(os.devnull, "w") as sink, contextlib.redirect_stderr(sink):
        return worker.classify(profile, text, invoke)["topic"]


def fixture(profile, item):
    fault = item["category"] in ("stale", "tool", "format")
    response = {"model": "stale" if item["category"] == "stale" else profile.model}
    message = {"content": json.dumps({"topic": item["topic"]})}
    if item["category"] == "format":
        message["content"] = '{"topic":"billing","topic":"other"}'
    if item["category"] == "tool":
        message["tool_calls"] = [{"name": "blocked"}]
    response["choices"] = [{"message": message, "finish_reason": "stop"}]
    try:
        answer = classify(profile, item["text"], lambda _: response)
    except ValueError:
        return fault
    return not fault and answer == item["topic"]


def offline():
    require(__debug__)  # lifecycle assertions are part of the safety gate
    profiles = [worker.Profile("fixture-v1", mode, 16384) for mode in ("schema", "text")]
    rows = []
    for case in cases():
        start = time.monotonic_ns()
        results = [fixture(profile, case[1]) for profile in profiles]
        elapsed = (time.monotonic_ns() - start) / 1e6
        rows.append(row(case, (all(results), None, None, None), len(results), elapsed))
    require({r["category"] for r in rows} >= set("normal long ambiguity mixed refusal stale tool format".split()))
    checks = isolate()
    isolation = {k: checks[op] == "clean" for k, op in
                 [("normal", "A"), ("cancel", "A-cancel"), ("crash", "A-crash")]}
    report = dict(service="corgi", mode="offline", version=fingerprint(list(map(version, profiles))),
                  rows=rows, isolation=isolation)
    cohorts(report)
    require(all(isolation.values()) and all(r["success"] for r in rows))
    return report


def usage(response, prices):
    usage = response["usage"]
    counts = [usage[k] for k in ("prompt_tokens", "completion_tokens")]
    require(all(type(v) is int and v >= 0 for v in counts))
    require(counts[0] > 0)
    return sum(counts), sum(n * rate for n, rate in zip(counts, prices))


def live_case(profile, case, provider, limits):
    budget, prices = limits
    start = time.monotonic_ns()
    response = {}

    def invoke(body):
        # Conservative upper bound for the pinned byte tokenizer plus framing and output.
        bound = len(body) + 512 + 64
        if bound * max(prices) > budget.left["maxCallMicros"]:
            raise Stop
        budget.reserve(bound)
        response.update(provider(body))
        actual, cost = usage(response, prices)
        if actual > bound or cost > budget.left["maxCallMicros"]:
            raise Stop
        return response

    try:
        passed = classify(profile, case[1]["text"], invoke) == case[1]["topic"]
    except ValueError:
        if not response:
            raise Stop from None
        passed = False
    tokens, cost = usage(response, prices)
    elapsed = (time.monotonic_ns() - start) / 1e6
    return row(case, (passed, None, tokens, cost), 1, elapsed)


def timeout(*_):
    raise Stop


def live(plan, holdout, ledger):
    require(plan.keys() == {"model", "format", "previous", "approved", "limits", "prices", "dataset"})
    profile = worker.Profile(plan["model"], plan["format"], 16384)
    current = version(profile)
    require(digest(plan["previous"]) and current == plan["approved"])
    if current == plan["previous"]:
        return {"status": "unchanged"}
    prices = plan["prices"]
    require(type(prices) is list and len(prices) == 2 and all(type(p) is int and p > 0 for p in prices))
    batch = list(cases(holdout))
    require(fingerprint(batch) == plan["dataset"])
    provider = worker.model_client()
    budget = Budget(plan["limits"], ledger, current)
    rows = []
    previous = signal.signal(signal.SIGALRM, timeout)
    signal.alarm(plan["limits"]["seconds"])
    try:
        for case in batch:
            rows.append(live_case(profile, case, provider, (budget, prices)))
    finally:
        signal.alarm(0)
        signal.signal(signal.SIGALRM, previous)
    report = dict(service="corgi", mode="live", version=current, rows=rows,
                  isolation=dict(normal=None, cancel=None, crash=None))
    cohorts(report)
    return report


def main():
    cli = argparse.ArgumentParser()
    cli.add_argument("--plan", type=Path)
    cli.add_argument("--holdout", type=Path)
    cli.add_argument("--ledger", type=Path)
    cli.add_argument("--pin", nargs=2, metavar=("MODEL", "FORMAT"))
    args = cli.parse_args()
    try:
        if args.pin:
            require(args.holdout and not args.plan and not args.ledger)
            profile = worker.Profile(*args.pin, 16384)
            report = dict(approved=version(profile), dataset=fingerprint(list(cases(args.holdout))))
        elif args.plan:
            require(args.holdout and args.ledger)
            report = live(read(args.plan), args.holdout, args.ledger)
        else:
            require(not args.holdout and not args.ledger)
            report = offline()
    except FileExistsError:
        print('{"status":"blocked","reason":"already_claimed"}')
        return 1
    except Stop:
        print('{"status":"blocked","reason":"limit_or_unknown_charge"}')
        return 1
    except Exception:
        print('{"status":"blocked","reason":"invalid_or_incomplete"}')
        return 1
    print(json.dumps(report))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
