#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 || ( $1 != B1 && $1 != AT-03 ) ]]; then
  echo "Usage: $0 B1|AT-03" >&2
  exit 2
fi
cd "$(dirname "$0")/../.."
export GOPROXY=off
work=$(mktemp -d "${TMPDIR:-/tmp}/corgi-at03.XXXXXX")
trap 'rm -rf "$work"' EXIT
export GOCACHE="${GOCACHE:-$work/cache}"

printf 'AT-03 %s commit=%s target=%s\n' "$(date -u +%FT%TZ)" "$(git rev-parse --short HEAD)" "$1"
go version
go list -mod=readonly -m github.com/a2aproject/a2a-go/v2 github.com/modelcontextprotocol/go-sdk
go build -mod=readonly -o "$work/" ./cmd/gateway ./examples/embedded
echo 'PASS ./cmd/gateway ./examples/embedded'
echo 'A2A 1.0 / MCP 2026-07-28'
go test -mod=readonly -count=1 -timeout=30s -v ./internal/protocol | tee "$work/tests"
for name in TestA2A/HTTP+JSON TestA2A/JSONRPC TestMCP; do
  if ! grep -Fq -- "--- PASS: $name (" "$work/tests"; then
    echo "Missing required test: $name" >&2
    exit 1
  fi
done
echo 'PASS AT-03'

if [[ $1 == B1 ]]; then
  echo 'B1 incomplete: AT-04, AT-05, AT-06, AT-07 are not wired yet' >&2
  exit 1
fi
