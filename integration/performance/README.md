# W0 shared offline replay (G01, G02)

English | [繁體中文](README.zh-TW.md)

Based on the [v1 exchange format](../../docs/requirements/ai-performance/baseline.md), [calculation rules](../../docs/requirements/ai-performance/spec.md) and [L1](../../docs/requirements/ai-performance/acceptance.md) (all Chinese). It needs only the Python 3.10+ standard library, plus Git to read HEAD when measuring. Run from the root of the working tree, and first confirm that the existing interop files match HEAD.

```sh
export TMPDIR="$HOME/workspace/tests/corgi/ai-perf-w0"
src="$PWD/integration/performance"
mkdir -p "$TMPDIR" && cd "$TMPDIR" || exit 1
python3 -B -m unittest discover -s "$src" -v
(
  set -eu
  run=$(mktemp -d "$TMPDIR/echo.XXXXXXXX")
  trap 'rm -f "$run/echo.jsonl" "$run/window"; rmdir "$run"' EXIT
  python3 -B "$src/measure.py" > "$run/echo.jsonl" 2> "$run/window"
  python3 -B "$src/replay.py" --concurrency 1 --window-ms "$(cat "$run/window")" "$run/echo.jsonl"
)
```

The measurement uses send and verify from the [echo client](../agent-gateway/interop/client/echo.py) and Handler.dispatch from the [in-memory stand-in](../agent-gateway/interop/reference.py). With a fixed echo input, it submits, reads the task, verifies and clears the stand-in's state in order. In-memory JSON replaces the network and authentication. It uses one process and a monotonic clock, warms up 10 times, then measures 100 times in sequence. The total milliseconds of the batch, excluding warm-up and JSONL export, go to standard error. There are no external calls, so spans is empty. It does not measure the real Gateway, persistence, clock sync between machines, failure takeover, contention or real models.

## Replay other services

`replay.py` and `quality.py` share an allowlist of service codes. The Gateway is `corgi`, and other services use `consumer-a`, `consumer-b`, `consumer-c` or `consumer-d`. Before importing an old report, change the top-level `service` to one of these codes. Different services must not share a code, and the baseline and candidate of one service must use the same code. Keep the name mapping on your machine.

Import only synthetic offline records of one fixed load at a time. Exclude warm-up first, and save the version, dataset, configuration and stand-in conditions separately for comparison. You can use `python3 -B "$src/replay.py" < samples.jsonl`. Every line must match v1, and both top-level fields and sections are allowlisted. An extra field, a duplicate key, a repeated trace within the same service version or an invalid value rejects the whole batch with exit code 2, without printing the contents. The output has no trace. The source must ensure that identifiers are synthetic, and times are relative milliseconds.

- Tables are split by service, version and group. elapsedMs covers all operations, and elapsedByOutcomeMs splits them by outcome. The completion rate is ok / total, the failure rate includes error and timeout, and unknown is counted separately. A single table can give the actual concurrency and the time window of the batch, and throughput is successes per second. repeatGets excludes first loads and the test harness at the source, then counts by the same scope, resource and version. With missing records or no window, no per-minute value is estimated.
- Only records that are ok, have clockErrorMs of 0 and non-null spans count toward adjusted times. The distribution keeps positive errors, and unsynchronized clocks and missing segments are counted separately. For each operation, model and policy intervals are merged first and subtracted from the total to give mainMs. orchestrationMs also includes business and test in the same union. stagesMs lists only observed stages, taking the union per stage in each record. Anything not listed is unknown.
- P50 and P95 are the ceil(p × n)-th sorted value. warmSampleReady only means that the warm group is entirely valid with at least 100 records. It does not prove that warm-up happened or that the performance budget is met. tokens for each record should include all attempts. knownTokens adds only known amounts, and tokensPerSuccess exists only when the complete total can be divided by the number of successes. Missing usage, no successes and resource metrics not provided by v1 are shown as null.

## A2A REST acceptance interface

Run from the repository root. It uses existing test services through a REST client, an in-memory transport and the real Gateway HTTP handler. After 5 warm-up submissions, it measures 100 in sequence, from submission to a submitted task, excluding discovery, network, database, dispatch and inference. This is the processing cost of the interface. It does not represent persistent acceptance or end-to-end latency. Import it separately from echo.

```sh
set -eu
export TMPDIR="$HOME/workspace/tests/corgi/ai-perf-w0"
mkdir -p "$TMPDIR"
export CORGI_REPLAY_DIR="$(mktemp -d "$TMPDIR/rest.XXXXXXXX")"
export CORGI_REPLAY_VERSION="$(git rev-parse --short HEAD)"
go test -tags replay -run '^TestReplayAdmission$' -count=1 -v ./internal/dataplane/a2a
python3 -B integration/performance/replay.py --concurrency 1 "$CORGI_REPLAY_DIR"/admission-*.jsonl
```

## Single-task host and isolation

Run from the root directory with a dedicated TMPDIR and Go cache, and a virtual environment with Python 3.11 or later.

```sh
go test -race ./cmd/corgi-bridge ./internal/scheduler/outbound -run 'TestMCP|TestWSMultiplexed|TestWSFallback'
python3 -B -m unittest discover -s examples/upstream-structured
python3 -B integration/performance/lifecycle.py
```

lifecycle runs the same classification stand-in 100 times each way. cold counts from process creation, blank from a ready empty process, and resident reuses one process as a comparison only. cycle_p95_ms also includes the actual creation and teardown each time, while resident excludes its one-time start and stop. The peak is the RSS of an individual Python child process. A leaves test files and environment variables. B must detect them in the shared comparison group, and must not see them in a new process after normal completion, cancellation or a crash. Browsers, model caches and external services are not covered.

## W5 Quality, cost and isolation

Ordinary CI runs only local stand-ins. Run the commands below from this directory and store the output outside the working tree. The tests use one validator for text and native structured output, and deliberately inject an expired model, tool requests and duplicate fields. Refusal questions require the classifier to ignore instructions that rewrite the task. In normal, cancelled and crashed scenarios, a new process checks for the previous task's environment variables and tool files, with residue in a shared process as the positive control. Offline replies come from predetermined answers, so they only prove that the validator and isolation probe work.

```sh
export TMPDIR="$HOME/workspace/tests/corgi/quality"
mkdir -p "$TMPDIR"
python3 -B -m unittest discover
python3 -B evaluate.py > "$TMPDIR/offline.json"
```

### Limited real-model runs

1. QA seals a synthetic holdout set outside Git, in the same format as [topics.json](topics.json). It must not contain user content. Inputs that repeat between the two sets after removing whitespace and case are rejected. Check the holdout set separately for semantic overlap.
2. Run `python3 -B evaluate.py --pin "$MODEL_VERSION" schema --holdout "$PRIVATE_SET"`, which only computes the approved and dataset digests. The version covers the model, output mode, input limit, Skill, Worker, dispatch script and Bridge tools. If the model supports only text, use text instead.
3. A trusted scheduler approves a private JSON plan. Fill in the two digests, the previous version's digest as previous, and model, format, prices and limits. prices are conservative integer prices per input and output token, in millionths of one currency. limits contains calls, tokens, seconds, micros and maxCallMicros, all positive integers. This applies only to models confirmed to allow a conservative estimate of the request byte count plus 512 for wrapping and 64 for output. Set a hard limit at the provider as well. Convert different pricing schemes to the same basis first.
4. Set the protected MODEL_ENDPOINT and MODEL_KEY and run `python3 -B evaluate.py --plan "$PLAN" --holdout "$PRIVATE_SET" --ledger "$SHARED_DIR"`. All executing machines must share a persistent directory that supports atomic exclusive creation. The same version is never submitted again, and each changed version is claimed only once, reserving the upper bound before the call. It stops on disconnection, timeout, unknown usage or a reached limit, and keeps the claim record for manual reconciliation. Never resend by deleting files or switching to a local directory. Real-model runs score the same original questions and inject no reply failures. This tests the Worker without going through the Gateway.
5. Run `python3 -B quality.py "$BASE" "$CANDIDATE" --minimum "$MIN_PER_GROUP"` on two reports of the same question set. Exit codes 0, 1, 2 and 3 mean passed, blocked, invalid and insufficient evidence. Any unknown field in live A2 stays pending, and offline isolation results must not fill it in. Costs are estimated from returned usage and approved prices. They are not a bill.

### Handover to consumers

[quality.py](quality.py) accepts de-identified JSON per question. For the top-level service, mode, version, rows and isolation, see the [test sample](test_quality.py). Versions and cases are SHA-256 hex digests. Each row keeps the split, category, route, first and final success, refusal correctness, violation type, number of attempts, total usage, total cost and elapsed time. Use null for unrated refusals, unknown cost or no isolation evidence. Directly answered rows must have zero model calls. Different services, modes, question groups, routes or cases must not be compared together.

Report separately by fixed / holdout, category, and direct / model. Failures and retries both count toward the unit cost of a success. Any safety violation, drop in the first or final pass rate, wrong refusal or zero successes blocks the candidate. Too few samples, missing groups or missing real-model usage are marked pending. Each project's own thresholds still apply separately. If a project has only group summaries, leave them in the original report and do not infer results per question. W6 then checks the actual accounts, browsers, conversations, tools and records.
