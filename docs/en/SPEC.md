# Corgi v2 system specification

English | [繁體中文](../../SPEC.md)

Development happens on `main`. v2 refers to the architecture version. REST paths use `/v1`, A2A uses `1.0`, and the database starts from Flyway V1. Each defines its own version. The v1 contract and Flyway V1 have been [frozen](../adr/0021-freeze-v1-contract-at-rc1.md) since `1.0.0-rc.1`, and only compatible additions follow.

Corgi is a **pure enterprise agent gateway** (option B). It handles multi-tenant authorization, two-person review, standard A2A v1.0 / MCP routing, scheduling and slot management, task-level quotas and rate limits, signed execution receipts (`receipt/v1`) and optional usage reconciliation (`usage/v1`). The Gateway **does not proxy LLM requests, store LLM API keys, or maintain a model catalog or price list**. Every external upstream agent connects directly to your existing LLM gateway for inference.

## Rebuild scope and acceptance order

The [admin console design](../../DESIGN.md) defines layout, entry points and interaction, and the [workbench details](../../ui/admin/DESIGN.md) define acceptance page by page (both Chinese). The flow below connects services and screens. Fields, error responses and required conditions follow [OpenAPI](../../contracts/openapi-v1.json), the data plane follows [A2A and its extensions](contracts/a2a.md), and storage follows the [Flyway migrations](../../db/README.md). Historical documents are for reference only.

| Stage | Smallest result that can be accepted |
| --- | --- |
| Startup and sign-in | An empty database migrates to V5 and the first administrator is created. The control plane provides deployment settings and admin sessions. Signing in with an enterprise account or admin token restores usable in-app links. Without a chosen scope, the first available workspace and project are selected. |
| Authorization | Create two projects in one workspace, an Access Client and a key limited to one project. Verify that discovery, calling, reading, continuing and cancelling are each limited by the grant. Another project's ID cannot be used to get the original project's tasks. Admin sessions, consumer keys and upstream tokens are verified separately. |
| Publication | Create direct and outbound agents, publish Skills and Harnesses, and mount fixed versions. After an agent or group is submitted, the requester cannot approve it. After approval, discover again with an authorized key. Once disabled, that publication cannot start new tasks. [Publication flow](guides/agent-publication.md) |
| Execution and supplementary input | Outbound agents go through registration, heartbeat, dispatch and event reports. Waiting for input releases the slot. Continuing keeps the task's identity, issues a new attemptId and refuses reports from the old attempt. A WebSocket dispatch acknowledgement may share a correlationId with events. A bare ok does not confirm a final state, so check the task, attempt and status. Accept cancellation, timeout, reassignment and recovery after disconnection. [Execution architecture](architecture/execution.md) |
| Results and observation | After completion, check the result against the signed receipt. Optional usage must be traceable to the ledger. Use a case that fails once and succeeds after reassignment to check the external service, published target and each attempt. When there is no valid denominator, show that data is missing, and keep the failure reason and period. |

The admin console uses same-origin `/v1/admin/`. Ordinary resources share reads in session memory, keyed by the full request URL. When a page is reopened more than 5 seconds after the last success, it reloads in the background. After a successful write, lists in use are reloaded and results of earlier requests are ignored. If an ordinary update fails, old values of the same scope may stay, while 401, 403 and 404 clear that read. The cache is cleared when the session expires or the user signs out. Polling pauses while the tab is hidden and monitoring refreshes immediately on return. Entry points to admin operations only help navigation. The Gateway still authorizes every request.

## Authorization and scope boundaries

The only scope model is **Workspace ⊃ Project**. A workspace manages Access Clients, API keys and project grants. After resolving the Bearer API key, the Gateway checks the target project, operation, published alias and enabled state. Aliases resolve within a project. Upstream Agents (`direct` / `outbound`) and Agent Groups can both be published targets. Knowing a URL or task ID grants no access.

A subproject is a single-level child project with its own canonical project ID. The external identifier (`externalProjectId`) is for lookup by business systems, and execution uses the subproject's canonical ID. Permission to create, execute and manage is checked separately. When a subproject is created, the Gateway also grants access to the creator's Access Client and adds the subproject to the scope of the API key used. Other keys gain nothing automatically, and a subproject cannot create subprojects. A subproject can directly use the parent's approved, enabled and visible published targets. If names match, the subproject's own publication wins. Tasks in a subproject check the executing agent's eligibility by where the publication comes from, and a manager's delegation scope resolves approved Workers granted by both the subproject and the parent. Tasks and receipts still belong to the subproject. Even if one client holds grants to two projects, reading or cancelling project A's task through project B must be refused.

## Control plane and upstream management

[OpenAPI 3.1](../../contracts/openapi-v1.json) is the only REST contract. Fields use `camelCase` and errors use RFC 9457 `application/problem+json`. Admin operations are under `/v1/admin/`, and session writes must check Origin and `X-CSRF-Token`. Check which operations a deployment offers against the [assembly notes](../../internal/controlplane/README.md). A denied authorization returns 403. If the [admin operation executor](../../internal/controlplane/admin.go) passes authorization but finds no matching handler, it returns 503.

- **Read-only discovery for consumers**: `GET /v1/projects/{projectIdOrSlug}/agents` returns the authorized catalog (with ETag / `If-None-Match`), and adding `/{alias}` returns one entry. The `kind` field keeps a mapping that does not break downstream: `outbound` is `"managed"`, `direct` is `"remote"`, and groups stay `"group"`. The signing public keys are at `GET /v1/.well-known/jwks.json`.
- **Subproject provisioning**: list or create subprojects at `/v1/projects/{projectId}/subprojects`. Creation needs an `Idempotency-Key`. Renaming and archiving check `revision`.
- **Unified upstream agent management (`/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents*`)**:
  - Manages both connection modes, `direct` and `outbound`, and both roles, `manager` and `worker`. `POST .../upstream-agents/probe` probes a direct agent's `AgentCard`, interfaces and declared extensions on the spot.
  - Publication uses **two-person review (Dual Review)**. After `publish`, `enable` or `disable` is approved, `catalog_published_targets.enabled` is updated atomically and the consumer catalog reflects it immediately.
  - **Agent Card comparison**: a background job regularly reads the Agent Cards of published direct agents and compares them with the approved version. The result is in `cardCheck`. A difference leaves an `upstreamAgent.cardDrifted` audit entry and does not affect dispatch. An update with `cardUrl` reads the Card again and creates a new version awaiting review.
  - **Direct agent security**: upstream authentication supports `none`, `bearer`, `api_key_header` and `oauth2_client_credentials`. Static credentials are encrypted as `v<N>:<base64>` with AES-256-GCM bound to AAD, and `GATEWAY_ENCRYPTION_KEYS` supports key rotation without downtime. Outbound connections block private, loopback, link-local and CGNAT addresses by default and guard against DNS rebinding. Only trusted internal targets that match `GATEWAY_UPSTREAM_ALLOWLIST` (CIDR or exact host name) are allowed.
  - **Outbound credentials**: list `credentials`, issue a one-time plaintext token (`corgi_agt_*`, only its SHA-256 hash is stored), rotate and revoke.
- **Audit (`GET /v1/admin/audit`)**: admin changes in a workspace and consumers' subproject changes are written in the same transaction as their audit entry. If the audit write fails, the change is cancelled too. `actor.kind` is `human`, `consumer` or `system`, and `details` holds the main settings after the change, without credentials. For the trade-offs, see [ADR-0019](../adr/0019-borrow-from-agent-governance-toolkit.md) (Chinese).
- **Outbound reverse channel (`/v1/upstream/outbound/{connect,poll,send}`)**: authenticated with `Authorization: Bearer <agent_token>`. It supports a multiplexed WebSocket on one connection (`connect`) and automatic fallback to HTTP long polling (`poll` / `send`) behind restrictive proxies. It carries only a thin envelope (`frameType`, `correlationId`, `payload`) around standard A2A and extension payloads.

### Agent execution monitoring

The admin console uses six GET operations under `/v1/admin/monitoring` for live load, summaries, trends, task lists, single task history and anomaly hints. CSV export by POST is authorized again and audited. Projects look at external service results, published targets at task results, and upstream agents at each attempt. A success after reassignment still keeps the earlier failure. Hints are for reading only and leave routing, cost and agent contracts unchanged.

A reporting period includes its start and excludes its end. Calls and delegations count by acceptance time, completions and response time by completion time, attempts and reassignment rate by dispatch time, and upstream success rate and duration by attempt end time. Durations that cross the boundary keep their full length, and percentiles use the nearest rank of sorted valid observations. Consecutive failures are counted in order of end time and attemptId. A success resets the count and a cancellation does not add to it. When capacity observations have gaps or overlaps, no busy rate is estimated.

The Gateway authorizes by workspace and consuming project, and checks separately who may see shared capacity. Scheduling transactions record events, and worker or all backfills and aggregates them asynchronously. Apply Flyway up to V5 first, then upgrade the Gateway and admin console. Single-workspace reports use the workspace time zone. Reports across workspaces, or without a setting, use Asia/Taipei. See the [user guide and permissions](requirements/agent-monitoring/spec.md), and the [data flow and API](../requirements/agent-monitoring/architecture.md) and [upgrade and rollback](../requirements/agent-monitoring/plan.md) (both Chinese).

## Data plane and standard A2A extensions

Following the [protocol decision](../adr/0015-standard-data-plane-and-control-plane-split.md) (Chinese), consumers choose an entry point from the discovery result:

| Entry point | Behavior |
| --- | --- |
| `cardUrl` | Fetch the signed Agent Card and check interfaces and extensions |
| `a2aHttpUrl` | Append `/v1/message:send` or `/v1/message:stream`, and follow with `/v1/tasks/{taskId}` |
| `a2aJsonRpcUrl` | A2A v1.0 JSON-RPC 2.0 |
| `mcpUrl` | Project-level MCP Streamable HTTP. Call `tools/call` following the schema from `tools/list` |

The data plane also supports live SSE forwarding from direct agents (`SendStreamingMessage` / `SubscribeToTask`), standard multimodal Parts (`Text`, `File` by URL or raw, `Data`), task-level `rateLimitRps` and `maxConcurrency`, and budgets at four levels (Workspace, parent project, subproject, Access Client + API key).

### A2A extensions

- **Downstream**:
  - `https://corgi.internal/ext/receipt/v1`: both direct and outbound tasks receive a signed JWS execution receipt on completion. The payload names the executing agent in `agentId`. Consumers must keep the original canonical JSON bytes of the `data` result for [offline verification](contracts/a2a.md#verify-execution-receipts-offline).
  - `https://corgi.internal/ext/usage/v1`: when a consumer opts in, the ledger record of the most recent execution is attached to the Task. The agent reports it, the Gateway does not verify it, and it is not covered by the receipt signature. See [task usage](contracts/a2a.md#task-usage-usagev1).
  - `https://corgi.internal/ext/recovery/v1`: looks up a local outbound task by its original message key, even while the alias is paused. See [look up a task by message key](contracts/a2a.md#look-up-a-task-by-message-key).
  - `https://corgi.internal/ext/resources/v1`: a snapshot of the Skill and Harness versions loaded for this execution.
- **Upstream** (see [ADR-0018](../adr/0018-upstream-a2a-extensions-and-mcp-bridge.md) and the [upstream specification](../requirements/upstream-a2a-standardization/spec.md), both Chinese):
  - `https://corgi.internal/ext/agent-runtime/v1`: synchronized to Redis HA with outbound `register` / `heartbeat`. It declares `role`, `modelProfile`, `skills`, `maxSlots`, `availableSlots` and a local `crew[]`.
  - `https://corgi.internal/ext/manager-dispatch/v1`: lets an `AI Manager` query the roster of available Workers in the same project, including the parent's grants (`dispatch.roster`), and delegate subtasks with `parentTaskId` and `targetAgentId` / `requiredSkills` / `preferredModel`. A depth limit of `8` and loop checks are enforced. It keeps the `parent_task_id` lineage, releases slots while waiting for input in `input-required`, and cascades cancellation from the parent task.
  - `https://corgi.internal/ext/usage/v1`: optionally attached to the `metadata` of a final Task or Artifact. The Gateway records it idempotently in `billing_cost_ledger` in the same transaction as the completed state, for task-level cost reconciliation and delivery to consumers.

## Task states and fixed behavior

A rebuild must match the behavior below. Values that can be tuned per deployment are in [gateway.env.example](../../deploy/gateway.env.example), with defaults in parentheses here.

| Current state | Can move to |
| --- | --- |
| `submitted` | `working`, `failed`, `canceled`, `rejected` |
| `working` | `submitted` (redispatched after the lease expires), `input-required`, `completed`, `failed`, `canceled`, `rejected` |
| `input-required` | `submitted` (input received), `failed`, `canceled` |
| `completed`, `failed`, `canceled`, `rejected` | Final, no further change |

- **Versions and generations**: every state change increments the task version, and writes check it. Each claim creates a new attemptId, and reports from old generations are always refused.
- **Deadlines**: the task timeout (30 minutes) runs from acceptance and includes queueing, retries and waiting for input. When it expires, the task fails. When the attempt lease (3 minutes) expires, the task is queued again. If both expire together, the task timeout wins. The reclaim job runs every second, handles at most 100 per batch, and locks the task before checking the lease again.
- **Outbound sessions**: TTL 30 seconds, heartbeat 10 seconds, dispatch acknowledgement wait 2 seconds, long poll 25 seconds, and 8 MiB per WebSocket message.
- **Delegation and mounts**: at most 8 levels of delegation. Each agent mounts at most 16 resources with a combined 256 KiB of content.
- **Event delivery**: an event is written in the same transaction as the state change, and is delivered only to enabled endpoints in the same project that subscribe to its type. HMAC-SHA256 signs "timestamp.content", with both old and new signatures during rotation. Anything other than 2xx is a failure, and redirects are not followed. Retry intervals double from 30 seconds to 1 hour and stop after 24 hours. Delivery is at least once, and receivers deduplicate by `X-Gateway-Event-ID`.
- **Delivery concurrency**: a worker takes only as many deliveries as it can handle now. One slow endpoint uses one slot while the others continue.
- **Sign-in**: an admin session lasts 8 hours. After 10 failures for one account or 50 from one source within 15 minutes, 429 is returned.

### Cost of the hot path

These design choices decide data plane latency and must be kept in a rebuild. [TestHotPathCost](../../cmd/corgi-gateway/hot_path_test.go) checks the actual number of SQL queries and fails above the limit.

- **Authenticate once**: the workspace comes from the API key, and each request is authenticated once. Authorization is checked again while reading results and streaming.
- **Route once**: the authorization and routing result of a request is reused by the submission that follows, limited to the same session, action, alias and task. Availability checks only the target alias and does not list the whole catalog.
- **Reuse connections**: all direct calls share one connection pool. The outbound allowlist is still checked for each new connection.

| Operation | SQL query limit |
| --- | --- |
| Fetch an Agent Card | 4 |
| Query a task | 8 |
| Submit to a direct agent | 20 |
| Submit to an outbound agent | 25 |

## Code and data ownership

HTTP handlers do not write SQL, and table prefixes show the owner. Writes across domains are limited to four places that must finish in one transaction: the data plane's `store` recording direct tasks, attempts, artifacts and receipts (`scheduler_`), subproject grants (`identity_`), review approval (`catalog_`), and scheduling writing monitoring events (`monitoring_`).

| Directory | Responsibility | Table prefix |
| --- | --- | --- |
| `cmd/corgi-gateway` | Reads settings, assembles the four modes, starts and stops background work | None |
| `internal/controlplane` | REST routes, contract validation, admin sessions | None |
| `internal/dataplane`, `internal/protocol` | A2A and MCP entry points, rate limiting | None |
| `internal/connector` | Calls direct agents, upstream authentication and the shared connection pool | None |
| `internal/catalog`, `internal/registry`, `internal/cardmonitor` | Projects, upstreams, groups, publications, resources and Agent Cards | `catalog_` |
| `internal/identity` | Workspaces, clients, keys, roles and sign-in | `identity_` |
| `internal/governance` | Two-person review and audit | `governance_` |
| `internal/scheduler` (`dispatch`, `outbound`) | Tasks, attempts, delegation, the outbound channel and receipts | `scheduler_` |
| `internal/artifact`, `internal/mount` | Artifact I/O and digest checks, full Skill and Harness text at dispatch | None |
| `internal/billing` | Budget reservation, settlement and the usage ledger | `billing_` |
| `internal/events` | Transactional outbox and webhooks | `events_` |
| `internal/monitoring` | Event projection, capacity, rollups, queries and reports | `monitoring_` |
| `internal/platform` | Settings, database, Redis, HTTP, audit and logging | None |

Monitoring data flows one way, `events → facts → rollups`, and dispatch only writes events. Reads go through the authorized scope, `reader` for facts, and `report` for filtering and calculation. When a task list is sorted by time without attempt-type filters, the database paginates it. Other conditions read the whole period and then sort. Both paths must return the same results in the same order.

For the admin console's directories, components and pages, see the [design](../../DESIGN.md) (Chinese).

## Toolchain, open-source framework integration and runtime

- **Binaries**:
  - [corgi-gateway](../../cmd/corgi-gateway/main.go): four modes, `all`, `control-plane`, `data-plane` and `worker`, each with `/healthz` for liveness and `/readyz` for readiness. `worker` exposes only health checks. `control-plane` also initializes object storage, scheduling and accounting writes, so that final outbound results can be stored and receipts signed.
  - [corgi-bridge](../../cmd/corgi-bridge/main.go): one lightweight bridge with two modes, `mcp` (a stdio MCP server whose token stays inside the Bridge process and is never exposed to the LLM) and `a2a-proxy` (forwards to a native A2A v1.0 endpoint on a private network).
  - [corgi](../../cmd/corgi/README.md): the consumer CLI, which wraps the Go SDK's `discover`, `subproject`, `a2a` and `verify-receipt`.
- **Open-source framework integration**: a standard [SKILL.md](../../skills/corgi-agent/SKILL.md) (Chinese), the [upstream integration guide](guides/upstream-agent-integration.md), and runnable examples for [OpenCode](../../examples/upstream-opencode/README.md), [Pi](../../examples/upstream-pi/README.md), [Hermes](../../examples/upstream-hermes/README.md) and [Freehand](../../examples/upstream-freehand/README.md).
- **Persistence**: PostgreSQL HA stores grants, unified upstream targets (`catalog_upstream_agents`), agent credentials (`scheduler_agent_credentials`), task lineage and the ledger (`billing_cost_ledger`). Redis HA manages `session:agent:*` and `runtime:agent:*` (both with `GATEWAY_REDIS_KEY_PREFIX`), Lua scripts that atomically take, release and compare-and-delete slots, and the live event channels `task:events:*`. MinIO stores shared artifacts. Only Flyway may run DDL, and schema changes are added as new version files after [V1](../../db/migrations/V1__baseline.sql).

Acceptance must cover [cross-tenant denial](../../examples/subproject-provisioning/README.md), the [upstream integration flow](guides/upstream-agent-integration.md), [failure scenarios with several instances](architecture/execution.md) and the contract tests of all three SDKs.
