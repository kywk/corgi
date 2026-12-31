# EG17 two-way replacement acceptance

English | [繁體中文](README.zh-TW.md)

Run from this directory. The clients use only standard libraries and Bearer tokens. They need no SDK, database connection or admin API access. Go 1.27.5 (minimum 1.26), Python 3.13 and Node 22.23.2 are recommended. Node runs the TypeScript directly by stripping types. The script records runtime versions and the SHA-256 of the three programs and the fixed input, and stops at the first failed assertion.

## AT-24 and 29, downstream

```sh
unset GOROOT
export GOCACHE="$(mktemp -d /private/tmp/eg17a.XXXXXXXX)" GOPROXY=off
./run.sh reference
```

The script starts a separate Python service on a loopback address, generates three temporary synthetic Bearer values and stops the service at the end. The reference service maps known tokens to task owners in memory and supports only the protocol subset of this case. To have it use tokens issued by a test IdP as well, set the three values in the table below, run `python3 -B reference.py` on its own and use the first line of standard output as the base. It compares whole tokens. Signature, expiry and grant are verified separately in a real OAuth environment.

| Required variable | Standalone service (relative to the base) | Value from the real runner |
| --- | --- | --- |
| `HTTP_URL` | `/http` | Full base of the published HTTP+JSON interface, such as `$BASE/v1/projects/$PROJECT_ID/agents/echo/http` |
| `CARD_URL` | `/.well-known/agent-card.json` | Such as `$BASE/v1/projects/$PROJECT_ID/agents/echo/.well-known/agent-card.json` |
| `MCP_URL` | `/mcp` | Such as `$BASE/v1/projects/$PROJECT_ID/mcp` |
| `WEB_TOKEN` | Web backend | client_credentials of the Web consumer |
| `SERVICE_TOKEN` | Agent service | client_credentials of another registered Agent consumer |
| `DELEGATED_TOKEN` | Agent delegation | authorization_code of the same Agent, with a user sub different from client_id |

`BASE` is the Gateway's public base including the deployment prefix, and `PROJECT_ID` is the canonical ID of the published project. Set the three full URLs and three bare token values (without the Bearer prefix) and rerun the same programs. The public base may include a deployment prefix, and the JSONRPC interface declared in the Card must be on the same origin as the Card. Use only trusted HTTPS or isolated test loopback addresses. Redirects are not followed. If you use a private test CA, add it to the trust stores of all three runtimes.

```sh
export HTTP_URL="$BASE/v1/projects/$PROJECT_ID/agents/echo/http" CARD_URL="$BASE/v1/projects/$PROJECT_ID/agents/echo/.well-known/agent-card.json" MCP_URL="$BASE/v1/projects/$PROJECT_ID/mcp"
./run.sh clients
```

Go, Python and TypeScript each submit five successful tasks with `{"text":"hello"}` and strictly check for `{"result":"hello"}`. Each A2A submission uses a new messageId, so reruns do not hit old results.

- The Web client uses only `message:send` and `GET tasks/{id}` over A2A 1.0 HTTP+JSON.
- Both Agent identities pick A2A 1.0 JSONRPC from the Card and run SendMessage and GetTask. Each side must be able to read its own completed result. An Agent reading a Web task must get -32001, and Web reading an Agent task must get HTTP 404.
- Both Agent identities use MCP 2026-07-28 stateless Streamable HTTP, find echo in tools/list and call tools/call to get structuredContent. The unpublished absent must return -32602. JSON and SSE are both accepted, and the Tasks extension is not declared.

## Managed echo on a local Corgi

Run from the repository root. First set `GATEWAY_TEST_DATABASE_URL` to a PostgreSQL test environment with CREATEDB, using the Flyway template settings of the Gateway tests. Ordinary Go tests skip this case by default.

```sh
unset GOROOT
export GOCACHE="$(mktemp -d /private/tmp/eg17b.XXXXXXXX)" GOPROXY=off
```

The test creates an isolated database, a temporary artifact directory and an HTTPS Gateway. Web and Agent use different OAuth clients, and the test side signs two service tokens and one delegated token with a temporary RSA key. With downstream URLs, tokens and programs fixed, it publishes a managed Worker, then Go and Python remote members in turn. Each round checks 15 actual dispatches, the tool and the alias, then verifies that incompatible output is refused and the published version does not change. Each upstream accepts only its own credentials. Issuing by an external IdP and key rotation need separate verification.

## AT-25, upstream and the real runner

The primary agent prepares the isolated database, OAuth verifier, artifact storage and dispatch loop. Bind both consumers to the same Project, enable discover, invoke and read on echo for both, and make sure the token scopes cover all three. Use [contract.json](contract.json) as the shared contract for the publication and every member. Keep artifacts so they can be queried after submission. Fix one Group, the alias echo and the tool name echo. Each version has exactly one active member, and absent is not published.

1. Run `./run.sh clients` with the managed echo member first. Record the Card interfaces, tool schema, actual executing member and number of successful tasks.
2. Start the two processes below, each with its own `UPSTREAM_TOKEN` and file paths for the test certificate `TLS_CERT` and private key `TLS_KEY`. By default they listen on a random port on 127.0.0.1 and print the local base on the first line. The certificate SAN must cover that address. You can fix the port with `PORT`, or have a TLS proxy terminate encryption and set `PUBLIC_URL` to the external HTTPS base. The proxy must strip the deployment prefix. Go returns a Message and Python returns a completed Task, both with a structured data part.

   ```sh
   GO111MODULE=off go build -o "$GOCACHE/echo-go" upstream/main.go
   "$GOCACHE/echo-go"
   # another process
   python3 -B reference.py upstream
   ```

3. Register `<HTTPS base>/.well-known/agent-card.json` for each with its own member ID, allowing only `<HTTPS base>/http`. Configure direct, a timeout of at least 30 seconds, a cost policy, a dedicated credential reference and an HTTP client that trusts the test CA. For both discovery and submission, the upstream Transport adds that member's Bearer. Never forward a downstream token. After sync, review, authorization and allocation, switch to the Go member and then the Python member, republish each time, and run `./run.sh clients` with the same six variables.
4. The runner compares each version's entry points, tool schema, and client and input digests, and checks the actual member of the 15 successful tasks per round on the admin side. It then tries a replacement with an incompatible output schema (for example, a required field changed to number) and confirms that the precheck or publication refuses it and the live version does not change. The public clients do not make these admin and database assertions.

Replacing the downstream service changes only the six settings in the table. Replacing the upstream changes no downstream setting. Keep only versions, digests, names of differing fields and the results of each group as evidence. A passing reference service alone is not acceptance of real OAuth, the database or publication.
