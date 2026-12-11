#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf '%s\n' 'Usage: integration/rudy.sh [RUDY-01|RUDY-02|RUDY-03|CA-6|all]'
}

if (( $# > 1 )); then
  usage >&2
  exit 2
fi
case "${1-all}" in
  -h|--help) usage; exit 0 ;;
  all) journeys=(RUDY-01 RUDY-02 RUDY-03 CA-6) ;;
  RUDY-01|RUDY-02|RUDY-03|CA-6) journeys=("$1") ;;
  *) usage >&2; exit 2 ;;
esac

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
if [[ -z ${GATEWAY_TEST_DATABASE_URL:-} ]]; then
  printf '%s\n' 'Set GATEWAY_TEST_DATABASE_URL to a dedicated PostgreSQL test database.' >&2
  exit 2
fi

if [[ ${journeys[*]} == CA-6 ]]; then
  go test -race -count=1 -v ./internal/gateway -run '^TestPostgresRudyPlatformAcceptanceCases$'
  exit
fi

export GATEWAY_TEST_RUDY_ADMIN_DIR="$PWD/ui/admin/dist"
if [[ ! -f "$GATEWAY_TEST_RUDY_ADMIN_DIR/index.html" ]]; then
  printf '%s\n' 'Build the admin UI in ui/admin/dist before running Rudy acceptance.' >&2
  exit 2
fi

export GATEWAY_TEST_BROWSER_PYTHON="${GATEWAY_TEST_BROWSER_PYTHON:-$PWD/ui/.venv/bin/python}"
if ! "$GATEWAY_TEST_BROWSER_PYTHON" -I -c 'import playwright.sync_api'; then
  printf '%s\n' 'Install Playwright with npm --prefix ui run e2e:install or set GATEWAY_TEST_BROWSER_PYTHON.' >&2
  exit 2
fi
export RUDY_BROWSER_PYTHON="$GATEWAY_TEST_BROWSER_PYTHON"
export GATEWAY_RUDY_SANDBOX_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
if [[ -z ${PLAYWRIGHT_BROWSERS_PATH:-} && -d "$PWD/ui/.venv/browsers" ]]; then
  export PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers"
fi
if [[ -n ${GATEWAY_TEST_BROWSER_EXECUTABLE:-} ]]; then
  export RUDY_CHROMIUM_EXECUTABLE="$GATEWAY_TEST_BROWSER_EXECUTABLE"
fi

for journey in "${journeys[@]}"; do
  case "$journey" in
    RUDY-01) tests='ModelDiagnosis|Browser' ;;
    RUDY-02) tests='Gateway(FirstConnection|QuotaAndReplay|Browser)|Chat(Browser|DraftContexts|DraftBrowser)?' ;;
    RUDY-03) tests='Sandbox(Timeout|Browser|Routing)?' ;;
    CA-6) tests='PlatformAcceptanceCases' ;;
  esac
  printf '[%s] Gateway API and admin UI\n' "$journey"
  go test -race -count=1 -v ./internal/gateway -run "^TestPostgresRudy(${tests})$"
done
