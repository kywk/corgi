#!/usr/bin/env bash
# Run inside the unpacked release. No implicit migration, restart or traffic switch.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
fail() { echo "$*" >&2; exit 1; }
check_bundle() {
  [[ -s SHA256SUMS && -x bin/gateway && -s admin/index.html ]] || fail 'Incomplete release'
  shasum -a 256 -c SHA256SUMS >/dev/null
  [[ $(cat REVISION) == "${CORGI_REVISION:?expected full Git SHA}" ]] || fail 'Unexpected revision'
}
db_env() {
  : "${PGHOST:?}" "${PGPORT:?}" "${PGDATABASE:?}" "${PGUSER:?}" "${FLYWAY_PASSWORD:?}"
  [[ $PGHOST =~ ^[a-zA-Z0-9.-]+$ && $PGPORT =~ ^[0-9]+$ && $PGDATABASE =~ ^[a-zA-Z0-9_-]+$ ]] || fail 'Expected a single DNS/IPv4 host, numeric port and simple database name'
  unset PGHOSTADDR PGSERVICE PGSERVICEFILE
  export FLYWAY_URL="jdbc:postgresql://$PGHOST:$PGPORT/$PGDATABASE" FLYWAY_USER="$PGUSER"
  export FLYWAY_DEFAULT_SCHEMA=public FLYWAY_SCHEMAS=public
  export FLYWAY_CLEAN_DISABLED=true FLYWAY_BASELINE_ON_MIGRATE=false
  export PGOPTIONS='-c search_path=public'
}
query() { PGPASSWORD="$FLYWAY_PASSWORD" psql -XAtq -w -v ON_ERROR_STOP=1 "$@"; }
check_db() {
  scripts/flyway.sh validate
  version=$(query -c "SELECT max(version::int) FROM public.flyway_schema_history WHERE success AND version IS NOT NULL")
  [[ $version == 18 ]] || fail 'Expected Flyway V18'
  missing=$(query -f deploy/check-subproject.sql)
  [[ -z $missing ]] || fail "Missing relations: $missing"
}
case "$*" in
  verify) check_bundle ;;
  init-db|check-db)
    check_bundle
    db_env
    if [[ $1 == init-db ]]; then
      [[ ${CONFIRM_EMPTY_DB:-} == "$PGHOST:$PGPORT/$PGDATABASE" ]] || fail 'Confirm the new DB target'
      empty=$(query -c "SELECT NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema')")
      [[ $empty == t ]] || fail 'Database is not empty'
      scripts/flyway.sh migrate
    fi
    check_db ;;
  start)
    check_bundle
    : "${GATEWAY_DATABASE_URL:?}" "${GATEWAY_BOOTSTRAP_TOKEN:?}" "${GATEWAY_ENCRYPTION_KEY:?}"
    : "${GATEWAY_ADMIN_CONFIG:?}" "${GATEWAY_ADMIN_ORIGIN:?}" "${GATEWAY_PUBLIC_BASE_URL:?}"
    [[ $GATEWAY_PUBLIC_BASE_URL == https://* ]] || fail 'HTTPS base required'
    if [[ -n ${GATEWAY_ARTIFACT_DIR:-} ]]; then
      [[ $GATEWAY_ARTIFACT_DIR == /* && -d $GATEWAY_ARTIFACT_DIR && -w $GATEWAY_ARTIFACT_DIR && -z ${GATEWAY_ARTIFACT_BUCKET:-} ]] || fail 'Choose one writable absolute artifact directory or S3'
    else
      : "${GATEWAY_ARTIFACT_BUCKET:?}" "${AWS_REGION:?}"
    fi
    export GATEWAY_ADMIN_DIR="$PWD/admin"
    exec bin/gateway ;;
  probe)
    base=${GATEWAY_PUBLIC_BASE_URL%/}
    [[ $base =~ ^https://[^/@?#]+(/[^?#]*)?$ ]] || fail 'Expected HTTPS base without credentials, query or fragment'
    body=$(mktemp)
    trap 'rm -f "$body"' EXIT
    get() {
      status=$(curl -q -sS --max-time 15 --output "$body" --write-out '%{http_code}' "$base/$1")
      [[ $status == 200 ]] || fail "Unexpected HTTP $status at /$1"
    }
    get healthz
    python3 -c 'import json,sys; sys.exit(json.load(sys.stdin).get("status") != "ok")' < "$body"
    get ''
    grep -Eiq '<html([ >])' "$body" || fail 'Expected HTML'
    echo 'HTTPS health and HTML OK' ;;
  *) echo 'Usage: deploy/release.sh verify|init-db|check-db|start|probe' >&2; exit 2 ;;
esac
