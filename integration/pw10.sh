#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf '%s\n' 'Usage: integration/pw10.sh [offline|gateway|upgrade|governance-rollback]' >&2
  exit 2
}

run_upgrade() (
  legacy=$(git rev-parse --verify "$1^{commit}")
  acceptance_flag=$2
  acceptance_test=$3
  candidate=$(git rev-parse HEAD)
  dirty=false
  if [[ -n $(git status --porcelain -- go.mod go.sum gateway.go cmd/gateway cmd/workbench-backfill internal runtime) ]]; then
    dirty=true
  fi
  printf '[PW10 upgrade] legacy=%s candidate=%s gateway_sources_dirty=%s\n' "$legacy" "$candidate" "$dirty"

  docker_platform=$(docker info --format '{{.OSType}}/{{.Architecture}}')
  case "$docker_platform" in
    linux/aarch64|linux/arm64) arch=arm64 ;;
    linux/x86_64|linux/amd64) arch=amd64 ;;
    *) printf '%s\n' '[PW10 upgrade] A Linux amd64 or arm64 Docker engine is required' >&2; exit 2 ;;
  esac

  scratch=$(mktemp -d "${TMPDIR:-/tmp}/corgi-pw10.XXXXXX")
  project="corgi-pw10-$(date +%s)-$$"
  compose=(docker compose --file integration/compose.yml --project-name "$project")
  started=false
  cleanup() {
    status=$?
    trap - EXIT
    if "$started" && ! "${compose[@]}" down --volumes; then
      status=1
    fi
    if ! rm -rf -- "$scratch"; then
      status=1
    fi
    exit "$status"
  }
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  mkdir -- "$scratch/legacy" "$scratch/bin"
  git archive "$legacy" -- go.mod go.sum gateway.go cmd/gateway internal runtime |
    tar -x -C "$scratch/legacy"
  export CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOTOOLCHAIN=local GOWORK=off
  (cd -- "$scratch/legacy" && go build -mod=readonly -o "$scratch/bin/gateway-legacy" ./cmd/gateway)
  go build -mod=readonly -o "$scratch/bin/gateway-candidate" ./cmd/gateway
  if [[ $acceptance_flag == CORGI_PW10_UPGRADE ]]; then
    go build -mod=readonly -o "$scratch/bin/workbench-backfill" ./cmd/workbench-backfill
  fi
  go test -mod=readonly -c -o "$scratch/bin/acceptance" ./integration

  started=true
  "${compose[@]}" up --detach --wait --wait-timeout 60 postgres
  docker run --rm --init --network none --pull never \
    --mount "type=volume,source=${project}_postgres-socket,target=/var/run/postgresql,readonly" \
    --mount "type=bind,source=$scratch/bin,target=/pw10,readonly" \
    --env "$acceptance_flag=1" --entrypoint /pw10/acceptance postgres:16 \
    -test.run "^${acceptance_test}$" -test.v -test.timeout 2m
  printf '[%s] Upgrade and rollback acceptance passed\n' "$acceptance_test"
)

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
  upgrade) run_upgrade 07b09a9 CORGI_PW10_UPGRADE TestPW10UpgradeRollback ;;
  governance-rollback) run_upgrade 4d3c80d CORGI_GOVERNANCE_ROLLBACK TestGA19ConsumerGovernanceRollback ;;
  *) usage ;;
esac
