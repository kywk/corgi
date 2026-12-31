# Corgi v2 integration tests

English | [繁體中文](README.zh-TW.md)

Run these from the repository root. You need Go 1.27.5 (with the race detector and a C compiler), JDK 17 or later, Maven, Node.js 22.12 or later and npm. The first run must be able to download dependencies, and tests must be allowed to open connections on local loopback addresses.

```sh
bash integration/run.sh
```

With `GATEWAY_TEST_DATABASE_URL` set, `go test -race ./cmd/corgi-gateway -run TestV1Isolation` uses an isolated PostgreSQL to verify subproject creation, discovery and A2A submission with the same key, claiming and completion by the parent project's agent, receipt verification and cross-project denial.

The script stops at the first failure. You can rerun the last stage on its own.

| Stage | Command from the root | What it covers |
| --- | --- | --- |
| Public contracts | `go test -race ./contracts/...` | OpenAPI 3.1 version, component references, and operationIds and success codes of control plane and discovery routes. Also uses real handlers to check both transports in the A2A 1.0 Card, refusal of unpublished targets, and MCP Streamable HTTP negotiation and tool discovery. |
| Go services | `go test -race ./internal/... ./cmd/...` | Gateway, protocols, commands and runtime |
| Go SDK | `(cd sdks/go && go test -race ./...)` | Separate Go module |
| Java SDK | `(cd sdks/java && mvn -B test)` | Maven tests |
| Node.js SDK | `(cd sdks/node && npm test)` | Node's built-in tests |
| UI | `(cd ui && npm ci --no-audit --no-fund && npm run build)` | Reinstalls dependencies from the lockfile and builds the shared components, admin console and starter |

v2 still uses [openapi-v1.json](../contracts/openapi-v1.json). Tests compare it with the [control plane routes](../internal/controlplane/contract.json) but do not run full validation against the OpenAPI meta-schema.

## Environment checks run separately

Tests that need PostgreSQL are skipped when `GATEWAY_TEST_DATABASE_URL` is not set. To verify the database and service startup and shutdown in an isolated environment, prepare Docker and Flyway and run `bash integration/gateway-v1.sh`. The script creates temporary PostgreSQL and Redis instances, runs Flyway migrate and validate on an empty database, then runs the Go tests from a template and checks all four Gateway modes.

It uses the local Docker Unix socket and creates its own subdirectory in `~/workspace/tests/corgi/gateway-v1`. Choose another test directory with `GATEWAY_TEST_ROOT`. The script confirms that both data directories are bind mounts from this run, then stops the containers and deletes the subdirectory at the end. The shared Redis case stops a Gateway child process that has accepted a task but not yet replied. A surviving replica looks up the task by its original key, then replay with the same key, conflicts and quota limits are tested. Connection failures are also used to verify rejection and recovery when PostgreSQL and Redis go down. For the scope, see the [W6 acceptance record](../docs/requirements/ai-performance/w6.md) (Chinese).

[Cross-language interop](agent-gateway/interop/README.md) can be verified on its own.

## Consumer acceptance after deployment

Use test accounts and synthetic data. In the admin console, check each product's Workspace, Project, Access Client and published alias. Keep live versions, account sources and recordings in a private directory outside the repository.

1. Run [REST discovery](../docs/en/guides/consumer-integration.md) with the key the product actually uses, and confirm the expected alias is available. Use the same key to query another workspace's project that it is not authorized for. It should return 403 or 404 without revealing resources. When using subprojects, record the subproject that runs the task and the parent that provides the publication separately.
2. Start recording after signing in. Submit an identifiable synthetic request from the product's front end and check the Gateway task's project, alias, agent and final state. If the stream breaks, look up the original task by its ID instead of submitting again.
3. Check that the product uses the returned result. Scripts must actually run with their assertions checked. Support answers must match the approved knowledge source. Widgets must be previewable, editable and savable, and still work after a reload. If execution receipts are enabled, confirm them with the [verification process](../docs/en/contracts/a2a.md#verify-execution-receipts-offline).
4. List the acceptance scope of direct calls, front-end operation and substitute sign-in separately. If the task finished but the front end failed, first compare the returned fields, the application's validation result and the request timeout. Keep the necessary times and error codes, and leave out credentials, conversation text and personal data.

## W1 First local dispatch

Create an isolated empty database and Flyway template following the [execution architecture](../docs/en/architecture/execution.md), then set the test GATEWAY_TEST_DATABASE_URL. Check that the cases below report no SKIP. They verify synthetic load only and do not use a real model.

```sh
go test -race -count=1 -v ./internal/scheduler ./internal/dataplane/a2a -run '^(TestInitialConcurrent|TestAttemptLeaseFence|TestInitialReplayDoesNotReserveOrWakeAgain)$'
```

Competition between two connection pools, retry with the same key after losing one pool, content conflicts and cross-tenant isolation use a real PostgreSQL. Lease renewal and reclaim verify that old generations and the wrong publication project are refused, and that a failed final-state transaction leaves no artifact or receipt. Charging and wake-up counts are asserted separately with test doubles. The existing interop always uses a new key, so it only covers normal interop.

## W2 Takeover by key and three-language interop

Use the isolated PostgreSQL template from W1 and run from the repository root. First set TMPDIR to a dedicated workspace and JAVA_HOME to JDK 17 or later, and have Go, Node.js and Maven ready.

```bash
set -eu
: "${GATEWAY_TEST_DATABASE_URL:?isolated test database required}"
classes=$(mktemp -d "$TMPDIR/recovery.XXXXXXXX")
jars=$(mvn -q -f sdks/java/pom.xml dependency:build-classpath -DincludeScope=compile -Dmdep.outputFile=/dev/stdout)
export CORGI_TEST_JAVA_CLASSPATH="$classes:$jars"
javac --release 17 -cp "$jars" -d "$classes" sdks/java/src/main/java/com/whippet/corgi/sdk/*.java examples/consumer-a2a/Main.java
go test -race -count=1 -v ./cmd/corgi-gateway ./internal/scheduler -run '^(TestGatewaySeam2And3E2E|TestSupplementTransaction)$'
```

The Gateway test uses a managed agent to complete a supplement. It checks that the keys of the first submission and the supplement point to the same task, an unknown key returns nothing, the receipt is valid and the number of accounting entries does not change. With the classpath above set, the output must include three passes: recover-go, recover-node and recover-java. Without it, only the built-in Go lookup runs. The test uses an in-process HTTP service and a synthetic agent. It does not cover site networks or real models.

### Lookup from another process and revocation

After the Gateway test above completes a managed task and closes the original HTTP service, another data plane process with a new connection pool reads the same PostgreSQL. It reuses the Card path discovered from the control plane and only replaces the random listen address of the isolated test. It checks that both the first submission and the supplement find the same task and an unknown key finds nothing, and that lookup is refused after the original key is revoked. Test credentials are passed only through the child process's standard input.

This case covers reading a completed task from another process. Power loss during execution, takeover by another machine, shared object storage and Redis failures still need separate verification.

## W4 Upstream and single-task isolation

[Executor verification](performance/README.md) covers roles and generations, structured output and fallback, and a comparison of per-task and warm processes. The Gateway and the model can be measured separately with synthetic data. An actual switch still needs two-replica acceptance.

TestGatewaySeam2And3E2E also verifies stop/v1 after an outbound cancellation. It tests three stages: the synthetic child process still responds, it has exited but the slot is still locked, and the slot can be claimed again. It cross-checks GetTask with lookup by messageId, and checks wrong tasks, premature times and resending.

`integration/gateway-v1.sh` builds the Bridge and runs `TestGatewaySeam2And3E2E/supervised`. To rerun it alone, set `CORGI_TEST_BRIDGE_BINARY` to the absolute path of a Bridge binary in the test directory and keep the isolated PostgreSQL, Redis and three-language settings above. It confirms that dispatch alone carries no claim evidence, a real stdio host receives the cancellation, ClaimSlot fails while the child process is alive, and after exit a complete stop/v1 is obtained and the slot can be claimed again only once. `TestHoldSurvivesLostCancelAndHeartbeat` separately verifies redelivery after reconnection and the heartbeat limit. These cases do not verify process group cleanup on a live host.
