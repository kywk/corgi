#!/usr/bin/env bash
# 負載：單一 Gateway 維持 N 個閒置 WebSocket 與 N 個長輪詢 session（預設 N=2000、30 分鐘），
# 同時以基準流量送件；量測記憶體、goroutine、資料庫連線數與 p95 通知延遲。
# 端點尚未實作時回報 skipped（退出碼 0）。與容量基準的比較見 docs/guides/enterprise-capacity-baseline.md。
set -euo pipefail
usage() { echo 'Usage: integration/outbound-sessions/load.sh [-n 2000] [-d 30m] [-r 2] [-u RAMP=2m]'; }
n=${LOAD_N:-2000} dur=30m rate=2 ramp=2m
while getopts 'n:d:r:u:h' opt; do
  case $opt in n) n=$OPTARG ;; d) dur=$OPTARG ;; r) rate=$OPTARG ;; u) ramp=$OPTARG ;; h) usage; exit 0 ;; *) usage >&2; exit 2 ;; esac
done
[[ $n =~ ^[0-9]+$ ]] && (( n >= 1 )) || { usage >&2; exit 2; }
# 約 2N 條客戶端連線外加 Gateway 端的檔案描述符
ulimit -n $(( 2 * n * 2 + 4096 )) 2>/dev/null || os_warn_ulimit=1
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
[[ -z "${os_warn_ulimit:-}" ]] || os_log "警告：無法提高 ulimit -n，N 大時可能耗盡檔案描述符"
os_init load
os_db_prepare
os_start_gateway 1
out="$OS_TMP/load.jsonl"
set +e
"$OS_TMP/osctl" load -gateway "$OS_GW_URL_1" -n "$n" -duration "$dur" -ramp "$ramp" -rate "$rate" \
  -gateway-pid "${OS_PIDS[1]}" -metrics-url "$OS_GW_METRICS_1" -dsn "$(os_db_url)" >"$out"
status=$?
# SA13：負載後掃描隔離資料庫與 Gateway 日誌（token 樣式與本次管理／指標 token；輸出只含位置與命中數）。
lit="$OS_TMP/literals.tsv"
( umask 077; printf 'admin_token\t%s\nmetrics_token\t%s\n' "$OS_ADMIN_TOKEN" "$OS_METRICS_TOKEN" >"$lit" )
"$OS_TMP/osctl" scan -dsn "$(os_db_url)" -schema "$OS_SCHEMA" -literals "$lit" -file "$OS_TMP/gateway-1.log" >"$OS_TMP/scan.jsonl"
scan_status=$?
rm -f "$lit"
set -e
grep -v '"event":"sample"' "$out" || true
cat "$OS_TMP/scan.jsonl"
os_summarize "$out"
os_summarize "$OS_TMP/scan.jsonl"
(( status != 0 )) || status=$scan_status
exit "$status"
