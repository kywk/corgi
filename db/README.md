# Database schema

English | [繁體中文](README.zh-TW.md)

The schema is managed only by Flyway. Migration files are in `db/migrations/` and the settings are in `flyway.toml`.

```sh
set -eu
: "${FLYWAY_URL:?set the JDBC URL}" "${FLYWAY_USER:?set the database user}" "${FLYWAY_PASSWORD:?set the password}"
scripts/flyway.sh migrate
scripts/flyway.sh validate
```

- `scripts/flyway.sh` uses a local `flyway` CLI if there is one, otherwise a pinned `flyway/flyway` container image. Inside the container, `127.0.0.1` and `localhost` are replaced with `host.docker.internal`.
- [V1](migrations/V1__baseline.sql) is the initial structure, ordered by foreign key dependencies and frozen since `1.0.0-rc.1`. V2 to V5 add monitoring events, facts, capacity and rollups in turn. For later changes, add the next migration file and update [SchemaVersion](../internal/platform/database/database.go). Digests of published files are listed in [migrations.sha256](../contracts/baseline/migrations.sha256), and tests fail if their contents change.
- A new migration must let the previous Gateway version keep working. That way you can run `migrate` first and then replace instances one by one, or go straight back to the old image.
- At startup the Gateway checks `flyway_schema_history`. It refuses to start if the database is older than the program or has a failed migration. If the database is newer, it logs a warning and continues.
- Databases created before `1.0.0-rc.1` have a different V1 checksum and need to be rebuilt or [converted once](../deploy/container/README.md#sites-created-before-rc1).
- Clearing and rebuilding is only for local or test databases: `FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean`, then `migrate`.
- Go tests use `internal/testdb`. It names the template database after a hash of the migrations and copies a separate database for each test. `GATEWAY_TEST_DATABASE_URL` needs `CREATEDB`.
- With Compose, run Flyway as a one-off job and start the Gateway only after both migrate and validate succeed. See [deploying to an empty database](../deploy/README.md#2-prepare-the-database).
