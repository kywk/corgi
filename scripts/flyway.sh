#!/usr/bin/env bash
# 以 Flyway 管理 schema：有本機 flyway CLI 就用，否則用固定版本的容器映像。
# 連線資訊只從環境變數讀取：FLYWAY_URL（jdbc:postgresql://...）、FLYWAY_USER、FLYWAY_PASSWORD。
# 沒有 FLYWAY_URL 時改用 Gateway 的 GATEWAY_DATABASE_HOST、PORT、NAME、USER、PASSWORD、SSLMODE、SCHEMA。
# 用法：scripts/flyway.sh <migrate|validate|info|clean ...>
# clean 預設停用；僅限本地或測試資料庫：FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean
set -euo pipefail

FLYWAY_IMAGE="${FLYWAY_IMAGE:-flyway/flyway:13.13.0}"

if [[ -z "${FLYWAY_URL:-}" && -n "${GATEWAY_DATABASE_HOST:-}" ]]; then
  FLYWAY_URL="jdbc:postgresql://$GATEWAY_DATABASE_HOST:${GATEWAY_DATABASE_PORT:-5432}/${GATEWAY_DATABASE_NAME:?}"
  FLYWAY_URL+="${GATEWAY_DATABASE_SSLMODE:+?sslmode=$GATEWAY_DATABASE_SSLMODE}"
  FLYWAY_USER="${FLYWAY_USER:-${GATEWAY_DATABASE_USER:?}}"
  if [[ -z "${FLYWAY_PASSWORD:-}" && -n "${GATEWAY_DATABASE_PASSWORD_FILE:-}" ]]; then
    FLYWAY_PASSWORD="$(< "$GATEWAY_DATABASE_PASSWORD_FILE")"
  fi
  FLYWAY_PASSWORD="${FLYWAY_PASSWORD:-${GATEWAY_DATABASE_PASSWORD:-}}"
  export FLYWAY_URL FLYWAY_USER FLYWAY_PASSWORD
fi
if [[ -n "${GATEWAY_DATABASE_SCHEMA:-}" ]]; then
  export FLYWAY_DEFAULT_SCHEMA="${FLYWAY_DEFAULT_SCHEMA:-$GATEWAY_DATABASE_SCHEMA}" FLYWAY_SCHEMAS="${FLYWAY_SCHEMAS:-$GATEWAY_DATABASE_SCHEMA}"
fi
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if command -v flyway >/dev/null 2>&1; then
  cd "$root"
  exec flyway -configFiles=db/flyway.toml "$@"
fi

# 容器內的 localhost 不是主機；連主機資料庫時改用 host.docker.internal。
url="${FLYWAY_URL:-}"
url="${url//\/\/127.0.0.1/\/\/host.docker.internal}"
url="${url//\/\/localhost/\/\/host.docker.internal}"
env_args=(-e "FLYWAY_URL=$url" -e FLYWAY_USER -e FLYWAY_PASSWORD -e FLYWAY_CLEAN_DISABLED -e FLYWAY_DEFAULT_SCHEMA -e FLYWAY_SCHEMAS)
exec docker run --rm --add-host=host.docker.internal:host-gateway "${env_args[@]}" \
  -v "$root/db/migrations:/flyway/sql:ro" -v "$root/db/flyway.toml:/flyway/conf/flyway.toml:ro" \
  "$FLYWAY_IMAGE" -configFiles=/flyway/conf/flyway.toml -locations=filesystem:/flyway/sql "$@"
