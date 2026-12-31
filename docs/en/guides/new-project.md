# Create a project that services can call

English | [繁體中文](../../guides/new-project.md)

First follow the [startup instructions](../../../deploy/README.md#start-a-single-gateway-from-source) to create Flyway V1 in an empty database, and prepare PostgreSQL, Redis, MinIO and an administrator account. In development you can use `all`. If you split the roles, confirm that `control-plane`, `data-plane` and `worker` are all running.

## Administrator setup

Check fields and permissions against the [single OpenAPI 3.1 contract](../../../contracts/openapi-v1.json). The admin paths below are relative to `/v1/admin/workspaces/{workspaceId}`. Use an authorized admin session, and send the same Origin and the `X-CSRF-Token` from sign-in with every write. In a new environment, create the first administrator as described in the [deployment guide](../../../deploy/README.md#3-start-the-gateway).

1. If you need a new Workspace, a superadmin of any Workspace creates it with `POST /v1/admin/workspaces`. The creator is its only member. Publication needs review by another administrator, so a superadmin first creates an account with `POST /v1/admin/users` and then assigns a role with `PUT /members/{userId}`. All Projects must be archived before a Workspace can be.
2. Create a Project under the Workspace's `/projects` and save its canonical ID and slug. Make sure the target project is enabled.
3. Set up an **Upstream Agent** under `/projects/{projectId}/upstream-agents` (`direct` or `outbound`, with the role `worker` or `manager`), or create an **Agent Group** at `/projects/{projectId}/groups`.
   - **Outbound Agent**: issue its own credential (`.../credentials`), then connect with `corgi-bridge` to register capabilities and capacity, following the [upstream integration guide](upstream-agent-integration.md).
   - **Direct Agent**: set a standard A2A v1.0 endpoint and upstream authentication (`none` / `bearer` / `api_key_header` / `oauth2_client_credentials`). `/upstream-agents/probe` can probe the AgentCard. An agent created with `cardUrl` has its [Card compared regularly](../contracts/remote-agents.md#agent-card-comparison) after publication. If it is on a trusted private network, add it to the deployment's `GATEWAY_UPSTREAM_ALLOWLIST`.
4. [Configure the publication within the project](agent-publication.md): alias, input and output contract, resource versions and task budget. Another authorized person checks the version at `/projects/{projectId}/reviews` and approves it. Confirm that the target is enabled.
5. [Create a service identity](consumer-registration.md) at `/access-clients`, and issue a key at `/api-keys` that is authorized only for the projects it needs. Give the secret to the backend, and keep the key's identifier and who is responsible for rotating it. Keep administrator, Upstream Agent and consumer credentials separate.

## Handover acceptance

Following the [integration guide](consumer-integration.md), query the catalog with the service key. Confirm that the expected alias is available and that the Card and MCP URLs keep the deployment prefix. Submit a test task and check its result, then confirm that a request to an unauthorized project is refused. After [rotation](consumer-key-governance.md), repeat discovery with the new key, and after revoking the old one confirm that it no longer has access.

For multi-tenant services, you can set permission to create subprojects per Access Client on the parent project's subprojects page. If it is not set, `GATEWAY_SUBPROJECT_CREATORS` (comma-separated Access Client IDs) applies. Use the parent's canonical ID to [create subprojects and verify task isolation](../../../examples/subproject-provisioning/README.md). After creation, the API key used can immediately discover and call the parent's approved, enabled targets with the returned subproject ID. Subproject tasks use the Upstream Agent eligibility of the publication's source. See [subproject authorization and isolation](subproject-consumer.md).
