# Corgi Gateway

English | [繁體中文](README.zh-TW.md)

Migrate PostgreSQL to the [required version](../../internal/platform/database/database.go) (currently V5) with `scripts/flyway.sh migrate validate` first. The Gateway only checks the version and never runs DDL. Then run `go run ./cmd/corgi-gateway` from the project root.

| Mode | Serves |
| --- | --- |
| `all` (default) | Control plane, data plane and background work |
| `control-plane` | [REST API](../../contracts/openapi-v1.json), admin console, project discovery, JWKS, subproject provisioning and outbound connections (`/v1/upstream/outbound/*`) |
| `data-plane` | Agent Cards, A2A (HTTP+JSON, JSON-RPC, SSE) and project MCP |
| `worker` | Reclaims expired tasks and slots, delivers events, regularly compares the Agent Cards of direct agents, and processes monitoring events and rollups. HTTP only serves health checks |

HTTP listens on `:8080` by default. When several processes run on one host, set `GATEWAY_LISTEN` for each. When you split the roles, all three need at least one running instance.

Choose a mode with `GATEWAY_MODE` or `--mode`. The command line takes precedence. Every mode serves `/healthz` and `/readyz`.

In a new environment, create the first `superadmin` with `corgi-gateway create-admin --user admin --workspace main`. This command only needs the database settings.

## Configuration

All settings come from environment variables. Variables, defaults and ranges are documented only in [gateway.env.example](../../deploy/gateway.env.example) (comments in Chinese). Copy it and fill in the values for your environment. Startup reports every error at once, naming the variables without showing their contents.

Required settings:

- PostgreSQL: `GATEWAY_DATABASE_URL`, or `GATEWAY_DATABASE_HOST`, `GATEWAY_DATABASE_NAME` and `GATEWAY_DATABASE_USER` separately. If both are present, the separate fields win.
- Redis: `GATEWAY_REDIS_ADDRS`.
- Keys: `GATEWAY_ENCRYPTION_KEY` and `GATEWAY_SIGNING_SEED`, each an independent random 32-byte value in standard Base64. All instances in one environment use the same values.

When several environments share infrastructure, separate databases with `GATEWAY_DATABASE_NAME` or `GATEWAY_DATABASE_SCHEMA`, and separate Redis with `GATEWAY_REDIS_DB` or `GATEWAY_REDIS_KEY_PREFIX`. Redis Cluster only supports the prefix, and all data under one prefix lives on the same node.

The 16 MiB request body, 8 MiB outbound frame and 32 MiB single artifact are contract limits and cannot be changed.

## Deployment notes

- When you split the roles, route `/v1/projects/{projectId}/mcp` and requests under `/v1/projects/{projectId}/agents/{alias}/` to the data plane, and everything else to the control plane. The reverse proxy must overwrite `X-Forwarded-Proto`.
- `GATEWAY_REDIS_KEY_PREFIX`, the keys and the task timeout must match on every instance in an environment. Changing the prefix is the same as switching to an empty Redis, and connected agents will reconnect.
- Hosts running `worker` or `all` must be able to reach direct agents. Private addresses are still limited by `GATEWAY_UPSTREAM_ALLOWLIST`.
- Without artifact storage, only inline artifacts can be read.

Run `bash integration/gateway-v1.sh` to verify an empty database, race tests and the shutdown of all four modes in disposable containers.
