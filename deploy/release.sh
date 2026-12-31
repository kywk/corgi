#!/usr/bin/env bash
# Run inside the unpacked release. No implicit migration, restart or traffic switch.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
fail() { echo "$*" >&2; exit 1; }
usage() { echo 'Usage: deploy/release.sh verify|preflight|init-db|check-db|start [--mode=MODE]|probe' >&2; exit 2; }
check_bundle() {
  [[ -s SHA256SUMS && -s REVISION && -s LICENSE && -s NOTICE && -s admin/index.html && -x scripts/flyway.sh && -s db/flyway.toml ]] || fail 'Incomplete release'
  local name
  for name in corgi-gateway corgi corgi-bridge; do
    [[ -x bin/$name ]] || fail "Missing binary: $name"
  done
  shasum -a 256 -c SHA256SUMS >/dev/null
  [[ $(cat REVISION) == "${CORGI_REVISION:?expected full Git SHA}" ]] || fail 'Unexpected revision'
}
preflight() {
  [[ ${CORGI_REVISION:-} =~ ^[0-9a-f]{40}$ ]] || fail 'Expected full Git SHA'
  [[ ${CORGI_MANIFEST_SHA256:-} =~ ^[0-9a-f]{64}$ ]] || fail 'Expected trusted SHA256SUMS digest'
  [[ -f SHA256SUMS && ! -L SHA256SUMS ]] || fail 'Missing regular manifest'
  [[ $(shasum -a 256 SHA256SUMS) == "$CORGI_MANIFEST_SHA256  SHA256SUMS" ]] || fail 'Unexpected manifest'
  # A stale file (notably an extra migration) is invisible to shasum -c.
  python3 -I -B -S -c '
import os, sys
def abort(*_):
    sys.exit("Unexpected release contents")
with open("SHA256SUMS", encoding="utf-8") as manifest:
    expected = {line.rstrip("\n")[66:] for line in manifest}
actual = set()
for root, dirs, files in os.walk(".", onerror=abort):
    for name in dirs + files:
        path = os.path.join(root, name)
        if os.path.islink(path):
            abort()
    for name in files:
        path = os.path.join(root, name)
        if not os.path.isfile(path):
            abort()
        actual.add(os.path.relpath(path))
if actual != expected | {"SHA256SUMS"}:
    abort()
'
  [[ -s db/migrations/V1__baseline.sql ]] || fail 'Missing database baseline'
  check_bundle
  export GATEWAY_ADMIN_DIR="$PWD/admin"
  bin/corgi-gateway check-config
  echo 'Offline release and configuration checks passed'
}
db_env() {
  : "${PGHOST:?}" "${PGPORT:?}" "${PGDATABASE:?}" "${PGUSER:?}" "${FLYWAY_PASSWORD:?}"
  [[ $PGHOST =~ ^[a-zA-Z0-9.-]+$ && $PGPORT =~ ^[0-9]+$ && $PGDATABASE =~ ^[a-zA-Z0-9_-]+$ ]] || fail 'Expected a single DNS/IPv4 host, numeric port and simple database name'
  schema=${GATEWAY_DATABASE_SCHEMA:-public}
  [[ $schema =~ ^[a-z_][a-z0-9_]*$ ]] || fail 'Expected a simple lowercase schema name'
  unset PGHOSTADDR PGSERVICE PGSERVICEFILE
  export FLYWAY_URL="jdbc:postgresql://$PGHOST:$PGPORT/$PGDATABASE${PGSSLMODE:+?sslmode=$PGSSLMODE}" FLYWAY_USER="$PGUSER"
  export FLYWAY_DEFAULT_SCHEMA=$schema FLYWAY_SCHEMAS=$schema
  export FLYWAY_CLEAN_DISABLED=true FLYWAY_BASELINE_ON_MIGRATE=false
  export PGOPTIONS="-c search_path=$schema"
}
query() { PGPASSWORD="$FLYWAY_PASSWORD" psql -XAtq -w -v ON_ERROR_STOP=1 "$@"; }
check_db() {
  scripts/flyway.sh validate -defaultSchema="$schema" -schemas="$schema" -ignoreMigrationPatterns=
}
[[ ${1:-} == start || $# == 1 ]] || usage
case "${1:-}" in
  preflight) preflight ;;
  verify) check_bundle ;;
  init-db|check-db)
    check_bundle
    db_env
    if [[ $1 == init-db ]]; then
      [[ ${CONFIRM_EMPTY_DB:-} == "$PGHOST:$PGPORT/$PGDATABASE" ]] || fail 'Confirm the new DB target'
      empty=$(query -c "SELECT NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema')")
      [[ $empty == t ]] || fail 'Database is not empty'
      scripts/flyway.sh migrate -defaultSchema="$schema" -schemas="$schema"
    fi
    check_db ;;
  start)
    shift
    check_bundle
    export GATEWAY_ADMIN_DIR="$PWD/admin"
    exec bin/corgi-gateway "$@" ;;
  probe)
    base=${GATEWAY_PUBLIC_URL:-http://127.0.0.1:8080}
    base=${base%/}
    [[ $base =~ ^https?://[^/@?#]+(/[^?#]*)?$ ]] || fail 'Expected HTTP(S) base without credentials, query or fragment'
    body=$(mktemp)
    trap 'rm -f "$body"' EXIT
    get() {
      status=$(curl -q -sS --max-time 15 --output "$body" --write-out '%{http_code}' "$base/$1")
      [[ $status == 200 ]] || fail "Unexpected HTTP $status at /$1"
    }
    get v1/.well-known/jwks.json
    python3 -c 'import json,sys; sys.exit(not json.load(sys.stdin).get("keys"))' < "$body"
    admin=${GATEWAY_ADMIN_BASE_PATH:-/admin}
    admin=${admin#/}
    get "${admin%/}/"
    grep -Eiq '<html([ >])' "$body" || fail 'Expected HTML'
    echo 'JWKS and admin HTML OK' ;;
  *) usage ;;
esac
