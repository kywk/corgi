# Deploy Corgi and connect consumers

English | [繁體中文](README.zh-TW.md)

[New project setup](../docs/en/guides/new-project.md) · [Database](../db/README.md) · [Agents and connections](../docs/en/guides/outbound-sessions-deploy.md) · [Failure acceptance](../docs/en/architecture/execution.md)

**Decide the data scope first.** A new environment uses its own empty database, artifact storage, encryption key, signing seed, entry point and agent identities. To update an existing site, run `migrate` and `validate` with this release's migrations before replacing the Gateway. If the V1 checksum does not match, the database predates `1.0.0-rc.1`: create a new empty database or do a [one-time conversion](container/README.md#sites-created-before-rc1).

If your site already runs a single Gateway with Docker Compose, upgrade it with the [container site update script](container/README.md). For two-instance failover verification, see [local HA](ha/README.md).

## Try it locally

You only need Docker Compose v2. Run these from the project root. [quickstart](quickstart/docker-compose.yml) starts one Gateway, PostgreSQL and Redis, reachable only from this machine. The encryption key, signing seed and sign-in token are generated on first start and kept in a volume. Artifacts go to a local volume, so S3 is not needed.

```sh
docker compose -f deploy/quickstart/docker-compose.yml up -d --build --wait
docker compose -f deploy/quickstart/docker-compose.yml exec gateway corgi-gateway create-admin --user admin --workspace main
docker compose -f deploy/quickstart/docker-compose.yml exec gateway cat /keys/admin-token
```

Sign in at <http://localhost:8080/admin/> with the token printed by the last command. Use `localhost`: with any other host name, sign-in fails because the origin does not match. If the port is taken, set another one with `CORGI_PORT` on every command.

`docker compose -f deploy/quickstart/docker-compose.yml down` stops it and keeps the data. Adding `-v` also deletes the data and keys.

## Start a single Gateway from source

For development and trials. Prepare Go (version in [go.mod](../go.mod)), the Flyway CLI or Docker, PostgreSQL 16, Redis and S3-compatible storage. Databases created before `1.0.0-rc.1` must be rebuilt or [converted once](container/README.md#sites-created-before-rc1).

1. Provide the database connection through a secret manager. If you set the separate variables such as `GATEWAY_DATABASE_HOST`, Flyway and the Gateway share them. You can also set `FLYWAY_URL` (JDBC), `FLYWAY_USER` and `FLYWAY_PASSWORD` for Flyway and `GATEWAY_DATABASE_URL` for the Gateway, pointing at the same database.
2. Set `GATEWAY_REDIS_ADDRS` (comma-separated `host:port`) and `GATEWAY_PUBLIC_URL` (the public address including the deployment prefix, without `/v1`).
3. Provide `GATEWAY_ENCRYPTION_KEY` and `GATEWAY_SIGNING_SEED`, each 32 bytes in standard Base64. To rotate, use `GATEWAY_ENCRYPTION_KEYS` instead, as comma-separated `<version>:<base64>` entries. To reach direct agents on a private network, also set `GATEWAY_UPSTREAM_ALLOWLIST` (CIDRs or host names).
4. Set `GATEWAY_S3_ENDPOINT` (must be `https`), `GATEWAY_S3_REGION`, `GATEWAY_S3_BUCKET` and credentials the AWS SDK can read, and confirm the bucket is readable and writable. On a single host you can instead point `GATEWAY_ARTIFACT_DIR` at a local directory and set `GATEWAY_DEVELOPMENT` to `true`.
5. To use the admin console, build it as described in the [frontend README](../ui/README.md) and set `GATEWAY_ADMIN_DIR` to the absolute path of `ui/admin/dist`. It is served at `/admin/`.

All settings are in [gateway.env.example](gateway.env.example) (comments in Chinese).

```sh
scripts/flyway.sh migrate
scripts/flyway.sh validate
go run ./cmd/corgi-gateway --mode=all
```

Once `/readyz` returns 200, [create the first administrator](#3-start-the-gateway).

## 1. Pin the version and build

Run [build.sh](build.sh) from a clean Git checkout. You need Bash, Git, tar, shasum, Go (1.27.5, per go.mod), Node.js 22.12 or later and npm. Put the output outside the working tree, and build on the target OS and CPU. If agents run on another platform, build a separate package from the same commit. Do not expose runtime secrets to the build environment.

```sh
set -eu
export CORGI_REVISION="$(git rev-parse HEAD)"
release="$HOME/corgi-releases/$CORGI_REVISION"
mkdir -p "$HOME/corgi-releases"
deploy/build.sh "$release"
"$release/deploy/release.sh" verify
```

Ship the whole release directory and keep its executable permissions. It contains `corgi-gateway`, `corgi`, the admin UI, the Flyway settings and the SQL. The first download of dependencies needs a network connection. If the directory already exists or the build fails, keep the failed output and use a new directory. Never start an incomplete release. A trusted release channel should separately deliver the expected SHA and the digest of SHA256SUMS. Verify the origin first, then run verify on the target. Checksums inside the package only prove integrity.

**Record the version and actual artifact digests of the Gateway, UI, agents, SDKs and the services on both sides separately.** They should be the same version by default. If only the Gateway was fixed, keep the existing consumers and agents only after confirming that the three SDKs, contracts, agent dependencies and SQL are unchanged and the matching integration tests pass. If an SDK changed, rebuild the affected services and check that the Java package contains only one copy of the SDK, or where the Go code was vendored from. Do not rely on file names or version numbers alone.

### Offline preflight on the target

Before any database operation, enter the release directory with the service account. Its origin must be verified, and it must be read-only and separate. Get the full commit and the first column of the build side's `shasum -a 256 SHA256SUMS` from a trusted channel, and set them in the variables below. Do not derive the expected values from the directory being checked. Verify the release origin first, because the next step runs scripts and the Gateway from the package.

Provide the real service environment following the [configuration template](gateway.env.example). At minimum you need a PostgreSQL URL or host, database name and user, the Redis address, an encryption key or key set, and the signing seed. Secret files use absolute paths outside the release directory, readable only by the service account. Set `GATEWAY_MODE` explicitly and use the same value at startup instead of overriding it on the command line. For production, also check HTTPS, trusted proxies, Redis ACLs, admin sign-in and shared artifact storage. Do not load the deployment account.

```sh
set -eu
: "${CORGI_REVISION:?}" "${CORGI_MANIFEST_SHA256:?}"
deploy/release.sh preflight
```

You need Bash, shasum, Python 3 and a Gateway that runs on the target platform. Preflight checks the manifest digest, file set, checksums, revision and baseline, rejects symbolic links, then parses the settings and secret files with `bin/corgi-gateway check-config`. Unrecognized service variables fail the preflight. On failure, stop and check the template, file permissions and release origin before retrying. Do not put logs, secrets or extra SQL in the release directory.

Preflight writes no files, opens no connections, runs no migrations and starts no services. It cannot tell whether the connection string works, credentials are valid, object permissions are right or the entry point is routed. The container updater's `check` and `status` write a check script to the remote host over SSH, so they are not suitable as an offline preflight.

## 2. Prepare the database

Run [release.sh](release.sh) from the release directory as follows. On another host, the release channel must set the full CORGI_REVISION. Use PostgreSQL 16, psql, and the Flyway CLI or Docker. The script supports a single DNS name or IPv4 address and simple database names. Use `GATEWAY_DATABASE_SCHEMA` for a schema other than public and `PGSSLMODE` for TLS. For more complex connections, follow the [database guide](../db/README.md) to set up JDBC and psql separately, and confirm they reach the same instance, database and schema before you continue.

```sh
cd "$release"
deploy/release.sh verify
# Field names only. The deployment process provides FLYWAY_PASSWORD separately.
export PGHOST=db.example.invalid PGPORT=5432 PGDATABASE=corgi_isolated PGUSER=corgi_deploy
# First provisioning only. Check the empty database from your DBA, then type the confirmation by hand.
CONFIRM_EMPTY_DB=db.example.invalid:5432/corgi_isolated deploy/release.sh init-db
```

For an existing database, run `deploy/release.sh check-db`. Both commands build the JDBC URL from the fields above and use the same deployment account. `init-db` confirms the target and that it has no user relations, then runs migrate and validate. `check-db` runs a strict Flyway validate that checks this release's migration versions and checksums. Keep the Flyway output. The container version of Flyway must resolve the same database, so take care with localhost and host networking.

## 3. Start the Gateway

The service manager uses its own runtime account and the same release directory. That account needs to read the release directory and write to artifact storage. Remove the deployment account and Flyway variables.

Prepare the environment from [gateway.env.example](gateway.env.example) and set `CORGI_REVISION` to the full commit. Provide secrets through restricted service configuration or `_FILE` files. Never put them in public scripts, images, browsers or logs. Keep the original keys across restarts and across instances in the same environment.

Use `deploy/release.sh start` as the foreground service command and choose `all`, `control-plane`, `data-plane` or `worker` with `GATEWAY_MODE`. The script verifies the release, sets the admin UI directory and execs the Gateway. The service manager handles the restart policy. For other variables, see [Gateway configuration](../cmd/corgi-gateway/README.md).

**Create the first administrator.** Run this once with the same environment variables as the Gateway. If you omit the user, `GATEWAY_ADMIN_USER` is used. For LDAP sign-in, add `--directory-subject` with the DN from the directory. The command refuses to run once a `superadmin` who can sign in exists. Add later administrators and members in the admin console.

```sh
bin/corgi-gateway create-admin --user admin --workspace main --workspace-name 'Main workspace'
```

**Health checks.** All four modes serve two endpoints on `GATEWAY_LISTEN` that need no credentials. Use `/readyz` for load balancers and startup checks, and `/healthz` for liveness, so that an outage of a dependency does not restart healthy processes. When several modes run on one host, give each its own `GATEWAY_LISTEN`.

| Endpoint | 200 | 503 |
| --- | --- | --- |
| `/healthz` | The process responds | |
| `/readyz` | PostgreSQL and Redis are both available | Either is unavailable. The body says which |

**Sign-in limits.** Failed sign-ins are counted per account and per source address, shared by all instances. Behind a reverse proxy, set `GATEWAY_TRUSTED_PROXIES` and have the proxy overwrite `X-Forwarded-For`. Otherwise everyone shares the proxy's source allowance.

The reverse proxy must preserve the full origin, query parameters, Authorization, A2A-Version, A2A-Extensions and SSE, overwrite `X-Forwarded-Proto` and turn off buffering for streams. If the entry point has a path prefix, make sure API paths reach the Gateway starting with `/v1`. The admin console is mounted at `GATEWAY_ADMIN_BASE_PATH`. Every JVM, container, workstation and browser must trust the correct TLS certificate.

Set `GATEWAY_PUBLIC_URL` and run `deploy/release.sh probe` (needs curl and Python 3; use CURL_CA_BUNDLE for a private trust anchor). The script checks the JWKS JSON and the admin UI's HTML entry. Then use a fresh browser to verify the actual assets, named sign-in, reload, 401 after sign-out and origin restrictions.

## 4. Acceptance

1. Configure identities, agents and publication targets following [new project setup](../docs/en/guides/new-project.md). Integration tests use a [separate test database](../integration/README.md).
2. Send discovery, JWKS, subproject and agent requests to the control plane, and Card, A2A and MCP to the data plane. Test SSE with the [SDKs in three languages](../docs/en/guides/consumer-integration.md#streaming-with-the-sdks), adjust client and proxy timeouts, and confirm that events arrive one by one.
3. Check outbound connections and task execution against [OpenAPI 3.1](../contracts/openapi-v1.json), look up tasks from another replica and [verify receipts offline](../docs/en/contracts/a2a.md#verify-execution-receipts-offline).
4. If you need subprojects, set `GATEWAY_SUBPROJECT_CREATORS` (comma-separated Access Client IDs) and use the creating key to [verify that cross-project access is denied](../examples/subproject-provisioning/README.md). Remove temporary grants after acceptance and keep the records outside version control.

## 5. Switch traffic and roll back

Before upgrading, keep the previous release directory, digests, service settings and key versions complete. Stop accepting new work, drain tasks and event deliveries, and record open tasks and idempotency keys. Take a consistent backup of the database and artifacts, rehearse the restore and the old version's startup in an isolated environment, and only then approve the migration. Keep the old and new versions apart. Run the new release's `deploy/release.sh start` under the service manager, with the entry point still isolated.

Set the internal root URL `INSTANCE_URL` for each instance and confirm both checks return 200. Then set `GATEWAY_PUBLIC_URL` and the admin console path for the control plane entry point and run the last line.

```sh
set -eu
for path in healthz readyz; do
  code=$(curl -q -sS --max-time 5 -o /dev/null -w '%{http_code}' "${INSTANCE_URL:?}/$path")
  test "$code" = 200
done
deploy/release.sh probe
```

Confirm that authorization, completion receipts and accounting agree for a synthetic task. Check the error rate, waiting time and backlog, then increase traffic step by step. If readiness keeps failing, a rejection rule stops working or accounting does not match, withdraw traffic at once, stop new claims, and keep the audit records and the time of the failure.

1. If the schema is compatible, stop the new version and restore the previous release directory, settings and expected digests. Run `verify` or `preflight`, depending on what the old version supports, then the old version's `check-db` with the deployment account. Only after they pass does the service account restart it.
2. If the schema is incompatible or verification fails, keep writes stopped. The database administrator uses a rehearsed reverse conversion, or restores the backup to a new isolated database together with artifacts from the same point in time and keys that can decrypt them. Reconcile tasks, receipts, events and charges added after the backup before switching connections. Never overwrite the original database directly or resend unconfirmed work.
3. For single-host Compose, use `deploy/container/update-site.sh "$site" rollback` as described in [container rollback](container/README.md). If the external probe fails, first check the current image against the last successful upgrade record. The external probe does not trigger an automatic rollback.
4. Repeat the health, entry point and synthetic checks, look up open tasks by their original idempotency keys, and restore traffic only after confirming nothing was missed or charged twice.

## 6. Local CI

In the source root, use an isolated environment with Go dependencies ready. Point `TMPDIR` at an existing dedicated directory and keep the Go cache in the isolated environment too. Run `bash deploy/test-preflight.sh`. The test compiles the Gateway, checks success and rejection cases with a synthetic release directory, and removes the test package afterwards. CI only tests. It does not publish.

## 7. Open deployment work and release conditions

According to the [requirements index as reviewed on 2026-12-26](../docs/requirements/README.md), RC1 has not been released and W6 has only partly passed. **Production traffic is not approved yet.** Verify in an isolated environment first. Evidence for one release candidate must include the commit, artifact digests, test conditions and results. W6 progress is tracked under G60 and G61 in the [existing task list](../docs/requirements/ai-performance/tasks.md) (Chinese).

### P0: before production traffic or an incompatible migration

- **Complete the failure and performance evidence before production traffic.** The single recovery time from the [W6 exercise](../docs/requirements/ai-performance/w6.md) (Chinese) cannot be used to estimate a production P95. After switching shared storage, reconcile tasks, events, artifacts, receipts and accounting across replicas with the original idempotency keys, and confirm there is no missed work, double charge or repeated external operation. Following the [acceptance matrix](../docs/requirements/ai-performance/acceptance.md) (Chinese), pass E1–E3 for reopening, revocation and lookup after disconnection, and complete L1 with at least 100 valid samples per load. Once a budget is approved, also verify real-model quality A1 and isolation A2.
- **Prove that data can be restored together before an incompatible migration.** The backup directory and row count checks in the [conversion process](container/README.md#sites-created-before-rc1) do not prove that the old version can read the data. First agree on the acceptable data loss and recovery time. Then, following section 5, restore the database, artifacts and matching keys from one point in time into a clean isolated environment. Read, decrypt and verify signatures with the old version, reconcile changes made after the backup, and record the actual data gap and time taken. Migrate only if both meet the targets.

### P1: when connecting agents, upgrading or rotating keys

- **Direct cancellation.** [The Gateway's cancellation](../cmd/corgi-gateway/control.go) returns success directly, while the upstream may keep running and charging. Hold off on connecting work that must be stoppable. Use a synthetic upstream to observe actual stopping, cancellation timeouts and late results, check the final state and cost, and define the response and who reconciles when work cannot be stopped.
- **Entry probe failure.** [Container upgrades](container/README.md) probe the entry point only after finishing, so the new version may still be running when the probe fails. Rehearse proxy and new-version failures, and confirm that alerts arrive, someone on duty takes over and traffic stays withdrawn. Compare the image with the last success record, then either fix the proxy or roll back by hand. Restore traffic only after repeating section 5.
- **Key rotation and least privilege.** [Events and accounting](../cmd/corgi-gateway/main.go) use a single current key, so rotation may leave historical data undecryptable. Keep the old key under control and rehearse rotation and rollback. In both phases, historical events must decrypt and accounting must reconcile. Verify the [database role](../db/README.md), Redis ACL, private artifacts and backup access with both allowed and denied cases.

### P2: test the error responses of admin operations

The [system specification](../docs/en/SPEC.md) separates two cases: 403 when authorization is refused, and 503 when it passes but no handler is wired. Add tests for both, following the [control plane assembly notes](../internal/controlplane/README.md).

### Limits of the review evidence

That review passed the offline preflight (a real Gateway with stand-ins) and the contract, configuration, encryption and cross-project event secret isolation tests. It had not packaged a clean release candidate, run hosted CI, checked the admin console, run the full race suite or run the three-language integration. Database migration, Redis, object storage, SSH, containers, TLS, sign-in, the external entry point, traffic switching, backup restore, cluster failover, load and real models were not tested. Before release, run a synthetic transaction through the queue, upstream and result readback as well. The entry probe only covers JWKS and the admin console HTML.
