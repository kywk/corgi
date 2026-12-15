#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
: "${GATEWAY_TEST_DATABASE_URL:?Set the isolated PostgreSQL test URL first}"
export GATEWAY_TEST_BROWSER_PYTHON="${GATEWAY_TEST_BROWSER_PYTHON:-$PWD/ui/.venv/bin/python}"
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
go test ./internal/gateway -run '^TestPostgresAvailabilityBrowser$' -count=1 -v
