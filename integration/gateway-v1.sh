#!/usr/bin/env bash
# Disposable V1 baseline and process smoke test. Only loopback ports are published.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
socket=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
[[ ${DOCKER_HOST:-$socket} == unix://* ]] || { echo 'local Docker socket required' >&2; exit 1; }
root=${GATEWAY_TEST_ROOT:-"$HOME/workspace/tests/corgi/gateway-v1"}
mkdir -p "$root"
root=$(cd "$root" && pwd -P)
work=$(mktemp -d "$root/gateway-v1.XXXXXXXX")
mkdir -p "$work/docker/postgres" "$work/docker/redis"
export TMPDIR="$work"
unset GATEWAY_TEST_REDIS_ADDR
pg=
cache=
pid=
cleanup() {
  if [[ -n "$pid" ]]; then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" || true; fi
  if [[ -n "$pg" ]]; then docker stop "$pg" >/dev/null; fi
  if [[ -n "$cache" ]]; then docker stop "$cache" >/dev/null; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
export POSTGRES_PASSWORD=$(openssl rand -hex 24)
pg=$(docker run --rm -d -e POSTGRES_PASSWORD -p 127.0.0.1::5432 \
  --mount "type=bind,source=$work/docker/postgres,target=/var/lib/postgresql/data" "${POSTGRES_IMAGE:-postgres:17-alpine}")
cache=$(docker run --rm -d -p 127.0.0.1::6379 \
  --mount "type=bind,source=$work/docker/redis,target=/data" "${REDIS_IMAGE:-redis:7-alpine}")
check_mount() {
  local actual
  actual=$(docker inspect --format '{{range .Mounts}}{{println .Type .Source .Destination}}{{end}}' "$1")
  [[ "$actual" == "bind $work/docker/$2 $3" ]] || { echo 'unexpected Docker mount' >&2; exit 1; }
}
check_mount "$pg" postgres /var/lib/postgresql/data
check_mount "$cache" redis /data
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
export CORGI_TEST_BRIDGE_BINARY="$work/corgi-bridge"
go build -o "$CORGI_TEST_BRIDGE_BINARY" ./cmd/corgi-bridge
# The process-loss case needs shared Redis. Other packages keep independent fixtures.
GATEWAY_TEST_REDIS_ADDR="$GATEWAY_REDIS_ADDRS" go test -race -count=1 -timeout 2m -v \
  -run '^(TestGatewaySeam2And3E2E|TestAdmissionDependencyOutage)$' ./cmd/corgi-gateway ./internal/dataplane/a2a/store
go test -race -count=1 -skip '^(TestGatewaySeam2And3E2E|TestAdmissionDependencyOutage)$' ./contracts/... ./internal/... ./cmd/...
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
