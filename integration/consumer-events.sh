#!/usr/bin/env bash
set -euo pipefail

case "${1:-GA10}" in
  GA10) export CORGI_CONSUMER_EVENT_TESTS='^TestGA10EventOutlet$' ;;
  all) export CORGI_CONSUMER_EVENT_TESTS='^Test(GA5ConsumerKeyLifecycle|GA7ConsumerKeySuspensionEvents|GA8KeyRequestDelivery|GA9KeyLeakDelivery|GA10EventOutlet|GA11ConsumerKeyHandoverEvent|GA12PeriodicKeyReview|GA13KeyLifecycleSweep|GA14CostLineage|GA15CostAlerts|GA16KeyRateLimitsTwoInstances)$' ;;
  *) printf '%s\n' 'Usage: integration/consumer-events.sh [GA10|all]' >&2; exit 2 ;;
esac
if (( $# > 1 )); then
  printf '%s\n' 'Usage: integration/consumer-events.sh [GA10|all]' >&2
  exit 2
fi

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
compose=(docker compose --file consumer-events.compose.yml --project-name "corgi-governance-$(date +%s)-$$")
cleanup() {
  local status=$?
  trap - EXIT
  "${compose[@]}" down --volumes --remove-orphans --rmi local || status=1
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"${compose[@]}" up --build --abort-on-container-exit --exit-code-from acceptance
