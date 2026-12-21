#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway（Freehand 直接連線，不經 Corgi 代理）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Outbound Worker Token
export CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
export CORGI_AGENT_TOKEN="${CORGI_AGENT_TOKEN:-corgi_agt_example_placeholder}"

if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-env CORGI_AGENT_TOKEN \
    --agent-card "$SCRIPT_DIR/agent-card.worker.json" \
    --role worker \
    --skills "workflow,automation,data-prep" \
    --model-profile "claude-sonnet-4" \
    --max-slots 2 \
    --name "freehand-worker"
fi

exec freehand --mcp-config "$SCRIPT_DIR/freehand.mcp.json" \
  --mcp-server corgi-worker \
  --skill "$SCRIPT_DIR/../../skills/corgi-agent/SKILL.md" \
  --task "依照 corgi-agent skill 執行 Worker 迴圈，以 corgi_wait_task 等待任務並回報進度與結果。"
