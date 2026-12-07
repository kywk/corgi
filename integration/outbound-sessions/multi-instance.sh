#!/usr/bin/env bash
# 多實例：兩個 Gateway 程序共用同一個隔離 PostgreSQL，送件打實例 A、session 掛實例 B，
# 量測跨實例通知延遲，以及終止 LISTEN 連線後的退化延遲。
# 端點尚未實作時回報 skipped（退出碼 0）。
set -euo pipefail
usage() { echo 'Usage: integration/outbound-sessions/multi-instance.sh [-n SAMPLES] [-d DEGRADED_SAMPLES]'; }
samples=20 degraded=5
while getopts 'n:d:h' opt; do
  case $opt in n) samples=$OPTARG ;; d) degraded=$OPTARG ;; h) usage; exit 0 ;; *) usage >&2; exit 2 ;; esac
done
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
os_init multi
os_db_prepare
os_start_gateway 1
os_start_gateway 2
out="$OS_TMP/multi.jsonl"
set +e
"$OS_TMP/osctl" notify -gateway-a "$OS_GW_URL_1" -gateway-b "$OS_GW_URL_2" -metrics-b "$OS_GW_METRICS_2" \
  -dsn "$(os_db_url)" -samples "$samples" -degraded-samples "$degraded" >"$out"
status=$?
set -e
cat "$out"
os_summarize "$out"
exit "$status"
