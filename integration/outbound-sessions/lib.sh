#!/usr/bin/env bash
# 共用函式：建置、隔離資料庫、啟停本機 Gateway。由其他腳本 source。
# 安全規則：只連本機迴路位址；永遠拒絕 18081；token 只存在環境變數與暫存檔，不輸出。

OS_ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
OS_DIR="$OS_ROOT/integration/outbound-sessions"
OS_DB_BASE=${GATEWAY_TEST_DATABASE_URL:-}
OS_BASE_PORT=${OS_BASE_PORT:-18490}

os_log() { printf '%s\n' "$*" >&2; }

os_guard_dsn() {
  case "$OS_DB_BASE" in
    "") os_log '請設定 GATEWAY_TEST_DATABASE_URL'; return 2 ;;
    *18081*) os_log '拒絕：資料庫位址含 18081（正式服務）'; return 2 ;;
    postgres://*@127.0.0.1:*|postgres://*@localhost:*|postgres://*@\[::1\]:*) ;;
    *) os_log '拒絕：只允許本機迴路的隔離 PostgreSQL'; return 2 ;;
  esac
}

# os_init <name>：建立暫存目錄、產生隨機憑證、建置工具與 Gateway。
os_init() {
  OS_NAME=$1
  os_guard_dsn || exit 2
  export OS_FIXTURE_RUN="$(date -u +%s)-$$"
  OS_TMP=$(mktemp -d "${TMPDIR:-/tmp}/os12-$OS_NAME.XXXXXX")
  OS_PIDS=()
  OS_DATABASE="corgi_os_${OS_NAME//-/_}_$(date -u +%s)_$$"
  export OS_DATABASE
  OS_ADMIN_TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  OS_METRICS_TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  export OS_ADMIN_TOKEN OS_METRICS_TOKEN
  OS_ENC_KEY=$(head -c 32 /dev/urandom | base64)
  trap os_cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  ( cd "$OS_ROOT" && go build -o "$OS_TMP/osctl" ./integration/outbound-sessions/osctl ) || { os_log '建置 osctl 失敗'; exit 1; }
  if [[ -z "${OS_GATEWAY_BIN:-}" ]]; then
    ( cd "$OS_ROOT" && go build -o "$OS_TMP/gateway" ./integration/cmd/gateway-fixture ) || { os_log '建置 Gateway 失敗'; exit 1; }
    OS_GATEWAY_BIN="$OS_TMP/gateway"
  fi
}

# os_db_url：以指定隔離環境的連線設定選取本次驗收資料庫。
os_db_url() {
  python3 -I - "$OS_DATABASE" <<'PYURL'
import os
import sys
from urllib.parse import urlsplit

dsn = urlsplit(os.environ["GATEWAY_TEST_DATABASE_URL"])
print(dsn._replace(path="/" + sys.argv[1]).geturl())
PYURL
}

# os_db_prepare：建立空資料庫，再以 Flyway 套用 schema。
os_db_prepare() {
  if ! "$OS_TMP/osctl" database create 2>"$OS_TMP/database.err"; then
    os_log "隔離 PostgreSQL 無法建立測試資料庫"
    exit 1
  fi
  OS_DATABASE_READY=1
  local jdbc user password
  {
    IFS= read -r jdbc
    IFS= read -r user
    IFS= read -r password
  } < <(python3 -I - "$(os_db_url)" <<'PYDSN'
import sys
from urllib.parse import unquote, urlsplit

dsn = urlsplit(sys.argv[1])
print("jdbc:postgresql://" + dsn.netloc.rsplit("@", 1)[-1] + dsn.path + ("?" + dsn.query if dsn.query else ""))
print(unquote(dsn.username or ""))
print(unquote(dsn.password or ""))
PYDSN
  )
  if ! FLYWAY_URL="$jdbc" FLYWAY_USER="$user" FLYWAY_PASSWORD="$password" \
      "$OS_ROOT/scripts/flyway.sh" migrate >"$OS_TMP/flyway.log" 2>&1; then
    os_log "Flyway migrate 失敗，見 $OS_TMP/flyway.log"; exit 1
  fi
  # Resolve server-generated IDs before both measured instances load their approvals.
  export GATEWAY_ADMIN_CONFIG='{}' OS_PROJECT_IDS='{}'
  if [[ "$OS_NAME" == provider || "$OS_NAME" == netfault ]]; then
    os_start_gateway 1
    OS_PROJECT_IDS=$(os_create_projects "$OS_GW_URL_1")
    os_stop_gateway 1
    GATEWAY_ADMIN_CONFIG=$(os_resource_hosts)
  fi
}

os_create_projects() {
  python3 -I - "$OS_NAME" "$OS_FIXTURE_RUN" "$1" <<'PYPROJECTS'
import json, os, sys, urllib.request

scenario, run, base = sys.argv[1:]
def create(path, body):
    req = urllib.request.Request(base + "/v1/admin/workspaces" + path, data=json.dumps(body).encode(),
        headers={"Authorization": "Bearer " + os.environ["OS_ADMIN_TOKEN"], "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=10) as response:
        if response.status != 201:
            raise RuntimeError("fixture creation failed")
        return json.load(response)

projects = {}
if scenario == "provider":
    policy = {"capabilities": ["work"], "resource_pools": ["default"], "max_concurrency": 1,
              "model_ids": ["summary-v1"], "model_request_budget": 1000}
    scopes = [(case + "-team", case + "-proj") for case in ("sa9-nows", "sa9-ws", "sa10", "sa11", "sa11-late", "sa1")]
else:
    policy = {"capabilities": ["notes.summarize"], "resource_pools": ["os12-pool-" + run],
              "max_concurrency": 100000, "model_ids": ["assistant"], "model_request_budget": 100000}
    scopes = [("os12-ws-" + run, "os12-" + run)]
for workspace, slug in scopes:
    create("", {"id": workspace, "name": workspace})
    projects[workspace] = create("/" + workspace + "/projects",
        {"slug": slug, "name": slug, "policy": policy, "limits": policy})["id"]
print(json.dumps(projects))
PYPROJECTS
}

# Only scenarios that claim work need resource host approvals.
os_resource_hosts() {
  python3 -I - "$OS_NAME" "$OS_FIXTURE_RUN" <<'PYHOSTS'
import json, os, sys
projects = json.loads(os.environ["OS_PROJECT_IDS"])
scenario, run = sys.argv[1:]
hosts = []
if scenario == "provider":
    for ws, project in projects.items():
        hosts.append((ws, project, ws.removesuffix("-team") + "-node"))
elif scenario == "netfault":
    for case in ("outage_45s", "outage_70s", "reject_upgrade", "proxy_read_timeout_60s", "gateway_rolling_restart"):
        hosts.append(("os12-ws-" + run, projects["os12-ws-" + run], "os12-" + case.replace("_", "-")))
print(json.dumps({"agent_resource_policy_host_approvals": [
    {"workspace_id": w, "project_id": p, "node_id": n, "model_route": "gateway",
     "runtime_capabilities": ["layered_load"]} for w, p, n in hosts]}))
PYHOSTS
}

# os_start_gateway <編號> [額外環境變數…]：啟動第 N 個 Gateway，位址存入 OS_GW_URL_<N>。
os_start_gateway() {
  local n=$1; shift
  local port=$((OS_BASE_PORT + n)) mport=$((OS_BASE_PORT + 100 + n))
  [[ $port -ne 18081 && $mport -ne 18081 ]] || { os_log '拒絕使用 18081'; exit 2; }
  env GATEWAY_DATABASE_URL="$(os_db_url)" GATEWAY_ENCRYPTION_KEY="$OS_ENC_KEY" \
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
  if [[ -n "${OS_DATABASE_READY:-}" ]]; then
    "$OS_TMP/osctl" database drop 2>/dev/null || true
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
