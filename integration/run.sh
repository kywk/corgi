#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

if (( $# )); then
  echo "Usage: bash integration/run.sh" >&2
  exit 2
fi

echo '== OpenAPI 3.1 / A2A 1.0 / MCP =='
go test -race ./contracts/...
echo '== Gateway / runtime =='
go test -race ./internal/... ./cmd/... ./runtime/...
echo '== Go SDK =='
(cd sdks/go && go test -race ./...)
echo '== Java SDK =='
(cd sdks/java && mvn -B test)
echo '== Node.js SDK =='
(cd sdks/node && npm test)
echo '== UI =='
(cd ui && npm ci --no-audit --no-fund && npm run build)
