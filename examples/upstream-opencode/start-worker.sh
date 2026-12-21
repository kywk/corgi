#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 1. 企業 LLM Gateway 憑證（由 OpenCode 直連推理，不經過 Corgi）
export LLM_GATEWAY_BASE_URL="${LLM_GATEWAY_BASE_URL:-https://llm-gateway.example.com/v1}"
export LLM_GATEWAY_API_KEY="${LLM_GATEWAY_API_KEY:-llm_key_example_placeholder}"

# 2. Corgi Agent Token（僅供 corgi-bridge 使用；不可在 Prompt 中要求讀取）
export CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
export CORGI_AGENT_TOKEN="${CORGI_AGENT_TOKEN:-corgi_agt_example_placeholder}"

# 預先單獨驗證 bridge 參數；實際執行時由 OpenCode 依 opencode.json 啟動 MCP 子行程
if [[ "${DRY_RUN:-0}" == "1" ]]; then
  exec corgi-bridge mcp \
    --gateway-url "$CORGI_GATEWAY_URL" \
    --token-env CORGI_AGENT_TOKEN \
    --agent-card "$SCRIPT_DIR/agent-card.worker.json" \
    --role worker \
    --skills "code-review,refactor,go" \
    --model-profile "claude-sonnet-4" \
    --max-slots 2 \
    --name "opencode-worker"
fi

exec opencode run "請依照 corgi-agent skill 持續執行 Worker 迴圈：呼叫 corgi_wait_task 接取任務並回報進度與結果。"
