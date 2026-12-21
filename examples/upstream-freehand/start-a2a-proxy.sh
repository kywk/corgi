#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 適用情境：Freehand（或任何框架）已在內網本機啟動原生 A2A v1.0 HTTP Server，
# 無須修改框架碼或對外開埠，由 corgi-bridge a2a-proxy 建立反向通道並轉發請求與 SSE。

CORGI_GATEWAY_URL="${CORGI_GATEWAY_URL:-https://gateway.example.com}"
LOCAL_A2A_URL="${LOCAL_A2A_URL:-http://127.0.0.1:8090}"
CORGI_TOKEN_FILE="${CORGI_TOKEN_FILE:-}"

TOKEN_ARGS=(--token-env CORGI_AGENT_TOKEN)
if [[ -n "$CORGI_TOKEN_FILE" ]]; then
  TOKEN_ARGS=(--token-file "$CORGI_TOKEN_FILE")
else
  export CORGI_AGENT_TOKEN="${CORGI_AGENT_TOKEN:-corgi_agt_example_placeholder}"
fi

exec corgi-bridge a2a-proxy \
  --gateway-url "$CORGI_GATEWAY_URL" \
  "${TOKEN_ARGS[@]}" \
  --target-url "$LOCAL_A2A_URL" \
  --agent-card "$SCRIPT_DIR/agent-card.worker.json" \
  --role worker \
  --skills "workflow,automation,data-prep" \
  --model-profile "claude-sonnet-4" \
  --max-slots 2 \
  --name "freehand-a2a-proxy"
