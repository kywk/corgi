#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf '%s\n' 'Usage: integration/pw10.sh [offline|gateway]' >&2
  exit 2
}

if (( $# > 1 )); then
  usage
fi

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

case "${1-offline}" in
  offline)
    printf '%s\n' '[PW10 offline] Scope and backfill expectations'
    python3 -I -B contracts/fixtures/project-workbench/scope/verify.py -v

    printf '%s\n' '[PW10 offline] v1 API samples and workbench dispatch expectations'
    python3 -I -B contracts/fixtures/project-workbench/api/verify.py

    printf '%s\n' '[PW10 offline] RBAC expectations, v1 contracts and host unit tests'
    contract_tests='PW01RBAC(V1|Workbench)Fixture|OpenAPIV1MatchesRoutes|EnterpriseE0AdminRouteMatrix'
    host_tests='PTFixture|A2AInvalidParams|NotesMCPStateless|StdioOneAttemptAndLostResponses'
    GOPROXY=off GONOPROXY=none GOTOOLCHAIN=local go test -mod=readonly \
      ./contracts ./integration ./internal/gateway ./examples/embedded ./cmd/worker-mcp \
      -run "^Test(${contract_tests}|${host_tests})$" -count=1 -v
    printf '%s\n' '[PW10 offline] Fixture and unit checks passed'
    ;;
  gateway)
    if [[ -z "${GATEWAY_TEST_DATABASE_URL:-}" ]]; then
      printf '%s\n' '[PW10 gateway] Set GATEWAY_TEST_DATABASE_URL to a dedicated PostgreSQL test database' >&2
      exit 2
    fi

    printf '%s\n' '[PW10 gateway] A2, A4 and PT with Compose Gateway and PostgreSQL'
    ./integration/run.sh all

    printf '%s\n' '[PW10 gateway] v1 upgrade, embedded hosts, A2A, OIDC, audit and costs with test PostgreSQL'
    identity_tests='Enterprise(EmbeddedScope|LegacyUpgrade|OIDC(Validation|Scope))'
    operations_tests='EA3AuditSearchExportAndExpiry|EA5(GatewayCostLedger|DirectCancellationAndPeriod|ScopedHistoricalCosts)'
    go test -mod=readonly ./internal/gateway \
      -run "^TestPostgres(A2A|ProjectBoundary|${identity_tests}|${operations_tests})$" -count=1 -v
    printf '%s\n' '[PW10 gateway] Existing Gateway regressions passed'
    ;;
  *) usage ;;
esac
