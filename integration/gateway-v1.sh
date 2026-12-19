#!/usr/bin/env bash
# Disposable V1 baseline and process smoke test. Only loopback ports are published.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
pg=
cache=
pid=
cleanup() {
  if [[ -n "$pid" ]]; then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" || true; fi
  if [[ -n "$pg" ]]; then docker stop "$pg" >/dev/null; fi
  if [[ -n "$cache" ]]; then docker stop "$cache" >/dev/null; fi
  rm -f "$work/gateway" "$work/log"
  rmdir "$work"
}
trap cleanup EXIT
export POSTGRES_PASSWORD=$(openssl rand -hex 24)
pg=$(docker run --rm -d -e POSTGRES_PASSWORD -p 127.0.0.1::5432 postgres:17-alpine)
cache=$(docker run --rm -d -p 127.0.0.1::6379 redis:7-alpine)
for i in {1..60}; do
  if docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 0.5
done
addr=$(docker port "$pg" 5432/tcp)
export GATEWAY_TEST_DATABASE_URL="postgres://postgres:$POSTGRES_PASSWORD@$addr/postgres?sslmode=disable"
export GATEWAY_REDIS_ADDRS=$(docker port "$cache" 6379/tcp)
docker exec "$pg" createdb -U postgres baseline
export FLYWAY_URL="jdbc:postgresql://$addr/baseline?sslmode=disable" FLYWAY_USER=postgres FLYWAY_PASSWORD="$POSTGRES_PASSWORD"
bash scripts/flyway.sh migrate validate
export GATEWAY_TEST_TEMPLATE_DATABASE=baseline
go test -race -count=1 ./internal/... ./cmd/... ./runtime/...
export GATEWAY_DATABASE_URL="postgres://postgres:$POSTGRES_PASSWORD@$addr/baseline?sslmode=disable"
export GATEWAY_ENCRYPTION_KEY=$(openssl rand -base64 32)
export GATEWAY_SIGNING_SEED=$(openssl rand -base64 32)
export GATEWAY_LISTEN=127.0.0.1:0
go build -o "$work/gateway" ./cmd/corgi-gateway
for mode in all data-plane control-plane worker; do
  "$work/gateway" --mode="$mode" >"$work/log" 2>&1 &
  pid=$!
  for i in {1..100}; do
    if grep -q "gateway started" "$work/log"; then break; fi
    if ! kill -0 "$pid"; then cat "$work/log"; exit 1; fi
    sleep 0.1
  done
  grep -q "gateway started" "$work/log"
  sleep 1
  signal=TERM
  if [[ "$mode" == all ]]; then signal=INT; fi
  kill "-$signal" "$pid"
  wait "$pid" || { cat "$work/log"; exit 1; }
  pid=
  echo "$mode passed SIG$signal"
done
