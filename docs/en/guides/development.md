# Develop and verify Corgi

English | [繁體中文](../../guides/development.md)

[Entry point for development](../../../AGENTS.md) (Chinese) · [System specification](../SPEC.md)

## The v1 freeze

The freeze covers REST, A2A extensions, outbound frames, events, the public interfaces of the three SDKs, `GATEWAY_` environment variable names and published Flyway files. For the reasons and trade-offs, see [ADR-0021](../../adr/0021-freeze-v1-contract-at-rc1.md) (Chinese).

- **Add**: new operations, optional request fields, response fields, enum values or environment variables.
- **Anything else needs a new interface**: renaming, removing, making something required, narrowing allowed values, or changing a default or the meaning of an error code goes to a `/v2` path, a new extension URI or a new variable name, while v1 stays.
- `go test ./contracts/... ./internal/platform/config` compares against `contracts/baseline/`. When it fails, change the code or contract to restore compatibility.
- `contracts/baseline/` is updated only for a new release, to take in what that release added. Record the changes in the [CHANGELOG](../../../CHANGELOG.md) (Chinese) at the same time.

The freeze does not limit internal implementation. Delete internal code, tests and documents once you have confirmed that nothing uses them.

## Maintaining SDKs, examples and integration tests

For any change, including a bug fix, that touches the API or alters behavior consumers can observe, check the effect on the Go, Java and Node.js SDKs, even if the OpenAPI definition is unchanged. In the same change, update the affected SDK code, tests, READMEs, examples and [consumer integration guide](consumer-integration.md), and explain what changed in calls, defaults or error handling. If SDK behavior is affected, run the matching tests of all three.

When changing the API, authorization scope, agent connections, execution limits or deployment defaults, update the affected programs, settings and instructions in `examples/` in the same change and run the matching example or contract tests. Keep examples with a clear integration purpose, and remove those whose purpose is gone along with references to them.

When changing these contracts, also check the entry points, test data, assertions and descriptions in `integration/`, update what is affected and run the matching cases. Remove tools and references that no longer serve acceptance. On delivery, list what passed, what was skipped and what still needs an environment to verify.

## Code size and quality

All new development and refactoring follows these limits, so that giant single files and uncontrolled monolithic modules do not come back:

- **File size**: aim for **≤ 400 lines** per implementation file, with a soft limit of **500** and a hard limit of **800** (generated files such as OpenAPI codegen and the Flyway SQL baseline are excluded). Before reaching the limit, split by responsibility and data group. Do not put several handlers, stores or flows in one file.
- **Functions and complexity**: aim for **≤ 40 lines** per function (limit 60), nesting **≤ 3 levels** and **≤ 4 parameters** (use a parameter object or struct beyond that). Cyclomatic complexity should be **≤ 10** with a hard limit of **15**, and cognitive complexity **≤ 15** with a hard limit of **20**. For complex branches, prefer guard clauses, splitting phases, or lookup tables / strategies.
  - CI checks the hard limits of the Go code with `scripts/check-complexity.sh`, excluding test files. You can run it locally before committing.
  - Between the target and the hard limit, keep straight-line code if it runs in order within one transaction and checks errors, so the transaction order is visible at a glance. Otherwise split it.
- **Separation of concerns and module boundaries**:
  - The HTTP / WebSocket adapter layer only parses parameters, validates, authorizes and encodes responses. **It must not contain SQL.**
  - Modules of different domains must not depend on each other in a cycle or read and write each other's tables directly. External dependencies are injected through constructors or interfaces, and mutable global state is not allowed.
  - Keep one source for each piece of knowledge (DRY), but follow the rule of three: abstract only with three or more repetitions or a scheduled need, and avoid overgeneralizing (YAGNI).
- **Small steps and prompt cleanup**:
  - Keep every change compilable and commit in small steps. Have a test safety net before you start, and run the matching tests and lint / format right after a change. Do not stack fixes on a failing test.
  - Delete unused code once you have confirmed that nothing calls it. Do not leave commented-out code or transitional compatibility layers.

## Documentation

- Every `README.md` is in English with a `README.zh-TW.md` next to it. The two link to each other at the top and have the same content.
- English versions of documents for users, deployers, integrators and contributors are in `docs/en/`, with paths and names matching the Chinese ones. When you change one, update the other in the same change.
- `AGENTS.md`, ADRs, design rules, requirement tracking, the changelog and `docs/history/` are not translated. An English document marks links to them as Chinese.
- Run `node scripts/check-docs.mjs` before committing. It checks relative links, section anchors, language pairs and the license copies shipped with each package. CI runs the same check.

## Database schema (Flyway)

The schema is managed only by Flyway. Migration files are in `db/migrations/` and run through `scripts/flyway.sh` (settings in `db/flyway.toml`).

- Published files (listed in `contracts/baseline/migrations.sha256`) stay exactly as they are, including comments, because Flyway checks their checksums. To change the structure, always add the next `V<n>__<description>.sql` and update `database.SchemaVersion`.
- **Every new migration must let the previous Gateway version keep working**: add tables or nullable columns first, switch the code to them, and remove old columns in a later version. That way neither a rolling upgrade nor a return to the old image needs a database restore. Put any required backfill in the same file.
- Run `migrate` and `validate` for a new migration once from an empty database and once from the previous version.
- Only Flyway runs DDL. At startup the Gateway checks the version. It refuses to start if the database is older than the program, and logs a warning and continues if it is newer.
- `flyway clean` may only run on local or test databases.
- Test databases are copied from a template created by Flyway. Tests do not create tables by hand. Always use `testdb.New(t)` and do not add another connection variable, or CI will skip the test.

## What to verify for each kind of change

| Work | Read and verify first |
| --- | --- |
| Control plane, identity, publication, subprojects | The [single OpenAPI 3.1 contract](../../../contracts/openapi-v1.json), [control plane](../../../internal/controlplane/README.md) and [new project](new-project.md). Keep camelCase and RFC 9457. After a contract change, run `go generate ./internal/controlplane` and test authorization and refusal across scopes. |
| REST discovery and standard A2A v1.0 / MCP | [Protocol boundary](../../adr/0015-standard-data-plane-and-control-plane-split.md) and [three SDKs](../../adr/0007-web-consumer-sdks.md) (both Chinese), and the [consumer guide](consumer-integration.md). Run `go test ./internal/controlplane/... ./internal/dataplane/...`. |
| Data plane performance | [Cost of the hot path](../SPEC.md#cost-of-the-hot-path). Run `go test ./cmd/corgi-gateway -run TestHotPathCost`. SQL limits may only go down. If one really must go up, explain why in the commit message. |
| Agents, scheduling and deployment | [Outbound connections](outbound-sessions-deploy.md) and [HA acceptance](../architecture/execution.md). Check the shared state in PostgreSQL, Redis and MinIO, and all four modes of `cmd/corgi-gateway`: all, control-plane, data-plane and worker. |
| Admin console | [Frontend](../../../ui/admin) and [design system](../../../ui/packages/design-system). The Gateway verifies identity, action and scope. Include browser test results. |

When checking the data plane, cover [SSE and timeouts in three languages](consumer-integration.md#streaming-with-the-sdks), [subproject authorization and agent eligibility](subproject-consumer.md), [claiming and completion](upstream-agent-integration.md) and [canonical JSON receipt verification](../contracts/a2a.md#verify-execution-receipts-offline). Run `go test -race ./contracts/...` for contract checks.

On delivery, distinguish the build, simulation, contract and live tests that passed, and list what was skipped or still needs an environment.
