#!/usr/bin/env bash
# Prove a conversion on a restored copy: same rows, same schema as a new database, and reversible.
set -euo pipefail
umask 077
[[ $# == 2 && -s $2 ]] || { echo 'Usage: deploy/container/rehearse-db.sh COMMIT DATABASE_DUMP' >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
revision=$(git -C "$root" rev-parse --verify "$1^{commit}")
dump=$2
owner=${DB_OWNER:-corgi}
schema=${DB_SCHEMA:-public}
[[ -s ${MIGRATE_SQL:-} && -s ${ROLLBACK_SQL:-} ]] || { echo 'Set MIGRATE_SQL and ROLLBACK_SQL' >&2; exit 2; }
mkdir -p "${WORK_DIR:=${TMPDIR:-/tmp}}"
work=$(mktemp -d "$WORK_DIR/rehearsal.XXXXXX")
name=corgi-rehearsal-$$
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf -- "$work"' EXIT
git -C "$root" archive "$revision" db/migrations db/flyway.toml scripts/flyway.sh | tar -xf - -C "$work"

export POSTGRES_PASSWORD FLYWAY_USER=postgres FLYWAY_PASSWORD
POSTGRES_PASSWORD=$(openssl rand -hex 24)
FLYWAY_PASSWORD=$POSTGRES_PASSWORD
# The copy lives in memory only and disappears with the container.
docker run --rm -d --name "$name" -e POSTGRES_PASSWORD -p 127.0.0.1::5432 --tmpfs /var/lib/postgresql/data "${POSTGRES_IMAGE:-postgres:16-alpine}" >/dev/null
until docker exec "$name" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; do sleep 0.3; done
address=$(docker port "$name" 5432/tcp | head -1)
pg() { docker exec -i "$name" psql -X -U postgres -qAt -v ON_ERROR_STOP=1 "$@"; }
flyway() { FLYWAY_URL="jdbc:postgresql://$address/$1?sslmode=disable" GATEWAY_DATABASE_SCHEMA=$schema bash "$work/scripts/flyway.sh" "$2" > "$work/flyway.log" 2>&1 || { cat "$work/flyway.log" >&2; return 1; }; }

schema() {
  docker exec "$name" pg_dump -U postgres --schema-only --no-owner --no-privileges -T flyway_schema_history -d "$1" |
    grep -vE '^(--|\\(un)?restrict|SET |SELECT pg_catalog|COMMENT ON SCHEMA|$)' | sed 's/,$//' | LC_ALL=C sort
}
columns() { pg -d "$1" -c "SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name <> 'flyway_schema_history' ORDER BY 1"; }
# Fingerprint every table by the columns that both databases have.
rows() {
  pg -d "$1" -v shared="$(cat "$work/shared")" <<'SQL' | pg -d "$1"
SELECT format('SELECT %L, count(*), md5(coalesce(string_agg(h, '''' ORDER BY h), '''')) FROM (SELECT md5(ROW(%s)::text) h FROM %I) s;',
  table_name, string_agg(quote_ident(column_name), ',' ORDER BY column_name), table_name)
FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name || '.' || column_name = ANY (string_to_array(:'shared', ','))
GROUP BY table_name ORDER BY table_name;
SQL
}

# A copied database does not inherit its settings, so set the path every time.
create() { pg -c "CREATE DATABASE $1 ${2:-}" -c "ALTER DATABASE $1 SET search_path TO \"$schema\""; }

pg -c "CREATE ROLE \"$owner\" LOGIN"
create site; create fresh
docker exec -i "$name" pg_restore -U postgres -d site --exit-on-error < "$dump"
flyway fresh migrate
create converted 'TEMPLATE site'
pg -d converted < "$MIGRATE_SQL"
create reverted 'TEMPLATE converted'
pg -d reverted < "$ROLLBACK_SQL"
columns site > "$work/a"; columns converted > "$work/b"
comm -12 <(LC_ALL=C sort "$work/a") <(LC_ALL=C sort "$work/b") | paste -sd, - > "$work/shared"
echo "Columns dropped: $(comm -23 <(LC_ALL=C sort "$work/a") <(LC_ALL=C sort "$work/b") | paste -sd' ' -)"
echo "Columns added:   $(comm -13 <(LC_ALL=C sort "$work/a") <(LC_ALL=C sort "$work/b") | paste -sd' ' -)"

diff <(schema converted) <(schema fresh) || { echo 'FAILED: converted schema differs from a new database' >&2; exit 1; }
flyway converted validate
rows site > "$work/before"
[[ -s $work/before ]] || { echo 'FAILED: no rows were compared' >&2; exit 1; }
diff "$work/before" <(rows converted) || { echo 'FAILED: the conversion changed existing values' >&2; exit 1; }
diff <(schema reverted) <(schema site) || { echo 'FAILED: rollback does not restore the schema' >&2; exit 1; }
diff "$work/before" <(rows reverted) || { echo 'FAILED: rollback changed existing values' >&2; exit 1; }
echo "OK: $(wc -l < "$work/before" | tr -d ' ') tables and views kept their values, the schema matches $revision, and rollback works"
