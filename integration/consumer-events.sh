#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
if (( $# > 1 )); then
  printf '%s\n' 'Usage: integration/consumer-events.sh [GA10|all]' >&2
  exit 2
fi
case "${1:-GA10}" in
  GA10)
    : "${GATEWAY_TEST_DATABASE_URL:?Set GATEWAY_TEST_DATABASE_URL to the dedicated PostgreSQL test instance}"
    exec go test -count=1 -p 1 -v ./integration -run '^TestGA10EventOutlet$'
    ;;
  all) exec ./integration/run.sh governance ;;
  *) printf '%s\n' 'Usage: integration/consumer-events.sh [GA10|all]' >&2; exit 2 ;;
esac
