# Update a single-host container site

English | [繁體中文](README.zh-TW.md)

These scripts update a single Gateway that runs with Docker Compose. They back up first, then upgrade, and restore the old version automatically on failure. Data, secrets and site settings stay on the deployment host.

| Your situation | Where to look |
| --- | --- |
| An existing site that needs a new version | This document |
| A new environment, or running the binaries directly | [Deploy Corgi](../README.md) |
| Two or more Gateways | [HA deployment](../ha/README.md). This process causes brief downtime and does not apply |

## Required tools

- **Workstation**: Bash, Git, patch, Python 3, curl, OpenSSL, shasum and Docker with Buildx.
- **Deployment host**: Bash, flock and Docker Compose v2, reachable with an SSH key. The host must already be in `known_hosts`.
- **Database**: the deployment host can run `psql`, `pg_dump` and `pg_restore`. They may be commands inside a container.

## First-time setup

1. Copy [site.env.example](site.env.example) to the Git-ignored `local/<environment>/site.env` and fill in the real values. This file holds no passwords.
2. For a new site, copy [compose.example.yml](compose.example.yml) to `SITE_DIR/compose.yml` on the deployment host, create `SITE_DIR/gateway.env` from [gateway.env.example](../gateway.env.example), and put the secret files in `SITE_DIR/secrets/`. You can set the container name, port and network names in `SITE_DIR/.env` with `CORGI_CONTAINER`, `CORGI_PORT`, `CORGI_INGRESS_NETWORK` and `CORGI_DATA_NETWORK`. The container runs as UID 65532, which must be able to read the secret files and write to the artifact directory.
3. Create the new site's database as described in [Deploy Corgi](../README.md#2-prepare-the-database).

The script only updates a site that is **already running and healthy**. Start a new site for the first time with `docker compose up -d --wait` on the host.

## Update steps

These examples use `local/example/site.env`. The commit at the end is optional and defaults to `HEAD`. Only committed content is packaged.

```sh
site=local/example/site.env
deploy/container/update-site.sh "$site" check 1a2b3c4d
deploy/container/update-site.sh "$site" rehearse 1a2b3c4d   # only when tables change
deploy/container/update-site.sh "$site" deploy 1a2b3c4d
deploy/container/update-site.sh "$site" status 1a2b3c4d
```

| Command | What it does | Effect on the site |
| --- | --- | --- |
| `check` | Confirms the patch applies to this commit and shows the current version, schema and number of running tasks | No downtime |
| `rehearse` | Downloads a database backup and tests the conversion and rollback locally | No downtime |
| `deploy` | Builds, uploads, backs up, converts and upgrades, then checks the external entry point | Brief downtime |
| `rollback` | Restores the previous image, settings and schema | Brief downtime |
| `status` | Shows the current state and checks the external entry point | No downtime |

`check` and `status` place a check script in `SITE_DIR/releases/status/` on the host. They do not change the service.

### Safeguards in `deploy`

- It does not start while tasks are running. Set `ALLOW_ACTIVE_TASKS=1` only if you are sure you want to continue.
- If the schema differs and no conversion SQL is provided, it stops before any downtime.
- After stopping the service it backs up first. If the conversion or startup fails, it restores the previous version automatically.
- If the external check fails, it does **not** roll back automatically, because the reverse proxy may be the cause. Check the proxy first, then decide whether to run `rollback`.

## When tables change

`check` prints two `schema` values in the form `version:checksum`. If they match, you can deploy directly.

**If the target version has new migration files** (for example, the current value is `1:…` and the target is `1:…,2:…`), back up the database, run the migration, then deploy as usual:

```sh
FLYWAY_URL=jdbc:postgresql://db.example.invalid:5432/corgi FLYWAY_USER=corgi FLYWAY_PASSWORD="$PASSWORD" scripts/flyway.sh migrate validate
```

The migration needs no downtime, because new migration files always let the previous Gateway version keep working. To go back, just return to the previous image.

### Sites created before RC1

A different checksum after `1:` means the database was created before `1.0.0-rc.1` froze V1. You have two options:

- **Rebuild the database**: all data is lost, and all keys, credentials and IDs must be created again.
- **Keep the data**: write a one-time conversion SQL for this site.

The project does not include conversion SQL. Put yours in `local/<environment>/` and set `MIGRATE_SQL` and `ROLLBACK_SQL`. Both files must meet these conditions:

1. Everything runs in one transaction, so a failure leaves no partial changes.
2. It first confirms that the checksum in `flyway_schema_history` is the expected old value, and aborts otherwise.
3. It switches to the database owner with `SET LOCAL ROLE`, so new objects get the right owner.
4. It updates the checksum at the end. Get the new value with this command:

```sh
git show 1a2b3c4d:db/migrations/V1__baseline.sql | python3 deploy/container/schema-checksum.py
```

`rehearse` uses a temporary in-memory database to confirm four things, and all must pass:

- The converted schema matches a fresh database and passes Flyway validation.
- All values in existing columns are unchanged.
- The schema after rollback matches the original.
- After rollback, all values in the original columns are unchanged.

It lists added and removed columns. **Removed columns are not compared**, so check yourself that their data has moved to new columns. If an existing column has to change its value, `rehearse` reports a failure and you must check the difference separately.

## Return to the previous version

```sh
deploy/container/update-site.sh "$site" rollback
```

- You can only go back once, to the version before the most recent deployment.
- Data added after the upgrade is kept, but anything stored only in new columns is lost.
- The old image must still be on the host. Keep the previous version when you clean up images.
- If automatic rollback is not possible, follow the error message to restore that deployment's `database.dump`. This loses data created after the upgrade.

The backup, settings and SQL of each deployment are in `SITE_DIR/releases/<time>-<commit>/` on the host. Backups contain credential hashes and encrypted credentials. Keep their permissions at 0700 and delete them when no longer needed.

## Site patches

The default image suits a dedicated domain and a dedicated Redis. These cases currently need source changes through `SITE_PATCH`:

- The admin console lives under a subpath, such as `https://example.invalid/corgi/`.
- Several systems share Redis and need an ACL account or a key prefix.

The patch must match that version's source exactly, or the build stops. Run `check` before every upgrade. To redeploy the same commit with a different patch, change `IMAGE_TAG_PREFIX` first, or the previous image will be overwritten.

## Checks after deployment

`deploy` only confirms container health, JWKS and the admin console home page. Also check these yourself:

1. Sign in to the admin console and open each page to confirm it loads data.
2. Run discovery with each consumer's own key, and confirm the targets are `available` and their Agent Cards can be fetched.
3. Query another workspace with one consumer's key and confirm it is denied.
4. Confirm that outbound agents have reconnected.
