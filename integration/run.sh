#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

usage() {
  printf '%s\n' 'Usage: integration/run.sh [A2|A4|workbench|manager-pools|governance|all]' >&2
}

if (( $# > 1 )); then
  usage
  exit 2
fi
scenario=${1:-all}
case "$scenario" in
  A2|A4) pattern="^Test${scenario}$" ;;
  workbench) pattern='^TestWorkbench(Availability)?$' ;;
  manager-pools) pattern='^TestManagerPools$' ;;
  governance) pattern='^TestGA' ;;
  all) pattern='.' ;;
  *) usage; exit 2 ;;
esac

if [[ -z ${GATEWAY_TEST_DATABASE_URL:-} ]]; then
  printf '%s\n' 'Set GATEWAY_TEST_DATABASE_URL to the dedicated PostgreSQL test instance.' >&2
  exit 2
fi

case "$scenario" in
  all|A2|A4)
    binaries="$(mktemp -d)"
    trap 'rm -rf -- "$binaries"' EXIT
    go build -o "$binaries/" ./cmd/node ./cmd/worker-mcp
    export CORGI_INTEGRATION_NODE="$binaries/node"
    export CORGI_INTEGRATION_WORKER_MCP="$binaries/worker-mcp"
    ;;
esac

# The Go fixture runs scripts/flyway.sh migrate before it opens Gateway.
go test -count=1 -p 1 -v ./integration -run "$pattern"
