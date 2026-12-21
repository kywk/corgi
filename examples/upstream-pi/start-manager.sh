#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway（Pi 直接連線推理，不經過 Corgi）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Manager Token 建議改以 --token-file 掛載唯讀檔案
CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
CORGI_TOKEN_FILE="${CORGI_TOKEN_FILE:-/etc/corgi/pi-manager-token}"

if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-file "$CORGI_TOKEN_FILE" \
    --agent-card "$SCRIPT_DIR/agent-card.manager.json" \
    --role manager \
    --skills "triage,delegation,synthesis" \
    --model-profile "claude-sonnet-4" \
    --max-slots 1 \
    --name "pi-manager"
fi

unset CORGI_AGENT_TOKEN
exec pi --config "$SCRIPT_DIR/pi-agent.manager.toml" \
  --mcp-server corgi-manager \
  --skill "$SCRIPT_DIR/../../skills/corgi-agent/SKILL.md" \
  "依照 corgi-agent Skill 擔任 manager，只領取一次任務，完成、要求補件或取消後立即結束。"
