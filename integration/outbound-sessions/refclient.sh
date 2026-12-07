#!/usr/bin/env bash
# 參考客戶端：以 cmd/node 驗證 SA5（同一身分兩個程序，舊者收到 session_superseded 停止；
# 他人 token 開 session 回 404）與既有 /heartbeat 回歸（disable_session 的舊協定）。
set -euo pipefail
usage() { echo 'Usage: integration/outbound-sessions/refclient.sh'; }
while getopts 'h' opt; do
  case $opt in h) usage; exit 0 ;; *) usage >&2; exit 2 ;; esac
done
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
os_init refclient
os_db_prepare
( cd "$OS_ROOT" && go build -o "$OS_TMP/node" ./cmd/node ) || { os_log '建置 cmd/node 失敗'; exit 1; }
os_start_gateway 1
out="$OS_TMP/refclient.jsonl"
set +e
"$OS_TMP/osctl" refclient -gateway "$OS_GW_URL_1" -node-bin "$OS_TMP/node" -dir "$OS_TMP" >"$out"
status=$?
set -e
cat "$out"
os_summarize "$out"
exit "$status"
