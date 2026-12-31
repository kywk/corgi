# Direct Agent contract (direct upstream A2A)

English | [繁體中文](../../../contracts/remote-agents.md)

In the pure agent gateway architecture (option B), the old company directory (`/company-agents`), `remote-agents`, `provider.grant.write` and the `connector` tunnel have been removed and replaced by project-scoped **Upstream Agents** (`connectionMode: "direct"`). For the full request and response schemas, see [OpenAPI 3.1](../../../contracts/openapi-v1.json).

## Registration, probing and two-person review

The admin path is `/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents`.

| Operation | `operationId` | Description |
| --- | --- | --- |
| `POST .../upstream-agents/probe` | `probeUpstreamAgentCard` | Probes the remote `cardUrl` on the spot, including authentication and the SSRF allowlist. Returns `valid`, `endpoint`, `agentCard`, `interfaces[]` and `extensions[]`. |
| `POST .../upstream-agents` | `createUpstreamAgent` | Creates an upstream agent with `connectionMode: "direct"` (`alias`, `role`, `endpoint`, `authType`, `authConfig`, `credential`, `capacity`). With `cardUrl`, the Card is read and stored. If `endpoint` is also given, it is the address used for calls. |
| `PUT .../upstream-agents/{agentId}` | `updateUpstreamAgent` | Updates settings with optimistic locking (`expectedRevision`). `credential: ""` or `null` explicitly clears the stored credential. With `cardUrl`, the Card is read again and a new version awaiting review is created. Without `endpoint`, the current endpoint is kept. |
| `POST .../reviews` / `.../approve` | `requestReleaseReview` / `approveReleaseReview` | Submits and approves a [two-person review](../guides/agent-publication.md) (the approver is not the requester). Once approved, the matching `catalog_published_targets` is enabled immediately for consumer discovery, with `kind` mapped to `"remote"`. |

## Agent Card comparison

In `worker` and `all` modes, the `cardUrl` of published agents is read every `GATEWAY_CARD_CHECK_INTERVAL` (15 minutes by default) and compared field by field with the original content stored with the approved version. Several instances never compare the same Card twice.

- The result is in `cardCheck` in the list and details. `status` is `matched`, `drifted` (the content differs) or `failed` (it could not be fetched). `changes` lists the top-level fields that differ, and `revision` is the approved version compared against.
- If a difference was found earlier and the Card then becomes unreachable, the status stays `drifted` with an `error`.
- When the content first differs or changes again, an `upstreamAgent.cardDrifted` audit entry is left. When it matches again, `upstreamAgent.cardRestored` is left. If the Card cannot be fetched, only `cardCheck` is updated.
- The comparison does not affect dispatch, and clients keep using the approved Card. To adopt the new content, include `cardUrl` in an update and submit it for review.
- The stored credential is sent only if `cardUrl` has the same origin as the approved endpoint and the endpoint has not changed. Otherwise the Card is read without a credential. When an update reads the Card again, only the `credential` in that request is used.
- Agents that are unpublished, disabled or without a `cardUrl`, and Outbound Agents, are not compared.

## Upstream authentication, encryption at rest and SSRF protection

- **Upstream authentication (`authType`)**: supports `none`, `bearer`, `api_key_header` (a custom header that may not overwrite `Host` / `Content-Length` / `Content-Type`) and `oauth2_client_credentials` (tokens are cached in memory, with one retry on a 401).
- **Versioned encryption at rest**: `credential_ref` is encrypted with AES-256-GCM using the highest key version in `GATEWAY_ENCRYPTION_KEYS`, in the form `v<N>:<base64>`, and bound to `(workspaceId, projectId, agentId, endpoint)` of `catalog_upstream_agents` as AAD. Keeping old key versions allows rotation without downtime.
- **SSRF protection and internal networks**: outbound connections block RFC1918, loopback, link-local, CGNAT and DNS rebinding by default. A direct agent on an internal network or `http://` can be reached only if the deployment's `GATEWAY_UPSTREAM_ALLOWLIST` (CIDRs or exact host names, separated by commas or spaces) matches the target. Webhook delivery (`SafeDialContext`) always keeps the default refusal and does not use this list.

## Live streaming, multimodal content and receipts

- The Gateway talks to direct agents with the standard A2A v1.0 `SendStreamingMessage` / `SubscribeToTask`, forwards `TaskStatusUpdateEvent` and `TaskArtifactUpdateEvent` live to downstream SSE, and supports the standard `Text`, `File` (URL / raw) and `Data` Parts.
- When a task completes, `scheduler_task_attempts` and `scheduler_task_artifacts` are created and an `https://corgi.internal/ext/receipt/v1` JWS execution receipt is signed. `agentId` is the Upstream Agent that ran it.

## Task cost and reconciliation

`GET /v1/admin/costs` lists task-level quotas and optional `https://corgi.internal/ext/usage/v1` reconciliation records (stored in `billing_cost_ledger`) within the visible scope. See [OpenAPI 3.1](../../../contracts/openapi-v1.json) and the [upstream integration guide](../guides/upstream-agent-integration.md). The old `POST P/remote-cost-reconciliations` and LLM model pricing have been removed.
