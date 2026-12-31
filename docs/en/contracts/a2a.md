# A2A 1.0 and MCP for consumers

English | [繁體中文](../../../contracts/a2a.md)

List the Agents and Groups you may use through the [discovery API](../../../contracts/openapi-v1.json). The catalog supports `If-None-Match`. On a 304, reuse the cache for the same identity, project and page. After getting `cardUrl`, keep the deployment prefix and canonical Project ID, [verify the Agent Card's JWS](#verify-card-signatures) and choose an interface from `supportedInterfaces`. Cards and operations use `Authorization: Bearer <access_token>`.

## Interfaces and tasks

The paths below are relative to `/v1/projects/{projectId}/agents/{alias}`.

| Operation | Path |
| --- | --- |
| Signed Agent Card | `GET /.well-known/agent-card.json` |
| Extended Card, by permission | `GET /http/v1/card` |
| Send a message, SSE stream | `POST /http/v1/message:send`, `POST /http/v1/message:stream` |
| Query and list | `GET /http/v1/tasks/{taskId}`, `GET /http/v1/tasks` |
| Cancel and subscribe | `POST /http/v1/tasks/{taskId}:cancel`, `POST /http/v1/tasks/{taskId}:subscribe` |
| Push settings | `POST`, `GET` and `DELETE` share `/http/v1/tasks/{taskId}/pushNotificationConfigs` |
| JSON-RPC 2.0 | `POST /a2a` with `application/json` |

```http
POST /v1/projects/project1/agents/summary/http/v1/message:send HTTP/1.1
Host: gateway.example.invalid
Authorization: Bearer <access_token>
A2A-Version: 1.0
A2A-Extensions: https://corgi.internal/ext/receipt/v1, https://corgi.internal/ext/resources/v1, https://corgi.internal/ext/usage/v1
Content-Type: application/a2a+json

{"message":{"messageId":"notes-first","role":"ROLE_USER","parts":[{"data":{"text":"Synthetic notes"}}]},"configuration":{"returnImmediately":true}}
```

The current [Gateway](../../../internal/dataplane/a2a/task.go) requires ROLE_USER, a non-empty messageId and a single data part. Streaming uses the same body, sent to `message:stream` with `Accept: text/event-stream`. See [streaming and timeouts in the SDKs](../guides/consumer-integration.md#streaming-with-the-sdks).

After getting `task.id`, query `status.state` with the same identity, project and alias. If the stream breaks, query first and subscribe again only if the task has not ended. On `TASK_STATE_INPUT_REQUIRED`, keep `taskId` and `contextId` and send the input with a new `messageId`. After completion, read the result from `artifacts[].parts[]`.

## Look up a task by message key

`https://corgi.internal/ext/recovery/v1` is an optional extension of the existing HTTP+JSON ListTasks. It is declared in the signed Agent Card only when the caller has read access and the published target is certain to use only local outbound execution with lookup by key. A Card is not served while the alias is paused, but lookup still works. See [lookup while paused](#lookup-while-paused).

```json
{"uri":"https://corgi.internal/ext/recovery/v1","params":{"lookupByMessageId":true,"retention":"taskLifetime"}}
```

If the reply to a submission is lost before you have a taskId, send the UTF-8 bytes of the original messageId in unpadded base64url. Below, `bW0tMQ` is `mm-1`. This operation looks up a single task and must not include filter, sort or page parameters. Keep the original identity, tenant, Project and Alias.

```http
GET /v1/projects/project1/agents/summary/http/v1/tasks?pageSize=1 HTTP/1.1
A2A-Version: 1.0
A2A-Extensions: https://corgi.internal/ext/recovery/v1
Corgi-Message-Id: bW0tMQ
```

A successful response must echo the URI in A2A-Extensions. Check both Corgi-Lookup and tasks in the JSON. Both must hold.

| Corgi-Lookup | tasks | What to do |
|---|---|---|
| found | One task summary with an ID | Use the ID to query, verify the result or subscribe again |
| unknown | Empty array | Keep it unconfirmed and reconcile with capped backoff. A deleted, uncommitted or never accepted task may all give this result |

Do not use the response if the Card did not declare the extension, the echo is missing, the results contradict each other or permissions changed. Whatever the failure, never treat the first item of an ordinary task list as the original task. If you know the ID, use the standard GetTask and SubscribeToTask directly, without this extension.

### Lookup while paused

If the caller still has `read` permission, an accepted task can be found by its original message key in all these states, for the keys of both first submissions and supplementary input: a member is disabled, a group is disabled, a member's credential is revoked, the published target is disabled, or a new version has been published. Whether it was local outbound depends on the published version when the task was created, not on whether the member is disabled now. Tasks run by a direct agent do not record message keys and cannot be found. The request is refused if the target is not local outbound, and returns `unknown` after a direct member of a group is disabled.

| Situation | Result |
|---|---|
| Task found | `found` |
| Not found, the target still resolves (including shown as `paused` in the catalog) and is local outbound | `unknown` and an empty array |
| Not found, the target no longer resolves, for example because it was disabled | The same error as other operations |

Only lookup is relaxed. A paused alias still serves no Card and accepts no new messages or input. No task is found once the credential is revoked, `read` permission is lost, or the Client, Tenant or Project differs.

In this state, lookup support cannot be confirmed from the Card. Verify the Card before submission and record whether it declares this capability, then look up directly when reconciling. The SDKs do this with `RecoverTask` (Go) or `recoverTask` (Java, Node.js), which neither read nor verify the Card.

### Scope of message keys

First submissions and supplementary input share one key space within a Workspace, Project, Client and Tenant. Each of the two operations should have its own key. The same key must keep the same action, alias, contextId, target taskId and data. Repeated input does not restart the task, and a content conflict is identified by idempotency_conflict. Keys are deleted with the task. Remote forwarding is outside this guarantee.

A first local submission checks authorization and rate first, then the operation key decides whether to create a task. Only new tasks check the concurrency limit, and the operation key and task are written in the same transaction. If the limit refuses it, both are rolled back. Replays of the same operation are still rate limited.

## Optional A2A Extensions

The Agent Card declares what it supports in `capabilities.extensions`. Consumers list the URIs they need in the `A2A-Extensions` request header, one or several. This is a fragment of a Card.

```json
{
  "capabilities": {
    "extensions": [
      {"uri": "https://corgi.internal/ext/receipt/v1", "required": false},
      {"uri": "https://corgi.internal/ext/resources/v1", "required": false},
      {"uri": "https://corgi.internal/ext/usage/v1", "required": false}
    ]
  }
}
```

Returned data uses the full URI as a key in the Task's `metadata`. The fields below are illustrative, with placeholders for signatures and digests.

```json
{
  "metadata": {
    "https://corgi.internal/ext/receipt/v1": {
      "receiptId": "receipt1",
      "taskId": "task1",
      "attemptId": "attempt1",
      "agentId": "node1",
      "outputSha256": "<sha256>",
      "issuedAt": "2026-12-01T08:00:00Z",
      "jws": "<compact-jws>"
    },
    "https://corgi.internal/ext/resources/v1": {
      "skills": [{"resourceId": "res_2", "slug": "summary", "revision": 3, "sha256": "<sha256>", "confirmed": true}],
      "harnesses": [{"resourceId": "res_1", "slug": "format", "revision": 7, "sha256": "<sha256>", "confirmed": false}]
    },
    "https://corgi.internal/ext/usage/v1": {
      "attemptId": "attempt1",
      "modelProfile": "model-a",
      "inputTokens": 1200,
      "outputTokens": 0,
      "estimatedCost": "0.0125",
      "currency": "USD"
    }
  }
}
```

- **Execution receipt**. The consumer gets `GET /v1/.well-known/jwks.json` from a trusted Gateway, chooses the public key by `kid` and verifies the JWS offline. Check the signed content, task identifier and digest of the actual output. If the receipt is missing or verification fails, the result must not be marked as verified.
- **Task resource record**. Lists the fixed Skill and Harness versions given to the agent in the most recent execution. `confirmed` true means the executor received the full text, its own digest matches the record, and it states that it was used for that execution. false means the executor did not report, which does not affect the task result. The record contains no content and has no offline signature. It does not change when a resource gets a new version later.
- **Task usage**. The model, token counts and estimated cost reported by the agent for the most recent execution. See [task usage](#task-usage-usagev1).

### Task usage usage/v1

The agent reports its own usage. The Gateway only checks the format and records it in the ledger. It does not verify the numbers, and they are not covered by the execution receipt's signature. Do not treat them as a bill or as undeniable evidence.

- `estimatedCost` is a decimal string, provided together with `currency`. Calculate with a decimal type and avoid converting to floating point.
- `modelProfile`, `inputTokens` and `outputTokens` are omitted when not reported, and shown as 0 when 0 was reported.
- When there is no record, the whole key is omitted. This does not mean free. The agent may not have reported, the format may be invalid, the ledger write may have failed, or the task may not be `TASK_STATE_COMPLETED`. Failed, cancelled and rejected tasks record no usage.
- Only the most recent execution counts. If it has no record, an earlier one is not used instead. Delegated subtasks are recorded separately and are not added to the parent task.
- The ledger is written in the same transaction as the completed state. Once you read the completed state, usage is final. A failed ledger write does not affect completion.
- Submission, lookup, lists, completion events in streams and resubscription return the same content, over both HTTP+JSON and JSON-RPC. Lookup by message key negotiates only `recovery/v1`. Query again with the task ID to read usage.
- When enabled, this key only ever holds the ledger's record. Data under the same name sent by an upstream in stream events is removed first. Without this URI, the response is the same as before.

## Verify Card signatures

The Gateway signs Agent Cards with `a2acrypto` from [a2a-go](https://github.com/a2aproject/a2a-go) v2.9.0, as detached JWS. Verify as follows.

1. Get `GET /v1/.well-known/jwks.json` from a trusted Gateway, and keep the original bytes of the Card response.
2. Remove the top-level `signatures` from the Card and convert the rest to canonical form under [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785) (JCS). Object keys are sorted by UTF-16 code unit. Numbers are computed as binary64, so an integer with an absolute value above 2^53 may give the same signed content as its neighbor. Do not use such integers for important information in a Card.
3. Check each entry in `signatures[]`. The decoded `protected` must have `alg` of `EdDSA` and a non-empty `kid`, which selects an OKP / Ed25519 key from step 1. The signed content is `protected` + `.` + the unpadded base64url of the canonical form. One valid signature is enough.

The SDKs perform steps 2 and 3 with `VerifyCard` (Go), `Card.verify` (Java) and `verifyCard` (Node.js), under the same rules.

- `jku` is ignored, and no key is downloaded based on the Card's content. A signature whose `protected` contains `crit` or `b64` is invalid.
- These always fail: invalid UTF-8, a byte order mark (BOM), a lone surrogate, a duplicate key at any level, a number outside the binary64 range, anything after the JSON, or an empty key set.

## Resources sent to executors resource-mount/v1

When a published agent version mounts Skills or Harnesses, the Gateway includes their full text under the key `https://corgi.internal/ext/resource-mount/v1` in the `metadata` of the A2A Message it sends. This applies to first submissions, supplementary input, redispatch and delegation. Outbound agents read it from `message.metadata` in `a2a.request`. A direct agent must declare this URI in `capabilities.extensions` of its Agent Card before mounts can be configured.

```json
{
  "resources": [{
    "kind": "harness", "resourceId": "res_1", "revision": 7, "slug": "format", "name": "Output format",
    "sha256": "<SHA-256 of text>", "contentFormat": "text/plain", "text": "<full text>", "requiredTools": []
  }]
}
```

- The array order is the reading order. `kind` is `harness` or `skill`. `requiredTools` lists the tool names the content needs, for the executor to check.
- An agent version has at most 16, with at most 262,144 bytes of text combined. Without mounts, the key is absent.
- Before use, compute the SHA-256 of the UTF-8 bytes of `text` and compare it with `sha256`. If they differ, report the task as failed and do not use the content.
- The executor reports the versions it loaded under the same key. Outbound agents put it in the event's `metadata`, and direct agents in the `metadata` of a Task, Message or stream event: `{"loaded": [{"resourceId": "res_1", "revision": 7, "sha256": "<your own value>"}]}`.
- Reporting is optional and may be split into several messages. Only items that match the record of that execution are marked confirmed, and the rest are ignored. Reports after the execution ends have no effect.
- If a returned Task, Message or artifact contains this key, the Gateway removes it before passing it to the consumer.

## Verify execution receipts offline

1. Send `A2A-Extensions: https://corgi.internal/ext/receipt/v1` when querying the completed task. Keep the value under that URI in the Task metadata, the expected taskId, a trusted JWKS and the original bytes of the result.
2. The [scheduler](../../../internal/scheduler/receipt.go) produces canonical JSON from the value normalized by PostgreSQL jsonb. Object keys are sorted recursively, array order is kept and extra whitespace removed. A number such as `1e3` may become `1000`. For verification, take the UTF-8 bytes of the `artifacts[].parts[].data` value itself from the HTTP response, without outer fields or newlines. Keep the original escapes and the precision of large integers. Do not use the finish body or serialize a parsed SDK result again. `GetTaskRaw` / `getTaskRaw` in the SDKs return the original response, and `OutputData` (Go), `Receipt.outputData` (Java) or `outputData` (Node.js) extract the original content of each `data`.
3. Pass `(receipt, jwks, taskId, output)` offline to `corgi.VerifyReceipt` in [Go](../../../sdks/go/README.md), `Receipt.verifyReceipt` in [Java](../../../sdks/java/README.md) or `verifyReceipt` in [Node.js](../../../sdks/node/README.md). Only true means that the Ed25519 signature, signed fields, task ID and outputSha256 all match.

## Artifact downloads and MCP

Large artifacts use the `GET /artifacts/download?project=...&task=...&artifact=...&part=...&expires=...&sig=...` URL provided by the Gateway. Confirm the origin, deployment prefix and canonical project ID, then download with the original identity's Bearer token and keep the signature parameters.

MCP clients connect to `/v1/projects/{projectId}/mcp` (Streamable HTTP), discover tools and their input and output structure with `tools/list`, and call them with `tools/call`. Use asynchronous tasks only after both sides negotiate MCP Tasks. When a consumer provides tools, it can expose a standard MCP server or use the A2A supplementary input flow above. Never forward consumer credentials upstream.

## Outbound stop evidence stop/v1

The smallest counterexample is a Worker that keeps its process and local slot after claiming. The cancellation succeeds and lookup returns TASK_STATE_CANCELED, yet the process still responds. Even after it exits, the slot may stay locked. The scheduler's finished_at, Redis capacity, the cancellation response and an ACK all fail to prove actual reclaim.

The Gateway makes its best effort to send operation=cancel to the original session. A trusted outbound supervisor must save the claim identifiers, confirm that the process has exited, and report over the authenticated WebSocket or long poll. After confirming that the local slot is released and can be claimed again, it sends the same data plus releasedAtMs. Times are UTC Unix milliseconds, and the second report can combine both observations. Resending the same observation is safe, and conflicts must not overwrite it.

```json
{"frameType":"execution.stop","correlationId":"a","payload":{"projectId":"consumer","taskId":"t","attemptId":"a","stoppedAtMs":1790000000000,"releasedAtMs":1790000000100}}
```

In Task.metadata["https://corgi.internal/ext/stop/v1"], from GetTask or lookup by messageId, the Gateway provides taskId, attemptId, agentId (the authenticated agent) and canceledAtMs, and adds stoppedAtMs and releasedAtMs only after a trusted report. It is provided only for local outbound tasks that had exactly one execution at cancellation. A missing task, denied access, a final state other than cancelled, mismatched identifiers, missing times, wrong order or several attempts all remain unconfirmed. The trust boundary is a trusted Gateway connection plus the managed agent's observations of its own process and slot. There is no offline signature. Direct and remote agents, and agents that do not implement reporting, cannot be confirmed. Consumers separately check external side effects and subtasks.

Every write of execution.stop checks the connection's original credential, agent identity and enabled scope again. After revocation, rotation or expiry, an old WebSocket cannot add or complete observations even while connected. Existing evidence is kept, and missing items stay unconfirmed. The same agent can reconnect with a valid credential, register and resend its original observations.

### Outbound claims and cancellation redelivery

Before starting work, a managed host sends a claim over the connection that dispatched it. correlationId is a separate request identifier. version in the example comes from a2a.request.

```json
{"frameType":"execution.claim","correlationId":"c","payload":{"projectId":"consumer","taskId":"t","attemptId":"a","version":2}}
```

The Gateway checks it against the original dispatch, signed-in agent, project, version and valid lease, and writes the first claim time to outbound.dispatch. Execution may start only after an ACK with the matching taskId and attemptId and status=claimed. For a single attempt, GetTask and lookup by messageId provide taskId, attemptId, agentId and claimedAtMs in metadata under `https://corgi.internal/ext/claim/v1`. This proves that the managed host claimed the work, not that a model started. The dispatch delivery ACK, progress and stop never create a claim.

Cancellation uses cancel in a2a.request. The ACKs of register and heartbeat may include a cancellations array, each with projectId, taskId and attemptId, so the same agent can catch up after reconnecting or missing one. Handle repeated notices idempotently. Claimed capacity is held across connections. A cancellation, timeout, report of exit alone or heartbeat does not return it. The Gateway returns it once, only after execution.stop for the original generation has both a valid exit time and local release time. On release_pending, resend the original values. An agent that does not support stop reports needs manual reconciliation after a cancellation.

The recorded ACK of execution.stop returns taskId, attemptId and the stoppedAtMs submitted this time, plus releasedAtMs if it was included. Supervised mode compares every field, so an old ACK with the same correlationId is not mistaken for success of the second stage.
