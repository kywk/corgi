# From REST discovery to standard calls

English | [繁體中文](../../guides/consumer-integration.md)

The three SDKs follow the [v1 compatibility promise](../../adr/0021-freeze-v1-contract-at-rc1.md#sdk-版本與相容承諾) (Chinese). The Go module has its own version numbers and has kept its public interface and behavior since v0.1.0.

First ask an administrator to [create a project and published target](new-project.md). The backend gets `CORGI_TOKEN` (a workspace API key) from a secret manager and never gives it to a browser. When an [upstream agent](upstream-agent-integration.md) (outbound or direct) runs a task, it receives the input most recently sent. An outbound Attempt has a default lease of 180 seconds, and consumer SDKs do not need to pass `leaseSeconds`.

A key issued in the admin console must satisfy the project grants of both the Access Client and the key. Discovery needs `discover` and calling needs `invoke`. If targets are restricted, only published aliases allowed by both can be used. If a credential is refused, first check whether the key is suspended, expired or revoked, then check the project, action and target. All three SDKs keep using Bearer in the same way.

The parent project's policy decides who may create subprojects. If it is not set, `GATEWAY_SUBPROJECT_CREATORS` applies. Each parent project can have at most 100 unarchived subprojects by default. On a 403, check permission to create, the subproject grant and the API key scope. On a 409, check the limit, the identifier and the version. See [subproject authorization](subproject-consumer.md).

The four examples share these environment variables. Replace them with values for your test environment.

```sh
export CORGI_URL=https://gateway.example.invalid/gw
export CORGI_PROJECT=prj_00000000-0000-4000-8000-000000000001
export CORGI_ALIAS=notes
```

## 1. Discover with a Bearer credential

```sh
curl -i -H "Authorization: Bearer $CORGI_TOKEN" \
  "$CORGI_URL/v1/projects/$CORGI_PROJECT/agents"
curl -fsS -H "Authorization: Bearer $CORGI_TOKEN" \
  "$CORGI_URL/v1/projects/$CORGI_PROJECT/agents/$CORGI_ALIAS"
```

After a subproject is created, the API key used can immediately discover and call the parent's approved, enabled targets with the returned subproject ID. Other keys do not gain access to it, and a subproject cannot create subprojects. Task execution checks Upstream Agent eligibility by where the publication comes from, and tasks and receipts belong to the subproject. In discovery, `kind` is `managed` for an Outbound Agent, `remote` for a direct agent and `group` for a group.

The discovery URL for one alias has no trailing slash and returns 200 JSON directly. A subproject's availability includes the parent's approved, enabled and visible published targets, and the subproject's own publication wins if names match. It is `AVAILABLE` when all are available and `PENDING_CONFIGURATION` when nothing is configured.

The list returns `items`. Next time, send the ETag unchanged in `If-None-Match`. On a 304, reuse the cache for the same identity, project and query. Clear the cache when you change keys or tenants. Discovery accepts an ID or slug. After that, keep using the canonical ID and deployment prefix in the returned URLs. Choose only targets with `status=available`. `paused` means the target is out of service, for example because a member is disabled, or because a direct agent's address changed and the new version is not approved yet. Prepare the input according to `businessContractSchema`. `resources` lists the Skill and Harness versions used by the target, without their content. Ignore fields and enum values you do not recognize, because versions after v1 may add them. After successful discovery, every execution still has to be authorized.

## AI agents using A2A or MCP

### A2A v1.0

Use the thin client for [Go](../../../sdks/go/README.md), [Node.js](../../../sdks/node/README.md) or [Java](../../../sdks/java/README.md). Omit /v1 at the end of the base URL. If you know the alias, you can call GetAgent directly and then SendMessage. The SDK checks the origin and path of cardUrl. Agent Card signatures are not checked by default. You can turn this on as described in [verify Cards and results](#verify-cards-and-results). Your application confirms which interfaces are supported. The [examples in three languages](../../../examples/consumer-a2a/README.md) show how to call the SDKs. The current Gateway supports the standard A2A `text`, `file` and `data` Parts. For structured data, use the `data` body below.

If you use HTTP yourself, first confirm that the discovered URL belongs to a trusted Gateway, then POST to `{a2aHttpUrl}/v1/message:send` with Bearer, `A2A-Version: 1.0` and `Content-Type: application/a2a+json`. Each new message uses a unique messageId.

```json
{"message":{"messageId":"example-001","role":"ROLE_USER","parts":[{"data":{"text":"Tidy up my notes"}}]}}
```

If the response is a Task, save `task.id` and contextId. Query `{a2aHttpUrl}/v1/tasks/{taskId}` with GET, and to cancel, POST to the same URL with `:cancel` appended. For streaming, use `/v1/message:stream` (SSE). For JSON-RPC, use the `a2aJsonRpcUrl` from discovery. A task identifier only means that you can track the task. Check the final state and the result.

When you choose extensions, check that the Card declares them, name their URIs in `A2A-Extensions` and read the data from the Task metadata.

- `https://corgi.internal/ext/receipt/v1` is the execution receipt, requested by the SDKs by default. Get the public keys from a trusted Gateway at `GET /v1/.well-known/jwks.json`, then verify the JWS, task ID and SHA-256 of the original output bytes offline. For a JSON result, take the UTF-8 bytes of the `artifacts[].parts[].data` value itself, keeping the original escapes and number format. The Gateway sorts object keys recursively and removes extra whitespace. Do not serialize it again for verification.
- `https://corgi.internal/ext/resources/v1` records the Skill and Harness versions given to the agent in the most recent execution, each with `resourceId`, `slug`, `revision`, `sha256` and `confirmed`. If `confirmed` is false, the agent just did not report loading it. The task result is unaffected. The SDKs request this record by default. Read it with `UsedResources` in Go, `usedResources` in Node.js or `Resources.used` in Java.
- `https://corgi.internal/ext/usage/v1` is the model, token counts and estimated cost reported by the agent, requested by the SDKs by default. See [read task usage](#read-task-usage).

### Verify Cards and results

First get the public keys from a trusted Gateway and store them. Both checks run locally and never download keys based on what a Card or receipt says.

| Purpose | Go | Java | Node.js |
| --- | --- | --- | --- |
| Get the public keys | `FetchJWKS` | `fetchJWKS` | `fetchJWKS` |
| Stop if a Card fails verification | `client.CardKeys = &keys` | `client.withCardKeys(keys)` | `new Client(base, token, { cardKeys: keys })` |
| Error when verification fails | `ErrUnverifiedCard` | `UnverifiedCardException` | `UnverifiedCardError` |
| Get the original Card and verify it yourself | `GetCard`, `VerifyCard` | `getCard`, `Card.verify` | `getCard`, `verifyCard` |
| Get the original response with the result | `SendMessageRaw`, `GetTaskRaw`, `CancelTaskRaw` | `sendMessageRaw`, `getTaskRaw`, `cancelTaskRaw` | Same as Java |
| Get the original content of stream events | `stream.NextRaw()` | `stream.nextRaw()` | `streamMessageRaw`, `subscribeToTaskRaw` |
| Extract the original content of each `data` | `OutputData` | `Receipt.outputData` | `outputData` |

With Card verification on, fetching a Card, checking lookup support and looking up by message key all verify the Card fetched at that time first. On failure they report the error above and send no lookup request. With it off, behavior stays the same as before.

To verify a receipt, pass the original content of `data` straight to `VerifyReceipt` / `verifyReceipt`. The ordinary methods such as `GetTask` parse JSON, which may change numbers (such as `9007199254740993` or `1.00`), so they are not suitable for verification. For the format and rejection rules, see [Card signatures](../contracts/a2a.md#verify-card-signatures) and [execution receipts](../contracts/a2a.md#verify-execution-receipts-offline).

### Read task usage

After a task completes, read the usage of its most recent execution with these methods. You can pass a Task from submission, lookup or a stream. If the completion event of a stream is a `statusUpdate`, pass that object.

| SDK | Method | Token count not reported | No readable record |
| --- | --- | --- | --- |
| Go | `corgi.ReportedUsage(task)` | `nil` | `nil` |
| Java | `Usage.reported(task)` | `null` | `null` |
| Node.js | `reportedUsage(task)` | `undefined` | `null` |

- The agent reports these numbers. The Gateway does not verify them and the receipt signature does not cover them. They are suitable for estimates and reconciliation, not as a basis for billing.
- 0 is a 0 reported by the agent, which differs from not reported. No record does not mean free. Treat it as unknown.
- `estimatedCost` is a decimal string. Calculate with a decimal type such as `big.Rat` or `BigDecimal`, and add up each `currency` separately.
- Failed, cancelled and rejected tasks have no usage. Delegated subtasks are not added to the parent task.
- Go and Node.js parse JSON numbers as double-precision floats. A token count above 2^53−1 is treated as having no readable record.

For the fields and full rules, see [task usage](../contracts/a2a.md#task-usage-usagev1).

### Streaming with the SDKs

Use the full request above as `body` and the `agent` from discovery. All three SDKs POST to `{a2aHttpUrl}/v1/message:stream` with Bearer, A2A 1.0, receipt/v1, resources/v1 and usage/v1, and receive `text/event-stream`. The data lines of each SSE event are joined with newlines and parsed as JSON. Heartbeats are skipped.

| SDK | Custom HTTP and timeout (30 seconds by default) | Reading and releasing |
| --- | --- | --- |
| [Go](../../../sdks/go/README.md) | Set `client.HTTPClient` and `client.Timeout` before the first request. The client is copied and its timeout overridden. It covers the whole stream, and 0 leaves control to the context | After `client.StreamMessage(ctx, agent, body)` succeeds, `defer stream.Close()` and call `Next()` until `io.EOF` |
| [Java](../../../sdks/java/README.md) | `new Client(base, token, httpClient, Duration.ofMinutes(5))`. The HttpClient must not follow redirects. A positive Duration applies to the HttpRequest, and once the stream starts there is no guaranteed timeout per read | Iterate the EventStream returned by `client.streamMessage(agent, body)` in try-with-resources |
| [Node.js](../../../sdks/node/README.md) | `new Client(base, token, { fetch: globalThis.fetch, timeoutMs: 300000 })`. The timeout covers the whole stream, and a custom fetch must honor signal and manual redirects | `for await (const event of client.streamMessage(agent, body))` submits only when iteration starts, and break cancels reading |

Anything other than 2xx is reported with each language's ProblemDetail. If the stream breaks and you have a task ID, query its state first. The end of a stream does not guarantee success. After completion, check the canonical JSON with the [receipt verification steps](../contracts/a2a.md#verify-execution-receipts-offline).

### MCP Streamable HTTP

Use the project's `mcpUrl` from discovery. An AI agent runs `tools/list` first, checks the tool name and inputSchema, then runs `tools/call`. Handle both JSON and SSE responses, and check the JSON-RPC error and the result's isError separately. The [runnable example](../../../examples/consumer-mcp/README.md) only lists tools by default.

## Errors and retries

The [control plane](../../../contracts/openapi-v1.json) reports RFC 9457 errors as application/problem+json. Record status, type and instance. type is currently `about:blank` and may become a more specific URI later. Do not record credentials or sensitive input. The detail of a 400 names the fields that do not match the contract. To act on the reason or translate it yourself, use code and params rather than comparing the text of detail. The meaning of a code never changes, and the list with the original text is in `x-messages` of ProblemDetail in the contract. New codes will be added and some errors have none. In both cases, fall back to status and detail. On a 401 check the credential, on a 403 or 404 check the grant and publication scope, and on a 409 read the version again or check the idempotency key. On a 429, back off according to Retry-After. The SDKs provide it on ProblemDetail as `RetryAfter` (Go) or `retryAfter` (Node.js, Java). By default the SDKs allow 30 seconds per request, do not follow redirects and do not retry automatically. After a timeout, if you already have a taskId, query the task first to avoid submitting twice.

A call that creates a subproject is sent at most once. If the connection breaks after sending, an error is reported and the subproject may already exist. Call again with the same `Idempotency-Key`, or look it up by externalProjectId first. Earlier Go SDK versions resent automatically when a reused connection broke. The SDK now matches Java and Node.js and leaves the decision to the caller. If the request has not been sent yet, the SDK still switches to another connection.

## First submission and resending

Each new operation uses its own messageId. Persist it first, then send a single data Part. The fixed values in the examples are only for illustration. For first submissions confirmed to use local scheduling, the Gateway deduplicates by messageId within the Workspace, Project, Client and Tenant. Every request still has to pass authorization, routing and rate checks. While the task is retained, the same alias, contextId and input return the original task without reserving cost or waking it again. Changed content returns an A2A invalid parameter error whose detail has the reason idempotency_conflict. Stop retrying and check the operation key.

Every request of a first local dispatch still has to pass authorization and rate checks. If the connection breaks before the response, look up the original key first. Even when the project is full, the same key with the same content returns the original task, and different content still reports `idempotency_conflict`. Only a new task needs a concurrency slot. On a 429, follow `Retry-After`, keep the original key and do not start another operation. Tasks forwarded directly to an upstream follow the upstream's contract.

When you know the task ID, query it first. Local supplementary input keeps taskId and contextId and uses a new operation key. The same input is recognized by its original key and is not dispatched again. This guarantee does not cover remote forwarding, deleted tasks or unknown routes. If acceptance is unknown and these conditions cannot be shown, keep the operation unconfirmed. Do not send it again with a new key. The SDKs never retry automatically.

## Lost responses and resubscribing

| Purpose | Go | Java, Node.js |
|---|---|---|
| Check lookup support | SupportsRecovery | supportsRecovery |
| Only the message key is known | GetTaskByMessageID | getTaskByMessageId |
| Only the message key is known and the alias may be paused | RecoverTask | recoverTask |
| The task ID is known | GetTask, SubscribeToTask | getTask, subscribeToTask |

For parameters and error handling, see [Go](../../../sdks/go/README.md#a2a-recovery-v1), [Java](../../../sdks/java/README.md#a2a-recovery-v1), [Node.js](../../../sdks/node/README.md#a2a-recovery-v1) and the [runnable examples](../../../examples/consumer-a2a/README.md). During lookup the SDK reads the Card and checks the declaration itself, so you do not have to call SupportsRecovery each time. Card signatures are not checked by default. To turn this on, see [verify Cards and results](#verify-cards-and-results).

No Card is served while an alias is paused, so GetTaskByMessageID fails. Reconciliation should use RecoverTask, which looks up directly and confirms the result by the echo and content of the response. Before using it, you must have verified the Card at submission and confirmed that it declares recovery/v1. RecoverTask does not verify the Card, even if Card public keys are set. If the Gateway does not echo the extension, it reports an error instead of treating it as not found. For the states it covers, see [lookup while paused](../contracts/a2a.md#lookup-while-paused).

If a lookup returns nil or null, keep the operation unconfirmed. [Lookup by message key](../contracts/a2a.md#look-up-a-task-by-message-key) returns only a summary and cannot replace verifying the final result. After a disconnection, query the original task first, and open a new subscription only if it has not ended. Every subscription should support cancellation and a timeout. Close the stream once it ends. If a result download hits a storage error, query the original task again and do not resend the agent request.

## Dispatch identity for single-task upstreams

The [upstream MCP tools](upstream-agent-integration.md) now check every report against the current attemptId. Downstream still submits by messageId and looks up by taskId. Consumers must not specify the dispatch identity in business input. Discovery, submission and lookup in the Go, Java and Node.js consumer SDKs do not change.

### Confirm exit and release after cancellation

Keep the original taskId and look it up with GetTask. If the cancellation response was lost, you can also use the original messageId where recovery is supported. From [stop/v1](../contracts/a2a.md#outbound-stop-evidence-stopv1) returned by a trusted Gateway, save attemptId, agentId and the cancellation time, and compare them with your existing execution record. The check functions in the three SDKs accept a Task only if it is in the cancelled final state, all three identifiers match, and the cancellation, process exit and slot release times are in order and not in the future. Existing calls and default timeouts do not change. On missing evidence, clock skew, a query error or a false result, keep it unconfirmed and do not reassign. Query again or reconcile by hand. Never fill in values yourself.

For managed outbound agents, first read the Gateway's claim record in `metadata["https://corgi.internal/ext/claim/v1"]` from GetTask or a messageId lookup. Check the original site, task and executing agent, save taskId, attemptId, agentId and claimedAtMs separately, and then check stop/v1 with the SDK's existing stop function. Never fill in the expected generation from the stop being verified. If there is no claim, there are several attempts, the claim is later than the cancellation or the release cannot be confirmed, keep it pending investigation.
