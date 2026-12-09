#!/usr/bin/env bash
# 以 Flyway 管理 schema：有本機 flyway CLI 就用，否則用固定版本的容器映像。
# 連線資訊只從環境變數讀取：FLYWAY_URL（jdbc:postgresql://...）、FLYWAY_USER、FLYWAY_PASSWORD。
# 用法：scripts/flyway.sh <migrate|validate|info|clean ...>
# clean 預設停用；僅限本地或測試資料庫：FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean
set -euo pipefail

FLYWAY_IMAGE="${FLYWAY_IMAGE:-flyway/flyway:13.13.0}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if command -v flyway >/dev/null 2>&1; then
  cd "$root"
  exec flyway -configFiles=db/flyway.toml "$@"
fi

# 容器內的 localhost 不是主機；連主機資料庫時改用 host.docker.internal。
url="${FLYWAY_URL:-}"
url="${url//\/\/127.0.0.1/\/\/host.docker.internal}"
url="${url//\/\/localhost/\/\/host.docker.internal}"
env_args=(-e "FLYWAY_URL=$url" -e FLYWAY_USER -e FLYWAY_PASSWORD -e FLYWAY_CLEAN_DISABLED)
exec docker run --rm --add-host=host.docker.internal:host-gateway "${env_args[@]}" \
  -v "$root/db/migrations:/flyway/sql:ro" -v "$root/db/flyway.toml:/flyway/conf/flyway.toml:ro" \
  "$FLYWAY_IMAGE" -configFiles=/flyway/conf/flyway.toml -locations=filesystem:/flyway/sql "$@"
