# On-premises HA execution and acceptance

English | [繁體中文](../../architecture/execution.md)

The [four modes](../../../cmd/corgi-gateway/README.md) share one set of [Flyway migrations](../../../db/README.md) and secret settings. Run `migrate` and `validate` on an empty database before starting services. All replicas must use the same `GATEWAY_PUBLIC_URL`, `GATEWAY_KEY_ID`, `GATEWAY_SIGNING_SEED`, versioned static encryption keys (`GATEWAY_ENCRYPTION_KEYS` or `GATEWAY_ENCRYPTION_KEY`) and `GATEWAY_UPSTREAM_ALLOWLIST`.

## Routing and state across replicas

- **Load balancing and routing**:
  - Put at least two `all` replicas behind a load balancer, or provide redundancy for `control-plane`, `data-plane` and `worker` separately. The proxy must overwrite `X-Forwarded-Proto`, keep the external prefix information and strip the deployment prefix when forwarding to the Gateway.
  - When the roles are split:
    - `GET /v1/projects/{projectIdOrSlug}/agents` (including `/{alias}`), the admin console's `/v1/admin/*`, `/v1/.well-known/jwks.json`, subproject provisioning and the outbound reverse connection `/v1/upstream/outbound/{connect,poll,send}` go to the **Control Plane**. `/v1/upstream/outbound/connect` must support WebSocket `Upgrade` without a write timeout, and the proxy timeout for `/poll` long polling should be above 30 seconds.
    - `/{alias}/.well-known/agent-card.json`, `/http/*`, `/a2a` and `/v1/projects/{projectId}/mcp` go to the **Data Plane**. Allow A2A SSE, turn off stream buffering and adjust the proxy's idle timeout.
  - Control Plane mode also mounts object storage, scheduling and accounting. When an outbound `a2a.event` is final, it can store the result in MinIO, sign the `receipt/v1` JWS and record `usage/v1` in the same transaction as the completed state. If the ledger write fails, only that usage record is dropped and the task still completes.
- **PostgreSQL HA (Patroni, PgBouncer)**: stores grants, unified upstream targets (`catalog_upstream_agents`), agent credentials (`scheduler_agent_credentials`), task lineage (`parent_task_id`), Attempt leases and `billing_cost_ledger`. Scheduling uses short transactions. The background `worker` (`ExpiryReaper`) reclaims expired leases, releases outbound slots and unsettled reservations, delivers webhook events from the transactional outbox (taking only what it can handle now, so a slow endpoint does not hold up others), and regularly compares the Agent Cards of direct agents. Comparisons are claimed through database rows, so several `worker` instances never read the same Card twice.
- **Redis HA**: used for rate limiting across replicas (task-level `rateLimitRps`), live event push and outbound hub coordination. With Sentinel, also set `GATEWAY_REDIS_MASTER`, plus `GATEWAY_REDIS_PASSWORD` and `GATEWAY_REDIS_SENTINEL_PASSWORD` as needed. All `control-plane`, `data-plane` and `all` replicas use the same MinIO cluster and bucket.
  - **Session and slot keys**: `session:agent:<ws>:<proj>:<agent>` (records `<instanceID>:<sessionID>`, TTL 30 seconds) and `runtime:agent:<ws>:<proj>:<agent>` (the `agent-runtime/v1` snapshot with `availableSlots`/`maxSlots`, TTL 30 seconds).
  - **Channels between instances**: `outbound:cmd:<instanceID>` (sends `a2a.request` / cancellation), `outbound:ack:<attemptID>` (the slot is released and the task reset only if delivery is unconfirmed after 2 seconds and no claim hold exists) and `task:events:<taskID>` (live push across replicas, so the Data Plane can update SSE).
  - **Atomic Lua scripts**: `HUB_CLAIM_SLOT` checks the connection and takes from `availableSlots` atomically. `HUB_RELEASE_SLOT` returns the slot on completion, on entering `input-required`, or when an unclaimed lease is reclaimed. `HUB_UNREGISTER_SESSION` uses compare-and-delete, so closing an old connection cannot remove a session that has just reconnected.

## First submission, execution leases and event recovery

For the first local dispatch, the scope and messageId reserve the task in the same transaction that creates it. Competitors wait for the unique key decision, then read the original task back with a new READ COMMITTED query. Deleting the task deletes the key too. Do not extend this guarantee to remote forwarding or supplementary input. For how to call it, see [first submission and resending](../guides/consumer-integration.md#first-submission-and-resending).

Executors tell generations apart by attemptId and the version of the working task. Lease renewal checks the agent, publication project, version and expiry against the PostgreSQL clock. An expired lease cannot be revived, and an extension cannot pass the task deadline. The reclaimer locks the task and checks the lease again, so it does not reassign work that has been renewed. WebSocket progress must also match the session that claimed the work. Ordinary heartbeats, messages without a generation and long polls do not grant renewal.

When its subscription drops, the Gateway backs off, reconnects and catches up from the persisted state. Events are only notifications. A missing notification does not mean the work failed. Acceptance must tell these three durations apart.

- When a task was **accepted but the reply was lost**, another replica gets the original task with the same key. The test uses two connection pools and closes one. It does not simulate a database primary failover.
- When the **consumer holding the task fails**, the 10-second target is for taking over responsibility for tracking it. An unknown result must not be made up for with another inference.
- When a **running agent is lost**, work is reclaimed by the Attempt lease and task deadline. Takeover by a consumer does not shorten a valid execution lease.

## Acceptance checklist for a test environment

1. **Outbound reverse connection, reconnection and lease reclaim**:
   - Connect to `/v1/upstream/outbound/connect` with `corgi-bridge` (`mcp` or `a2a-proxy`) and Bearer `<agent_token>`. Also test automatic fallback to `/poll` + `/send` with WebSocket disabled.
   - Verify that reconnection does not delete the new session, and that the `worker`'s `ExpiryReaper` reclaims expired Attempts and releases slots and unsettled budget reservations.
2. **Manager dispatch (`manager-dispatch/v1`), `input-required` and cascading cancellation**:
   - Have an `AI Manager` query the roster of available Workers in the same project (including the parent's grants) and delegate subtasks by `requiredSkills` / `preferredModel`. Verify the `parent_task_id` lineage and depth limit (`8`).
   - Verify that pausing in `input-required` releases the Worker's slot at once and that input resumes the work, and that cancelling a parent task cancels all running subtasks.
3. **Direct agent security boundary and live SSE**:
   - Verify Bearer / API Key Header / OAuth2 authentication and decryption with several rotated key versions in `GATEWAY_ENCRYPTION_KEYS` (`v<N>:<ciphertext>`).
   - Verify that private networks and DNS rebinding are blocked by default and only targets matching `GATEWAY_UPSTREAM_ALLOWLIST` are allowed. With a standard A2A server, verify live SSE forwarding for more than 90 seconds and multimodal Parts.
   - Change the upstream Agent Card after publication. Verify that `cardCheck` becomes `drifted`, only one audit entry is left and the Card seen by clients does not change.
4. **Consistency across replicas, receipts, reconciliation and tenant isolation**:
   - Start streams and query the same task from different replicas in turn. Verify the result, [offline verification](../contracts/a2a.md#verify-execution-receipts-offline) of `receipt/v1`, and that `usage/v1` is recorded in `billing_cost_ledger`.
   - Test task-level `rateLimitRps` / `maxConcurrency` limits and webhook retries, and run the [subproject isolation](../../../examples/subproject-provisioning/README.md) and unauthorized credential tests. Record availability, recovery time and refusals.

These are the acceptance conditions for the [architecture goals](../../adr/0016-on-prem-ha-modular-monolith.md) and the [pure agent gateway decision](../../adr/0017-pure-agent-gateway-no-llm-proxy.md) (both Chinese). Measured records of each environment are kept outside version control.

## Subtasks and reading results

The delegating side subscribes first, then reads state and version by workspace, project and task. Intermediate progress does not load results. The full snapshot is taken only at a final state or while waiting for input, and the version is checked again so that an outdated result is not delivered while input arrives. When notifications drop, it backs off and reconnects, and continuous progress does not delay the periodic check. The test case with 100 progress updates loads one full snapshot. Real throughput cannot be inferred from it.

Results are first collected in database order and the connection is released. External objects are then read in order and their digests checked. Each is limited to 32 MiB, and the whole batch shares a 30-second budget, or the caller's deadline if shorter. A failure delivers no partial results. The limit per item is not a memory limit for the batch. High-concurrency peaks and object storage primary failover are verified separately in H6 and H7.

## Ownership of outbound tasks

The scheduler adds the task's workspaceId, projectId, actual claiming agentId and alias to the top level of the `a2a.request` envelope. The Bridge handles dispatches and cancellations in the order received and skips stale generations when claiming. Reports and slot releases must match the current attemptId. The Gateway still makes the final decision on leases and authorization. See the [integration contract](../guides/upstream-agent-integration.md).

After a managed agent claims work, Redis holds capacity by publication project, agent and attemptId, and the hold does not expire with the session or lease. The availability reported at registration and heartbeat is capped at maxSlots minus the number of holds. Cancellation moves the original attempt to waiting-to-stop and blocks late delivery. The Gateway first validates and stores the agent's observations of exit and local release, then checks the generation with Lua and removes the hold. If the Redis write fails, the agent must resend its original observations. stop/v1 proves local release. Actual dispatch capacity is verified separately by ClaimSlot.
