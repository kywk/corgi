#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway 憑證（由 OpenCode 直連推理，不經過 Corgi）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Manager Token 建議以檔案隔離（0600 權限）
CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
CORGI_TOKEN_FILE="${CORGI_TOKEN_FILE:-/etc/corgi/manager-token}"

if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-file "$CORGI_TOKEN_FILE" \
    --agent-card "$SCRIPT_DIR/agent-card.manager.json" \
    --role manager \
    --skills "orchestration,planning,review" \
    --model-profile "claude-sonnet-4" \
    --max-slots 4 \
    --name "opencode-manager"
fi

echo "請確認 opencode.json 已啟用 corgi-manager 並停用 corgi-worker。" >&2
exec opencode run "請依照 corgi-agent skill 擔任 AI Manager：呼叫 corgi_wait_task 接單，並用 corgi_list_workers 與 corgi_delegate_task 協調專案工班。"
