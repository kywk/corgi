#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
unset GOROOT
export GOPROXY=off GO111MODULE=off
work=$(mktemp -d "${TMPDIR:-/tmp}/echo-interop.XXXXXXXX")
export GOCACHE="${GOCACHE:-$work/cache}"
pid=
cleanup() {
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

case "${1:-reference}" in
  reference)
    unset PUBLIC_URL TLS_CERT TLS_KEY
    export PORT=0
    WEB_TOKEN=$(python3 -c 'import secrets; print(secrets.token_hex())')
    SERVICE_TOKEN=$(python3 -c 'import secrets; print(secrets.token_hex())')
    DELEGATED_TOKEN=$(python3 -c 'import secrets; print(secrets.token_hex())')
    export WEB_TOKEN SERVICE_TOKEN DELEGATED_TOKEN
    python3 -B reference.py > "$work/url" &
    pid=$!
    for ((i=0;i<100;i++)); do
      [[ -s "$work/url" ]] && break
      kill -0 "$pid" || exit 1
      sleep .05
    done
    read -r url < "$work/url"
    export HTTP_URL="$url/http" CARD_URL="$url/.well-known/agent-card.json" MCP_URL="$url/mcp"
    ;;
  clients)
    : "${HTTP_URL:?}" "${CARD_URL:?}" "${MCP_URL:?}" "${WEB_TOKEN:?}" "${SERVICE_TOKEN:?}" "${DELEGATED_TOKEN:?}"
    if [[ $WEB_TOKEN == "$SERVICE_TOKEN" || $WEB_TOKEN == "$DELEGATED_TOKEN" || $SERVICE_TOKEN == "$DELEGATED_TOKEN" ]]; then
      echo 'Provide three distinct tokens' >&2
      exit 1
    fi
    ;;
  *) echo "usage: $0 reference|clients" >&2; exit 2 ;;
esac

go version
python3 --version
node --version
shasum -a 256 client/main.go client/echo.py client/echo.mts
printf '%s' '{"text":"hello"}' | shasum -a 256
go run client/main.go
python3 -B client/echo.py
node --experimental-strip-types client/echo.mts
