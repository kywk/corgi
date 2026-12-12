#!/usr/bin/env bash
set -euo pipefail

case "${1:-}" in
  B1|B2|AT-0[3-9]|AT-1[0-3]) ;;
  *) echo "Usage: $0 B1|B2|AT-03…AT-13" >&2; exit 2 ;;
esac
cd "$(dirname "$0")/../.."
export GOPROXY=off
work=$(mktemp -d "${TMPDIR:-/tmp}/corgi-agent-gateway.XXXXXX")
trap 'rm -rf "$work"' EXIT
export GOCACHE="${GOCACHE:-$work/cache}"

# Go exits successfully when a filter matches nothing or a database test skips.
require_tests() {
  local package=$1 filter=$2 name
  shift 2
  go test -mod=readonly -count=1 -timeout=3m -run "$filter" -v "$package" | tee "$work/tests"
  if grep -Fq -- '--- SKIP:' "$work/tests"; then
    echo "Required test skipped in $package" >&2
    return 1
  fi
  for name in "$@"; do
    if ! grep -Fq -- "--- PASS: $name (" "$work/tests"; then
      echo "Missing required test: $name" >&2
      return 1
    fi
  done
}

printf '%s commit=%s target=%s\n' "$(date -u +%FT%TZ)" "$(git rev-parse --short HEAD)" "$1"
go version
if [[ $1 != AT-03 ]]; then
  : "${GATEWAY_TEST_DATABASE_URL:?Set an isolated PostgreSQL test URL with CREATEDB}"
fi
if [[ $1 == AT-03 || $1 == B1 ]]; then
  go list -mod=readonly -m github.com/a2aproject/a2a-go/v2 github.com/modelcontextprotocol/go-sdk
  go build -mod=readonly -o "$work/" ./cmd/gateway ./examples/embedded
  require_tests ./internal/protocol '^(TestA2A|TestMCP)$' TestA2A/HTTP+JSON TestA2A/JSONRPC TestMCP
  echo 'PASS AT-03'
fi
if [[ $1 == AT-04 || $1 == B1 ]]; then
  require_tests ./internal/testdb '^TestAgentGatewaySchema$' TestAgentGatewaySchema
  require_tests ./internal/gateway '^TestOpenChecksFlywayVersion$' TestOpenChecksFlywayVersion
  echo 'PASS AT-04'
fi
if [[ $1 == AT-05 || $1 == B1 ]]; then
  require_tests ./internal/identity '^TestVerify$' TestVerify
  require_tests ./internal/gateway '^Test(AT05ConsumerGrant|PostgresAT05ConsumerIdentity)$' TestAT05ConsumerGrant TestPostgresAT05ConsumerIdentity
  echo 'PASS AT-05'
fi
if [[ $1 == AT-06 || $1 == B1 ]]; then
  require_tests ./internal/registry '^Test(Discover|InterfacePolicy)$' TestDiscover TestInterfacePolicy
  require_tests ./internal/gateway '^Test(RemoteDestinationBinding|PostgresRemoteAgentAT06)$' TestRemoteDestinationBinding TestPostgresRemoteAgentAT06
  echo 'PASS AT-06'
fi
if [[ $1 == AT-07 || $1 == B1 ]]; then
  require_tests ./internal/gateway '^Test(PublicationAliasCompatibility|PostgresPublicationAliases)$' TestPublicationAliasCompatibility TestPostgresPublicationAliases
  echo 'PASS AT-07'
fi
if [[ $1 == AT-08 || $1 == AT-09 || $1 == B2 ]]; then
  require_tests ./internal/testdb '^TestAgentTasksSchema$' TestAgentTasksSchema
  require_tests ./internal/gateway '^TestPostgresInvocation$' TestPostgresInvocation
  echo 'PASS AT-08/09 transaction checks'
fi
if [[ $1 == AT-10 || $1 == B2 ]]; then
  require_tests ./internal/event '^TestAT10$' TestAT10
  echo 'PASS AT-10'
fi
if [[ $1 == AT-11 || $1 == AT-12 || $1 == B2 ]]; then
  require_tests ./internal/artifact '^TestAT1[12]' TestAT11ValidationAndStorage TestAT12RetentionAndLinks TestAT11AT12Postgres/local TestAT11AT12Postgres/s3
  echo 'PASS AT-11/12 storage checks'
fi
if [[ $1 == AT-13 || $1 == B2 ]]; then
  require_tests ./internal/gateway '^TestRemoteDispatch' TestRemoteDispatchProof TestRemoteDispatchPostgres
  echo 'PASS AT-13 remote dispatch checks'
fi
