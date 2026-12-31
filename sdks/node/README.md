# Corgi Node.js SDK

English | [繁體中文](README.zh-TW.md)

Node.js 20+, native ESM, no external dependencies. Run `npm test`, and package it with `npm pack`.

In the examples, the caller creates messageId for each new operation and saves it first. If you know task.id, query it directly. Only a first local dispatch confirmed to support idempotency may be resent with the same key and content while the task is retained. On a conflict of different content, stop retrying. See [first submission and resending](../../docs/en/guides/consumer-integration.md#first-submission-and-resending).

Local replay still checks authorization and rate, and getting the original task back does not use a second concurrency slot. On a 429, wait for `error.retryAfter` (in seconds) before looking up the original key again.

```js
import { Client, ProblemDetail, verifyReceipt, receiptURI } from '@whippet/corgi-sdk'

const client = new Client('https://gateway.example.invalid/gw', token)
const page = await client.listAgents('demo')
const agent = await client.getAgent('demo', 'summary')
const { task } = await client.sendMessage(agent, {
  message: { messageId: messageId, role: 'ROLE_USER', parts: [{ data: { text: 'Tidy up my notes' } }] }
})
```

Except for streams, HTTP methods return a Promise. On failure, check for an HTTP error with `error instanceof ProblemDetail`.

## Discovery and A2A 1.0

Keep the deployment prefix in the Gateway URL and omit /v1. The default request timeout is 30 seconds. Redirects are not followed and nothing is retried automatically. The caller manages the Bearer token. HTTP errors keep the RFC 9457 type, title, status, detail, instance and original JSON. type defaults to about:blank and status comes from the HTTP response. `code` is the reason code and `params` holds the values used in the description. Either may be absent.

- `listAgents(projectIdOrSlug, etag[, cursor])` returns data, etag and notModified. Omit the conditional value the first time. A 304 has no data, so reuse the cache for the same identity, project and page. Use nextCursor for the next page.
- `getAgent(projectIdOrSlug, alias)` returns the target's alias, status, interface URLs and input format. `agent.resources` lists the Skill and Harness versions it uses. The caller checks the Agent Card signature as described in [Card verification](#card-verification) and confirms that the HTTP+JSON interface is supported. The helper checks the origin, deployment prefix and alias against the Gateway's fixed Card path and keeps the canonical project ID.
- `sendMessage(agent, body)` accepts a full A2A request. After getting task.id, call `getTask(agent, id)` or `cancelTask(agent, id)`. receipt/v1, resources/v1 and usage/v1 are requested by default. It does not poll automatically.
- `usedResources(task)` reads from the Task the Skill and Harness versions used in the most recent execution, their content digests, and whether the agent reported loading them. It returns `null` when there is no record. No report of loading does not mean the task failed.
- `reportedUsage(task)` reads from the Task the model, token counts and estimated cost of the most recent execution. The agent reports these numbers. The Gateway does not verify them and the receipt signature does not cover them. A token count that was not reported is `undefined`, which differs from a reported 0. `estimatedCost` is a decimal string. It returns `null` when there is no record, the cost or currency is missing, or a token count is negative or not an integer. This does not mean free. See [read task usage](../../docs/en/guides/consumer-integration.md#read-task-usage).
- Get the public keys from a trusted Gateway with `fetchJWKS()`. Take the receipt from the Task metadata under the key `receiptURI` and call `verifyReceipt(receipt, jwks, taskId, output)`. For a JSON result, output is the original UTF-8 bytes of the `artifacts[].parts[].data` value itself in the HTTP response. The Gateway has already sorted object keys and removed extra whitespace. Serializing it again may change the digest, so use the [original bytes](#original-result-bytes) methods. Only true means that the Ed25519 signature, receipt fields, task and SHA-256 all match.

## Card verification

Signatures are not checked by default, and unsigned Cards still work. If you pass the `cardKeys` option when creating the Client, `getCard`, `supportsRecovery` and `getTaskByMessageId` first verify the Card fetched at that time.

- A failure reports `UnverifiedCardError`. It is not treated as "not supported", and no lookup request is sent. A set without any public key fails every Card. `undefined` (the default) keeps the original behavior.
- `client.getCard(agent)` returns the original Card (a string). `verifyCard(raw, keys)` checks it offline and returns a boolean.
- Get the public keys from a trusted Gateway, for example with `fetchJWKS`, and have the caller store and update them. The SDK ignores `jku` in the Card and never downloads keys itself. After the Gateway rotates its key, update the public keys and retry.

For supported signature formats and rejection rules, see [verify Card signatures](../../docs/en/contracts/a2a.md#verify-card-signatures).

## Original result bytes

`sendMessageRaw`, `getTaskRaw` and `cancelTaskRaw` send the same requests as the ordinary methods and return the unparsed response (a string). For streams, use `streamMessageRaw` and `subscribeToTaskRaw`, which yield the JSON string of each event. Content that is not valid UTF-8 JSON is an error. The return types of the ordinary methods do not change. Integers above 2^53 lose precision. Use these methods to verify receipts.

`outputData(raw)` extracts the original content of each `artifacts[].parts[].data` in order from a Task, `{"task": …}` or `{"artifactUpdate": …}`, ready for receipt verification. Without `data` it returns an empty list, and content that is not a JSON object is an error.

```js
const keys = await client.fetchJWKS()
const raw = await client.getTaskRaw(agent, taskId)
const receipt = JSON.parse(raw).metadata[receiptURI]
const output = outputData(raw).find(data => verifyReceipt(receipt, keys, taskId, data))
if (output === undefined) throw new Error('unverified output')
```

A receipt covers only one `data` value, so the example finds the one that matches. Use only content that passes verification.

## A2A SSE streaming

`body` is the same full request used to send a message above. The SDK calls the agent's HTTP endpoint with `POST /v1/message:stream` and adds the Bearer token, A2A 1.0, receipt/v1, resources/v1 and usage/v1. The `data` lines of each event are joined with newlines and parsed as JSON. Heartbeats and the `event` field are skipped.

The third constructor parameter accepts `timeoutMs` (default 30000, covering the whole stream) and a `fetch` compatible with the native Fetch API (default `globalThis.fetch`). A custom function must honor signal and the manual redirect setting. The request is sent only when iteration starts, and anything other than 2xx throws `ProblemDetail`. An early `break` cancels reading.

```js
const client = new Client(base, token, { timeoutMs: 300000, fetch: globalThis.fetch })
for await (const event of client.streamMessage(agent, body)) {
  console.log(event)
}
```

## Compatibility

Versions after v1 may add response fields and enum values. The SDK ignores fields it does not recognize. Your application should also keep going when it sees an unknown `kind` or `status`.

## Subprojects and authorization

Use a workspace API key. p is the parent project's ID or slug, and id is the subproject's canonical ID.

After a subproject is created, the API key used can immediately discover and call the parent's approved, enabled targets with the returned subproject ID. Managed tasks use the agent eligibility of the publication's source, and tasks and receipts still belong to the subproject. Other keys do not gain access to it, and a subproject cannot create subprojects.

- `listSubprojects(p, filters)` takes a plain object with externalProjectId, status, limit (default 50, maximum 100) and cursor.
- `createSubproject(p, externalProjectId, name, key)`: key is the required Idempotency-Key. Reuse it when resending the same request.
- `createSubproject` sends at most once per call. If the connection breaks after the request is sent, it rejects with `TypeError` and the result is unknown. To confirm, call again with the same key, or first look it up by externalProjectId with `listSubprojects`. Node.js's built-in fetch does not resend POST after a disconnection. A custom `fetch` should behave the same way.
- `getSubproject(p, id)` reads the current state. Rename with `updateSubproject(p, id, name, revision)` or archive permanently with `archiveSubproject(p, id, reason, revision)`. On a 409, read the state and revision again first.

For administrators there is also `revokeAllClientKeys(base, session, workspace, client, reason)`. session is the gateway_admin_session value of a named administrator, and client is the Access Client ID. It revokes the API keys of every lineage of that client in the workspace and returns 204 without a body on success. Archiving a subproject does not call it.

## A2A recovery v1

- `client.supportsRecovery(agent)` reads the Agent Card from the Gateway's origin and checks whether `capabilities.extensions[]` declares `https://corgi.internal/ext/recovery/v1` with `lookupByMessageId` true and `retention` of `taskLifetime` in params. Only agents that can be shown to be local outbound should declare it. By default only the declaration is checked. To verify the signature too, turn on [Card verification](#card-verification).
- `client.getTaskByMessageId(agent, messageId)` checks the Card first every time and reports an error if lookup is not supported. Pass the original messageId. The SDK writes it to `Corgi-Message-Id` in unpadded base64url of its UTF-8 bytes and calls `GET /v1/tasks?pageSize=1` with the extension URI. The response must echo the URI in `A2A-Extensions`, and `Corgi-Lookup` must be found with one Task or unknown with an empty array. The first returns the Task and the second returns `null`. Missing or inconsistent fields are errors. Not found, deleted and unknown results cannot prove that the task was not accepted, so do not resend automatically.
- `client.recoverTask(agent, messageId)` is for reconciliation when the alias may be paused. It does not read the Card. It sends the same lookup request directly and checks the response by the same rules. If the extension is not echoed, it reports an error. `unknown` returns `null`. Use it only for agents whose Card you verified before submission and confirmed to support recovery/v1. It does not verify the Card, even if `cardKeys` is set. For the states it covers, see [lookup while paused](../../docs/en/contracts/a2a.md#lookup-while-paused).
- If you know the Task ID, call `client.subscribeToTask(agent, id)` directly. It sends `POST /v1/tasks/{id}:subscribe` with an empty object `{}` and does not check the Card. The stream format is the same as SSE for sending messages. The first two methods return a Promise. Client options accept timeoutMs and signal. Read events with for await...of, and an early break ends the stream.

### Check after cancellation

`confirmedStop(task, taskId, attemptId, agentId)` compares the Task from a trusted Gateway with the expected execution identifiers. If only the cancellation succeeded or any observation is missing, it returns false. Keep the task unconfirmed. See [stop/v1](../../docs/en/contracts/a2a.md#outbound-stop-evidence-stopv1).

For managed outbound agents, the lookup result has `https://corgi.internal/ext/claim/v1` in its metadata. Expected execution identifiers must come from a separate claim record, never from stop/v1. See [confirm exit and release after cancellation](../../docs/en/guides/consumer-integration.md#confirm-exit-and-release-after-cancellation).

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for the copyright notice.
