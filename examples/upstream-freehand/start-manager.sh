#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway（Freehand 直接連線，不經 Corgi 代理）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Manager Token 建議採唯讀檔案隔離
CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
CORGI_TOKEN_FILE="${CORGI_TOKEN_FILE:-/etc/corgi/freehand-manager-token}"

if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-file "$CORGI_TOKEN_FILE" \
    --agent-card "$SCRIPT_DIR/agent-card.manager.json" \
    --role manager \
    --skills "orchestration,automation,review" \
    --model-profile "claude-sonnet-4" \
    --max-slots 1 \
    --name "freehand-manager"
fi

unset CORGI_AGENT_TOKEN
exec freehand --mcp-config "$SCRIPT_DIR/freehand.mcp.manager.json" \
  --mcp-server corgi-manager \
  --skill "$SCRIPT_DIR/../../skills/corgi-agent/SKILL.md" \
  --task "依照 corgi-agent Skill 擔任 manager，只領取一次任務，完成、要求補件或取消後立即結束。"
