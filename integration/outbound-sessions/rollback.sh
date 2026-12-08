#!/usr/bin/env bash
# SA12 退回演練與 SA13 外洩掃描：
#   新版 Gateway → 前一版 Gateway（預設 8c171bb，建置到暫存目錄）→ 新版 Gateway，同一隔離資料庫與位址。
#   客戶端：新版 cmd/node 與 worker-mcp。確認舊版回 404 後自動退回舊協定並完成一件任務；切回新版後恢復 session。
#   結束前掃描隔離資料庫、Gateway／客戶端日誌與 HTTP 回應中沒有 token 與合成提示詞；credential_type "mtls" 回 400。
#   退出碼：0 全部 pass（或資料庫不可用而 skipped）；1 有 fail；2 參數或安全檢查不符。
set -euo pipefail
usage() { echo 'Usage: integration/outbound-sessions/rollback.sh [-r 前一版 git ref（預設 8c171bb）]'; }
ref=8c171bb
while getopts 'r:h' opt; do
  case $opt in r) ref=$OPTARG ;; h) usage; exit 0 ;; *) usage >&2; exit 2 ;; esac
done
export OS_BASE_PORT=${OS_BASE_PORT:-18560}
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
os_init rollback
os_db_prepare
git -C "$OS_ROOT" rev-parse --verify -q "$ref^{commit}" >/dev/null || { os_log "找不到 git ref：$ref"; exit 2; }
old_src="$OS_TMP/old-src"
mkdir -p "$old_src"
git -C "$OS_ROOT" archive "$ref" | tar -x -C "$old_src"
( cd "$old_src" && go build -o "$OS_TMP/gateway-old" ./cmd/gateway ) || { os_log "建置前一版 Gateway（$ref）失敗"; exit 1; }
( cd "$OS_ROOT" && go build -o "$OS_TMP/node" ./cmd/node && go build -o "$OS_TMP/worker-mcp" ./cmd/worker-mcp ) || { os_log '建置客戶端失敗'; exit 1; }
os_log "前一版：$ref $(git -C "$OS_ROOT" rev-parse --short "$ref")；新版：$(git -C "$OS_ROOT" rev-parse --short HEAD)"
export OS_TMP OS_ADMIN_TOKEN OS_METRICS_TOKEN OS_ENC_KEY OS_SCHEMA
export OS_RB_PORT=$((OS_BASE_PORT + 1))
export OS_NEW_GATEWAY="$OS_GATEWAY_BIN" OS_OLD_GATEWAY="$OS_TMP/gateway-old" OS_NODE_BIN="$OS_TMP/node" OS_WORKER_BIN="$OS_TMP/worker-mcp"
OS_DSN="$(os_db_url)"
export OS_DSN
out="$OS_TMP/rollback.jsonl"
set +e
python3 -I "$OS_DIR/rollback_driver.py" >"$out"
status=$?
set -e
cat "$out"
os_summarize "$out"
exit "$status"
