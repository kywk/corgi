#!/usr/bin/env bash
# Runs on the deployment host from its release directory. update-site.sh uploads and calls it.
set -euo pipefail
umask 077
release=$(cd "$(dirname "$0")" && pwd -P)
# shellcheck source=/dev/null
. "$release/release.env"
cd "$SITE_DIR"

fail() { echo "ERROR: $*" >&2; exit 1; }
say() { echo "[$(date +%H:%M:%S)] $*"; }
# DB_EXEC is a command prefix and must be split into words.
# shellcheck disable=SC2086
db() { $DB_EXEC psql -X -w -qAt -v ON_ERROR_STOP=1 -d "dbname=$DB_NAME options='-c search_path=$DB_SCHEMA'" "$@" < "${SQL_FILE:-/dev/null}"; }
image_id() { docker image inspect -f '{{.Id}}' "$1" 2>/dev/null || true; }
running() { docker inspect -f '{{.Image}} {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$CONTAINER"; }
schema() { db -c "SELECT string_agg(version || ':' || checksum, ',' ORDER BY installed_rank) FROM flyway_schema_history WHERE version IS NOT NULL AND success"; }
active() { db -c "SELECT count(*) FROM scheduler_tasks WHERE status NOT IN ('completed', 'failed', 'canceled', 'rejected')"; }
up() { docker compose -f compose.yml up -d --no-deps --pull never --force-recreate --wait --wait-timeout 120 "$SERVICE"; }
counts() {
  db -c "SELECT format('SELECT %L, count(*) FROM %I;', tablename, tablename) FROM pg_tables WHERE schemaname = current_schema() ORDER BY 1" > "$release/counts.sql"
  SQL_FILE="$release/counts.sql" db
}
lock() { exec 9> .gateway.lock; flock -n 9 || fail 'another deployment is running'; }

status() {
  local pending
  pending=$(active)
  echo "container  $(running)"
  echo "revision   $(docker inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$CONTAINER")"
  echo "schema     $(schema) (this release expects $SCHEMA_CHECKSUM)"
  echo "tasks      $pending active"
}

preflight() {
  [[ $(running) == *' running healthy' ]] || fail 'the current Gateway is not healthy'
  [[ $(grep -Ec "^ +image: $IMAGE_REPOSITORY:[A-Za-z0-9._-]+\$" compose.yml) == 1 ]] || fail 'compose.yml needs exactly one Gateway image line'
  [[ $(image_id "$IMAGE") == "$IMAGE_ID" ]] || fail 'the uploaded image does not match the local build'
  [[ $(active) == 0 || ${ALLOW_ACTIVE_TASKS:-} == 1 ]] || fail 'tasks are still active'
  if [[ $(schema) != "$SCHEMA_CHECKSUM" ]]; then
    [[ -s $release/migrate.sql && -s $release/rollback.sql ]] || fail 'the schema differs. Provide MIGRATE_SQL and ROLLBACK_SQL, or rebuild the database'
  fi
}

backup() {
  # shellcheck disable=SC2086
  $DB_EXEC pg_dump -Fc -d "$DB_NAME" < /dev/null > "$release/database.dump"
  # shellcheck disable=SC2086
  $DB_EXEC pg_restore --list < "$release/database.dump" > "$release/database.list"
  grep -q 'TABLE DATA' "$release/database.list" || fail 'the backup is not readable'
  say "backup saved: $release/database.dump"
}

convert() {
  [[ $(schema) != "$SCHEMA_CHECKSUM" ]] || { say 'schema unchanged'; return 0; }
  counts > "$release/rows.before"
  SQL_FILE="$release/migrate.sql" db
  counts > "$release/rows.after"
  diff "$release/rows.before" "$release/rows.after" || fail 'row counts changed during conversion'
  [[ $(schema) == "$SCHEMA_CHECKSUM" ]] || fail 'the conversion did not record the new schema'
  say "schema converted, $(wc -l < "$release/rows.after") tables kept every row"
}

switch() {
  sed -E "s|^( +image: )$IMAGE_REPOSITORY:[A-Za-z0-9._-]+\$|\1$IMAGE|" "$release/compose.before.yml" > "$release/compose.after.yml"
  cp "$release/compose.after.yml" compose.yml
  docker compose -f compose.yml config -q
  up
  [[ $(running) == "$IMAGE_ID running healthy" ]] || fail 'the new container is not healthy'
}

apply() { backup; convert; switch; }

undo() {
  docker compose -f compose.yml stop "$SERVICE"
  if [[ -s $release/migrate.sql && $(schema) == "$SCHEMA_CHECKSUM" && $(cat "$release/schema.before") != "$SCHEMA_CHECKSUM" ]]; then
    SQL_FILE="$release/rollback.sql" db
  fi
  [[ $(schema) == "$(cat "$release/schema.before")" ]] || fail 'the old schema is not back. Restore database.dump by hand'
  cp "$release/compose.before.yml" compose.yml
  up
  [[ $(running) == "$(cat "$release/image.before") running healthy" ]] || fail 'the previous Gateway is not healthy'
  say 'previous version restored'
}

deploy() {
  local rc
  lock
  preflight
  cp -p compose.yml "$release/compose.before.yml"
  schema > "$release/schema.before"
  docker inspect -f '{{.Image}}' "$CONTAINER" > "$release/image.before"
  say 'stopping the current Gateway'
  docker compose -f compose.yml stop "$SERVICE"
  set +e
  (set -e; apply)
  rc=$?
  set -e
  if [[ $rc != 0 ]]; then
    say 'deployment failed, restoring the previous version'
    undo
    exit 1
  fi
  basename "$release" > releases/latest
  say 'deployed'
  running
}

rollback() {
  lock
  [[ $(running) == "$IMAGE_ID "* ]] || fail 'this release is not the running version'
  [[ $(active) == 0 || ${ALLOW_ACTIVE_TASKS:-} == 1 ]] || fail 'tasks are still active'
  undo
  rm -f releases/latest
}

case ${1:-} in
  status|preflight|deploy|rollback) "$1" ;;
  *) fail 'expected status, preflight, deploy or rollback' ;;
esac
