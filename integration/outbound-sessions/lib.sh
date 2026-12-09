#!/usr/bin/env bash
# 共用函式：建置、隔離 schema、啟停本機 Gateway。由其他腳本 source。
# 安全規則：只連本機迴路位址；永遠拒絕 18081；token 只存在環境變數與暫存檔，不輸出。

OS_ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
OS_DIR="$OS_ROOT/integration/outbound-sessions"
OS_DB_BASE=${OS_DB_BASE:-postgres://ostest:ostest@127.0.0.1:55437/os12?sslmode=disable}
OS_BASE_PORT=${OS_BASE_PORT:-18490}

os_log() { printf '%s\n' "$*" >&2; }

os_guard_dsn() {
  case "$OS_DB_BASE" in
    *18081*) os_log '拒絕：資料庫位址含 18081（正式服務）'; return 2 ;;
    postgres://*@127.0.0.1:*|postgres://*@localhost:*|postgres://*@\[::1\]:*) ;;
    *) os_log '拒絕：只允許本機迴路的隔離 PostgreSQL'; return 2 ;;
  esac
}

# os_init <name>：建立暫存目錄、產生隨機憑證、建置工具與 Gateway。
os_init() {
  OS_NAME=$1
  os_guard_dsn || exit 2
  OS_TMP=$(mktemp -d "${TMPDIR:-/tmp}/os12-$OS_NAME.XXXXXX")
  OS_PIDS=()
  OS_SCHEMA="os12_${OS_NAME//-/_}_$(date -u +%s)_$$"
  export OS_SCHEMA
  OS_ADMIN_TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  OS_METRICS_TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  export OS_ADMIN_TOKEN OS_METRICS_TOKEN
  OS_ENC_KEY=$(head -c 32 /dev/urandom | base64)
  trap os_cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  ( cd "$OS_ROOT" && go build -o "$OS_TMP/osctl" ./integration/outbound-sessions/osctl ) || { os_log '建置 osctl 失敗'; exit 1; }
  if [[ -z "${OS_GATEWAY_BIN:-}" ]]; then
    ( cd "$OS_ROOT" && go build -o "$OS_TMP/gateway" ./cmd/gateway ) || { os_log '建置 Gateway 失敗'; exit 1; }
    OS_GATEWAY_BIN="$OS_TMP/gateway"
  fi
}

# os_db_url：帶隔離 schema 的資料庫位址。
os_db_url() {
  local sep='&'
  [[ "$OS_DB_BASE" == *\?* ]] || sep='?'
  printf '%s%ssearch_path=%s' "$OS_DB_BASE" "$sep" "$OS_SCHEMA"
}

# os_db_prepare：建立隔離 schema；資料庫不可用時回報 skipped 並結束（退出碼 0）。
os_db_prepare() {
  if ! "$OS_TMP/osctl" schema create -dsn "$OS_DB_BASE" 2>"$OS_TMP/schema.err"; then
    os_log "skipped：隔離 PostgreSQL 不可用（$(tr -d '\n' <"$OS_TMP/schema.err" | cut -c1-160)）"
    printf '{"scenario":"%s","status":"skipped","reason":"isolated PostgreSQL unavailable"}\n' "$OS_NAME"
    exit 0
  fi
  OS_SCHEMA_READY=1
  # 隔離 schema 以 Flyway 建表；search_path 由 defaultSchema 指定。
  local rest=${OS_DB_BASE#postgres://} creds hostdb
  creds=${rest%%@*}; hostdb=${rest#*@}; hostdb=${hostdb%%\?*}
  if ! FLYWAY_URL="jdbc:postgresql://$hostdb" FLYWAY_USER="${creds%%:*}" FLYWAY_PASSWORD="${creds#*:}" \
      FLYWAY_DEFAULT_SCHEMA="$OS_SCHEMA" FLYWAY_SCHEMAS="$OS_SCHEMA" "$OS_ROOT/scripts/flyway.sh" migrate >"$OS_TMP/flyway.log" 2>&1; then
    os_log "Flyway migrate 失敗，見 $OS_TMP/flyway.log"; exit 1
  fi
}

# os_start_gateway <編號> [額外環境變數…]：啟動第 N 個 Gateway，位址存入 OS_GW_URL_<N>。
os_start_gateway() {
  local n=$1; shift
  local port=$((OS_BASE_PORT + n)) mport=$((OS_BASE_PORT + 100 + n))
  [[ $port -ne 18081 && $mport -ne 18081 ]] || { os_log '拒絕使用 18081'; exit 2; }
  env GATEWAY_DATABASE_URL="$(os_db_url)" GATEWAY_BOOTSTRAP_TOKEN="$OS_ADMIN_TOKEN" GATEWAY_ENCRYPTION_KEY="$OS_ENC_KEY" \
    GATEWAY_ADDR="127.0.0.1:$port" GATEWAY_METRICS_ADDR="127.0.0.1:$mport" GATEWAY_METRICS_TOKEN="$OS_METRICS_TOKEN" "$@" \
    "$OS_GATEWAY_BIN" >>"$OS_TMP/gateway-$n.log" 2>&1 &
  OS_PIDS[$n]=$!
  printf -v "OS_GW_URL_$n" 'http://127.0.0.1:%s' "$port"
  printf -v "OS_GW_METRICS_$n" 'http://127.0.0.1:%s/metrics' "$mport"
  os_wait_health "$port" || { os_log "Gateway $n 沒有就緒，日誌：$OS_TMP/gateway-$n.log"; exit 1; }
}

os_wait_health() {
  local i
  for i in $(seq 1 60); do
    curl -fsS -o /dev/null "http://127.0.0.1:$1/healthz" 2>/dev/null && return 0
    sleep 0.5
  done
  return 1
}

os_stop_gateway() {
  local n=$1 pid=${OS_PIDS[$1]:-}
  [[ -n "$pid" ]] || return 0
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  OS_PIDS[$n]=
}

os_cleanup() {
  local status=$? n
  trap - EXIT
  for n in "${!OS_PIDS[@]}"; do os_stop_gateway "$n"; done
  local pf
  for pf in "$OS_TMP"/gw-*.pid; do [[ -f "$pf" ]] && kill "$(cat "$pf")" 2>/dev/null || true; done
  if [[ -n "${OS_SCHEMA_READY:-}" ]]; then
    "$OS_TMP/osctl" schema drop -dsn "$OS_DB_BASE" 2>/dev/null || true
  fi
  if (( status != 0 )) && [[ -n "${OS_TMP:-}" ]]; then os_log "診斷日誌保留於 $OS_TMP（不含 token）"; else rm -rf -- "${OS_TMP:-/nonexistent}"; fi
  exit "$status"
}

# os_summarize <jsonl 檔>：印出每行的 status 摘要到 stderr。
os_summarize() {
  python3 -I - "$1" <<'PY' >&2
import json, sys
for line in open(sys.argv[1]):
    try:
        d = json.loads(line)
    except ValueError:
        continue
    name = d.get("scenario") or d.get("phase") or d.get("event")
    if "status" in d:
        print(f"  [{d['status']}] {name} {d.get('reason','')}")
PY
}
