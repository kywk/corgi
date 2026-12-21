#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway（Pi 直接連線推理，不經過 Corgi）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Outbound Worker Token（由 corgi-bridge 單獨持有）
export CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
export CORGI_AGENT_TOKEN="${CORGI_AGENT_TOKEN:-corgi_agt_example_placeholder}"

if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-env CORGI_AGENT_TOKEN \
    --agent-card "$SCRIPT_DIR/agent-card.worker.json" \
    --role worker \
    --skills "docs-writing,qa-check" \
    --model-profile "gpt-5-mini" \
    --max-slots 2 \
    --name "pi-worker"
fi

exec pi --config "$SCRIPT_DIR/pi-agent.toml" \
  --mcp-server corgi-worker \
  --skill "$SCRIPT_DIR/../../skills/corgi-agent/SKILL.md" \
  "依照 corgi-agent skill 執行 Worker 迴圈：透過 corgi_wait_task 接單並完成任務。"
