#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
case "${1:-all}" in
  all) export CORGI_N6_TEST_PATTERN='^Test(A2|A4|PT)' ;;
  A2|A4|PT) export CORGI_N6_TEST_PATTERN="^Test${1}" ;;
  *) echo 'Usage: integration/run.sh [A2|A4|PT|all]' >&2; exit 2 ;;
esac
if (( $# > 1 )); then
  echo 'Usage: integration/run.sh [A2|A4|PT|all]' >&2
  exit 2
fi

docker info --format '{{.ServerVersion}}' >/dev/null
compose=(docker compose --file compose.yml --project-name "corgi-n6-$(date +%s)-$$")
cleanup() {
  local status=$?
  trap - EXIT
  if ! "${compose[@]}" down --volumes --remove-orphans --rmi local; then
    if (( status == 0 )); then status=1; fi
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"${compose[@]}" up --build --abort-on-container-exit --exit-code-from acceptance
