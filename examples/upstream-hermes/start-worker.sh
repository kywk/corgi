#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway 憑證（由 Hermes 直連推理，不經過 Corgi）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Outbound Worker Token（僅交給 corgi-bridge）
export CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
export CORGI_AGENT_TOKEN="${CORGI_AGENT_TOKEN:-corgi_agt_example_placeholder}"

if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-env CORGI_AGENT_TOKEN \
    --agent-card "$SCRIPT_DIR/agent-card.worker.json" \
    --role worker \
    --skills "research,summarization,sql" \
    --model-profile "claude-sonnet-4" \
    --max-slots 3 \
    --name "hermes-worker"
fi

exec hermes run \
  --config "$SCRIPT_DIR/hermes.config.json" \
  --mcp corgi-worker \
  --skill "$SCRIPT_DIR/../../skills/corgi-agent/SKILL.md" \
  --prompt "依照 corgi-agent skill 啟動 Worker 迴圈，呼叫 corgi_wait_task 接取任務並回報進度與成果。"
