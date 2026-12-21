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
    --max-slots 1 \
    --name "opencode-manager"
fi

unset CORGI_AGENT_TOKEN
export OPENCODE_CONFIG_CONTENT='{"mcp": {"corgi-worker": {"enabled": false}, "corgi-manager": {"enabled": true}}}'
exec opencode run "依照 corgi-agent Skill 擔任 manager，只領取一次任務，完成、要求補件或取消後立即結束。"
