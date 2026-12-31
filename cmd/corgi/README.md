# Corgi consumer CLI

English | [繁體中文](README.zh-TW.md)

Run `go build -o ./corgi ./cmd/corgi` from the root directory. Provide the trusted HTTPS Gateway address as `CORGI_ENDPOINT` (keep the deployment prefix, omit /v1) and a workspace API key as `CORGI_API_KEY` through the environment. Success prints JSON. Failure writes to standard error and exits with a non-zero status.

```sh
./corgi discover list demo
./corgi discover get demo summary
./corgi subproject list demo
./corgi subproject create demo ext-1 Example request-1
./corgi subproject archive demo prj_child 3 closed
printf '%s' '{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"text":"Tidy up my notes"}]}}' > request.json
./corgi a2a send demo summary request.json
./corgi a2a get demo summary task-id
./corgi a2a cancel demo summary task-id
./corgi verify-receipt task-id receipt.json output.bin
```

Both list commands accept a nextCursor after the project ID or slug. The last argument when creating a subproject is the Idempotency-Key. Reuse it when you resend the same request. Permanent archiving needs the subproject ID, its current revision and a reason. On a 409, query it again.

For A2A, the CLI discovers the alias first, then uses the [Go SDK](../../sdks/go/README.md) to check the Card URL and call the HTTP+JSON interface. It does not verify the Card signature. To verify a receipt, take the JSON object under `https://corgi.internal/ext/receipt/v1` in the metadata of the Task or Artifact and keep its jws. The CLI fetches the JWKS from the Gateway and checks the given task and the original output bytes, including newlines.
