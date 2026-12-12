#!/usr/bin/env bash
set -euo pipefail

case "${1:-}" in
  B[1-6]|AT-0[3-9]|AT-1[0-7]|AT-19|AT-2[01]|AT-28|clients) ;;
  *) echo "Usage: $0 B1…B6|AT-03…AT-17|AT-19…AT-21|AT-28|clients" >&2; exit 2 ;;
esac
cd "$(dirname "$0")/../.."
unset GOROOT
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
case "$1" in

  clients) integration/agent-gateway/interop/run.sh clients; exit ;;
  AT-03|AT-16|AT-21) ;;
  *)
    : "${GATEWAY_TEST_DATABASE_URL:?Set an isolated PostgreSQL test URL with CREATEDB}"
    ;;
esac
if [[ $1 == AT-03 || $1 == B1 ]]; then
  go list -mod=readonly -m github.com/a2aproject/a2a-go/v2 github.com/modelcontextprotocol/go-sdk
  go build -mod=readonly -o "$work/" ./cmd/gateway ./examples/embedded
  require_tests ./internal/protocol '^(TestA2A|TestMCP)$' TestA2A/HTTP+JSON TestA2A/JSONRPC TestMCP
  echo 'Checks completed for AT-03'
fi
if [[ $1 == AT-04 || $1 == B1 ]]; then
  require_tests ./internal/testdb '^TestAgentGatewaySchema$' TestAgentGatewaySchema
  require_tests ./internal/gateway '^TestOpenChecksFlywayVersion$' TestOpenChecksFlywayVersion
  echo 'Checks completed for AT-04'
fi
if [[ $1 == AT-05 || $1 == B1 ]]; then
  require_tests ./internal/identity '^TestVerify$' TestVerify
  require_tests ./internal/gateway '^Test(AT05ConsumerGrant|PostgresAT05ConsumerIdentity)$' TestAT05ConsumerGrant TestPostgresAT05ConsumerIdentity
  echo 'Checks completed for AT-05'
fi
if [[ $1 == AT-06 || $1 == B1 ]]; then
  require_tests ./internal/registry '^Test(Discover|InterfacePolicy)$' TestDiscover TestInterfacePolicy
  require_tests ./internal/gateway '^Test(RemoteDestinationBinding|PostgresRemoteAgentAT06)$' TestRemoteDestinationBinding TestPostgresRemoteAgentAT06
  echo 'Checks completed for AT-06'
fi
if [[ $1 == AT-07 || $1 == B1 ]]; then
  require_tests ./internal/gateway '^Test(PublicationAliasCompatibility|PostgresPublicationAliases)$' TestPublicationAliasCompatibility TestPostgresPublicationAliases
  echo 'Checks completed for AT-07'
fi
if [[ $1 == AT-08 || $1 == AT-09 || $1 == B2 ]]; then
  require_tests ./internal/testdb '^TestAgentTasksSchema$' TestAgentTasksSchema
  require_tests ./internal/gateway '^TestPostgresInvocation$' TestPostgresInvocation
  echo 'Checks completed for AT-08/09 transactions'
fi
if [[ $1 == AT-10 || $1 == B2 ]]; then
  require_tests ./internal/event '^TestAT10$' TestAT10
  echo 'Checks completed for AT-10'
fi
if [[ $1 == AT-11 || $1 == AT-12 || $1 == B2 ]]; then
  require_tests ./internal/artifact '^TestAT1[12]' TestAT11ValidationAndStorage TestAT12RetentionAndLinks TestAT11AT12Postgres/local TestAT11AT12Postgres/s3
  echo 'Checks completed for AT-11/12 storage'
fi
if [[ $1 == AT-13 || $1 == B2 ]]; then
  require_tests ./internal/gateway '^TestRemoteDispatch' TestRemoteDispatchProof TestRemoteDispatchPostgres
  echo 'Checks completed for AT-13 remote dispatch'
fi
if [[ $1 == AT-14 || $1 == B3 ]]; then
  require_tests ./internal/protocol/a2a '^Test(WaitAndLookup|Streams|PushAcrossBindings|ListAndCancel|StopWatching)$' \
    TestWaitAndLookup TestStreams TestPushAcrossBindings TestListAndCancel TestStopWatching
  require_tests ./internal/gateway '^Test(PostgresPush|PushWire)$' TestPostgresPush TestPushWire
fi
if [[ $1 == AT-15 || $1 == B3 ]]; then
  require_tests ./internal/gateway '^TestPostgresRemoteInteropAT15$' TestPostgresRemoteInteropAT15
  require_tests ./internal/gateway '^TestA2ATransport' TestA2ATransportLostReceipt TestA2ATransportContinuation \
    TestA2ATransportOutput TestA2ATransportUnrelatedRejection
fi
if [[ $1 == AT-16 || $1 == B3 ]]; then
  require_tests ./internal/protocol/mcp '^TestAT16' TestAT16Tools TestAT16Tasks
fi
if [[ $1 == AT-17 || $1 == B3 ]]; then
  require_tests ./internal/connector/mcp '^TestAT17ManagedTool$' TestAT17ManagedTool
  require_tests ./internal/gateway '^TestPostgresAT17MCPBinding$' TestPostgresAT17MCPBinding
fi
if [[ $1 == AT-19 || $1 == B4 ]]; then
  require_tests ./internal/connector/session '^TestConnectorProtocols$' TestConnectorProtocols
  require_tests ./internal/gateway '^TestPostgresConnectorAT19$' TestPostgresConnectorAT19
fi
if [[ $1 == AT-20 || $1 == B4 ]]; then
  require_tests ./internal/governance '^TestFixedMicros$' TestFixedMicros
  require_tests ./internal/gateway '^TestRemoteCostAT20Postgres$' TestRemoteCostAT20Postgres
fi
if [[ $1 == AT-21 || $1 == B4 ]]; then
  require_tests ./internal/telemetry '^TestOTLPIsolationAndRecovery$' TestOTLPIsolationAndRecovery
  require_tests ./internal/gateway '^TestMeasuredProtocolRoutes$' TestMeasuredProtocolRoutes
fi
if [[ $1 == B5 ]]; then
  require_tests ./internal/gateway '^Test(PW09PublicationReadProjection|PostgresPW09TaskListExecutionSummary)$' \
    TestPW09PublicationReadProjection TestPostgresPW09TaskListExecutionSummary
fi
if [[ $1 == AT-28 || $1 == B5 ]]; then
  require_tests ./examples/customer-assistant '^TestLostResponseAndDelivery$' TestLostResponseAndDelivery
  require_tests ./integration '^TestCustomerAssistantAT28$' TestCustomerAssistantAT28/service TestCustomerAssistantAT28/delegated
fi
if [[ $1 == B6 ]]; then
  integration/agent-gateway/interop/run.sh reference
  export CORGI_TEST_INTEROP=1
  require_tests ./internal/gateway '^TestPostgresAgentGatewayInterop$' TestPostgresAgentGatewayInterop
  require_tests ./integration '^TestWorkbench$' TestWorkbench
fi
echo "Completed selected checks for $1 only. See integration/agent-gateway/README.md for coverage."
