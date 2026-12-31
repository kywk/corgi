# Control plane HTTP

English | [繁體中文](README.zh-TW.md)

Create the `http.Handler` with `controlplane.New(controlplane.Config{...})`. Routes, JSON requests and admin response schemas come from `contracts/openapi-v1.json`. After a contract change, run `go generate ./internal/controlplane` and `go test -race ./internal/controlplane/...` from the project root.

- `Directory` can be a `catalog.Store` directly. `PublicURL` is the public address. `Consumer` must resolve the workspace and canonical project ID from the credential and check operation permissions. For API keys, `KeyConsumer` combines identity, workspace resolution and permission services. Provisioning accepts workspace API keys only.
- `Subprojects` must come from a domain service that checks creator permission, idempotency and revisions. A bare `catalog.Store` lacks these guarantees and has no list or rename interface.
- `Admin.Sessions` uses `identity.Admin`. The reverse proxy must overwrite any `X-Forwarded-Proto` sent from outside. `Login` exchanges an established session for an opaque cookie value. Later writes need the same Origin and the `X-CSRF-Token` from the sign-in response. Only the deployment token and LDAP are supported. There are no local passwords.
- `Admin.Authorize` must check the actor, the operation and the scope in the path, query and body. Register domain operations in `Admin.Operations` by operationId. `CatalogOperations`, `ReviewDecision`, `AuditEvents` and `SubscriptionOperations` are available. Domain services must return contract DTOs. Unbound operations return 503. Key writes check revision, lineage and detailed permissions first, then sync project permissions with `Command.ReplaceProjects`.
- Before an admin operation or a consumer's subproject operation runs, an audit recorder is placed in the context. The domain storage layer calls `audit.Record` at the end of the write transaction, and the content must not include credentials. When you add a write operation, also add its call to `TestEveryAdminWriteIsAudited`.
- Executors connect over WebSocket or long polling. The handlers are in `internal/scheduler/outbound`.
- Create refusal reasons meant for users with `explain.New`. Codes and original text are collected in [messages.go](../platform/explain/messages.go). When you add one, update `x-messages` in the contract and `server.json` in each admin console language. Tests check them. `params` only holds values already written in the original text, and sign-in errors must not reveal whether an account exists.
- Unexpected errors return 500 and are written to the structured log with `operation` and `error`. When a response does not match the contract, the log records only the field locations, not the contents.
- Admin JSON responses are sent with gzip when the client supports it. Static assets use precompressed files when they exist.
- `AdminDir` holds only public static assets. With `AdminBasePath` set to `/admin`, the SPA is served only under that path.

## Entry point

[Process assembly](../../cmd/corgi-gateway/control.go) wires API key discovery, subprojects, admin token and LDAP sign-in, workspaces, projects, agents and groups, publication review, budgets, audit queries, event subscriptions and delivery, agent authentication, scheduling, member and administrator accounts, and Skills and Harnesses. Admin operations are checked by role and scope, and unauthorized operations are refused. `TestConsoleActionsAreServed` checks that every admin operation in the contract is implemented.
