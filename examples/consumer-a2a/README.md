# Call A2A v1.0 with the thin SDKs in three languages

English | [繁體中文](README.zh-TW.md)

Set CORGI_URL, CORGI_TOKEN, CORGI_PROJECT and CORGI_ALIAS as described in the [integration guide](../../docs/en/guides/consumer-integration.md). Choose a test target that is approved, enabled and accepts a JSON object, and discover the alias over REST first. By default the example sends one new message:send and prints the result. It trusts the given Gateway and does not verify the Card or receipt signature. For a real integration, turn that on as described in [verify Cards and results](../../docs/en/guides/consumer-integration.md#verify-cards-and-results).

When CORGI_RECOVER_MESSAGE_ID is set to a messageId saved from an earlier submission, all three examples switch to [read-only lookup](../../docs/en/contracts/a2a.md#look-up-a-task-by-message-key). A found task is printed as a summary, and null means the outcome is unknown. Missing capability, an empty key or a transport error ends the program, and it never sends a new task instead. Only removing this variable creates a new operation.

A new operation uses a new messageId and a single data Part. When integrating a service, persist the operation key first and follow the [resend limits](../../docs/en/guides/consumer-integration.md#first-submission-and-resending).

If a local task was accepted but the response was lost, run the lookup example. The original task can be found even when the project is at its limit. Replay still checks authorization and rate. On a 429, follow `Retry-After`.

```json
{"parts":[{"data":{"text":"Tidy up my notes"}}]}
```

Choose one way to run it from this directory. First point TMPDIR at an existing test directory. The Go module uses the SDK in the working tree, and Node.js imports the ESM source from the same repository.

```sh
# Go 1.26+
go build -o "$TMPDIR/consumer-a2a" .
go run .

# Node.js 20+
node main.mjs

# JDK 17+ and Maven, with a POSIX classpath
mvn -q -f ../../sdks/java/pom.xml compile dependency:build-classpath -Dmdep.outputFile=target/classpath.txt
java -cp "../../sdks/java/target/classes:$(cat ../../sdks/java/target/classpath.txt)" Main.java
```

If a task is returned, call GetTask on the same agent with task.id. The example only shows submission and does not wait for completion. For SSE, see [StreamMessage and HTTP timeout options](../../docs/en/guides/consumer-integration.md#streaming-with-the-sdks). After completion, keep the original data with `GetTaskRaw` (`getTaskRaw` in Java and Node.js) for [offline receipt verification](../../docs/en/contracts/a2a.md#verify-execution-receipts-offline).

In lookup mode, all three examples can also check evidence that execution stopped. Set CORGI_RECOVER_MESSAGE_ID and the original task's CORGI_STOP_TASK, CORGI_STOP_ATTEMPT and CORGI_STOP_AGENT, then run the same example. If evidence is missing or identifiers do not match, it ends with a failure. Keep the task as unconfirmed and do not resend.

For managed outbound agents, you can first read `metadata["https://corgi.internal/ext/claim/v1"]` in lookup mode, check the site and task, and save taskId, attemptId and agentId as the three stop parameters above, in that order. Never copy identifiers from the stop/v1 you are verifying. If claim evidence is missing or has several generations, keep the task pending investigation.
