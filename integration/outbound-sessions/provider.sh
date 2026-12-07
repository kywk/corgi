#!/usr/bin/env bash
# OS10 推論供應服務 S4 跨程序整合：manager.py 連出模式 ↔ 本分支 Gateway（outbound Provider）。
# 建置 Gateway，以隔離 schema 與本機假上游（Chat Completions 相容的 loopback 服務）驗證 SA9、SA10、SA11 與 SA1 的推論部分。
# 每個案例輸出一行 JSON（pass/fail 與證據：call_id、收據狀態、上游呼叫次數）。不輸出 token、Authorization 標頭或推論正文。
#
#   provider.sh [-c 案例[,案例…]] [-w websockets 的 python] [-s 系統 python3]
#   案例：sa9_nows sa9_ws sa10 sa11 sa1（預設全部；案例各用獨立 Provider／專案／節點，並行執行）
#   退出碼：0 全部 pass（或資料庫不可用而 skipped）；1 有 fail；2 參數或安全檢查不符。
set -euo pipefail
usage() { echo 'Usage: integration/outbound-sessions/provider.sh [-c sa9_nows,sa9_ws,sa10,sa11,sa1] [-w WS_PYTHON] [-s SYSTEM_PYTHON]'; }
cases=sa9_nows,sa9_ws,sa10,sa11,sa1
ws_python=${WS_PYTHON:-/private/tmp/claude-503/s/747667894030/scratchpad/venv/bin/python}
sys_python=${SYS_PYTHON:-python3}
while getopts 'c:w:s:h' opt; do
  case $opt in c) cases=$OPTARG ;; w) ws_python=$OPTARG ;; s) sys_python=$OPTARG ;; h) usage; exit 0 ;; *) usage >&2; exit 2 ;; esac
done

export OS_DB_BASE=${OS_DB_BASE:-postgres://ostest:ostest@127.0.0.1:55437/os10?sslmode=disable}
export OS_BASE_PORT=${OS_BASE_PORT:-18950}
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

# 前置檢查：無 websockets 的 python 必須真的沒有；有 websockets 的必須真的有。
"$sys_python" -c 'import websockets' 2>/dev/null && { os_log "$sys_python 已安裝 websockets，無法代表「無 websockets」"; exit 2; }
"$ws_python" -c 'import websockets' 2>/dev/null || { os_log "$ws_python 沒有 websockets"; exit 2; }

os_init provider
OS_SCHEMA="os10_provider_$(date -u +%s)_$$"
export OS_SCHEMA
os_db_prepare
( cd "$OS_ROOT" && go build -o "$OS_TMP/providerdb" ./integration/outbound-sessions/providerdb \
    && go build -o "$OS_TMP/backfill" ./cmd/workbench-backfill ) || { os_log '建置輔助工具失敗'; exit 1; }

# G1：預設期限 300 秒（SA9、SA10、SA11 長推論）；G2：期限 90 秒（SA11 超過截止時間）。同一資料庫。
os_start_gateway 1 GATEWAY_MODEL_CALL_TIMEOUT=300
os_start_gateway 2 GATEWAY_MODEL_CALL_TIMEOUT=90

export OS_TMP OS_ROOT OS_GW_URL_1 OS_GW_URL_2 OS_ADMIN_TOKEN
export OS_GW_PID_1=${OS_PIDS[1]} OS_GW_PID_2=${OS_PIDS[2]}
export OS_GW_PORT_1=$((OS_BASE_PORT + 1)) OS_GW_PORT_2=$((OS_BASE_PORT + 2))
export PROVIDER_DSN="$(os_db_url)" OS_DB_PORT=55437
export OS_MANAGER_PY="$OS_ROOT/plugins/manager/skills/corgi-manager/scripts/manager.py"
export OS_SYS_PYTHON=$sys_python OS_WS_PYTHON=$ws_python OS_CASES=$cases

status=0
"$sys_python" -I "$OS_DIR/provider_driver.py" || status=$?
exit "$status"
