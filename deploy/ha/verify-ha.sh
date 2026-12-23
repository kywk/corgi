#!/usr/bin/env bash
# 一次性 HA 驗收。所有資料、憑證及服務都屬於此次 Compose project。
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd -P)
fail() { echo "$*" >&2; exit 1; }

context=$(docker context show)
docker_cmd=(docker --context "$context")
endpoint=$("${docker_cmd[@]}" context inspect "$context" --format '{{.Endpoints.docker.Host}}')
[[ $endpoint == unix://* ]] || fail 'HA verification requires a local Docker socket'
project="corgi-ha-verify-$(openssl rand -hex 8)"
image="$project-gateway:local"
compose=("${docker_cmd[@]}" compose --env-file /dev/null -f "$here/docker-compose.yml" -p "$project")
label="label=com.docker.compose.project=$project"

# 優先使用範例連接埠，若已被占用則改由 OS 分配獨立的回環連接埠。
ports=$(python3 - <<'PY'
import socket
from contextlib import ExitStack

with ExitStack() as stack:
    ports = []
    for preferred in (18080, 15432, 16379, 19000):
        sock = stack.enter_context(socket.socket())
        try:
            sock.bind(("127.0.0.1", preferred))
        except OSError:
            sock.bind(("127.0.0.1", 0))
        ports.append(str(sock.getsockname()[1]))
    print(" ".join(ports))
PY
)
read -r HA_HTTP_PORT HA_POSTGRES_PORT HA_REDIS_PORT HA_MINIO_PORT <<< "$ports"
export HA_HTTP_PORT HA_POSTGRES_PORT HA_REDIS_PORT HA_MINIO_PORT
HA_POSTGRES_PASSWORD=$(openssl rand -hex 24)
HA_REDIS_PASSWORD=$(openssl rand -hex 24)
HA_MINIO_ACCESS_KEY=$(openssl rand -hex 12)
HA_MINIO_SECRET_KEY=$(openssl rand -hex 24)
HA_ENCRYPTION_KEY=$(openssl rand -base64 32)
HA_SIGNING_SEED=$(openssl rand -base64 32)
export HA_POSTGRES_PASSWORD HA_REDIS_PASSWORD HA_MINIO_ACCESS_KEY HA_MINIO_SECRET_KEY
export HA_ENCRYPTION_KEY HA_SIGNING_SEED
base="http://127.0.0.1:$HA_HTTP_PORT"
jwks=/v1/.well-known/jwks.json

project_empty() {
  local remaining
  remaining=$("${docker_cmd[@]}" ps -aq --filter "$label") || return 1
  [[ -z $remaining ]] || return 1
  remaining=$("${docker_cmd[@]}" volume ls -q --filter "$label") || return 1
  [[ -z $remaining ]] || return 1
  remaining=$("${docker_cmd[@]}" network ls -q --filter "$label") || return 1
  [[ -z $remaining ]]
}
project_empty || fail 'Verification project already exists or Docker is inaccessible'
if "${docker_cmd[@]}" image inspect "$image" >/dev/null 2>&1; then
  fail 'Verification image already exists'
fi

root=${GATEWAY_TEST_ROOT:-"$HOME/workspace/tests/corgi/ha"}
mkdir -p "$root"
work=$(mktemp -d "$(cd "$root" && pwd -P)/ha.XXXXXXXX")
# Service users differ from the host user, so the data directories are open inside a private parent.
mkdir -p -m 0777 "$work"/docker/{postgres,redis,minio,minio-certs,minio-ca}
chmod 0777 "$work"/docker/*
export HA_POSTGRES_DATA=$work/docker/postgres HA_REDIS_DATA=$work/docker/redis HA_MINIO_DATA=$work/docker/minio
export HA_MINIO_CERTS=$work/docker/minio-certs HA_MINIO_CA=$work/docker/minio-ca
cleanup() {
  local result=$?
  trap - EXIT INT TERM
  if (( result != 0 )); then
    "${compose[@]}" ps -a >&2 || true
    "${compose[@]}" logs --no-color --tail 40 >&2 || true
  fi
  "${compose[@]}" down -v --remove-orphans || result=1
  if "${docker_cmd[@]}" image inspect "$image" >/dev/null 2>&1; then
    "${docker_cmd[@]}" image rm "$image" || result=1
  fi
  if ! project_empty; then
    echo 'Compose project cleanup incomplete' >&2
    result=1
  fi
  rm -rf -- "$work"
  if (( result == 0 )); then
    echo 'PASS: HA verification and Compose down -v (no remaining containers, networks or volumes)'
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

echo "HA verification project: $project (LB: $base)"
"${compose[@]}" build gateway-1
"${compose[@]}" up -d --wait --wait-timeout 120 postgres redis
[[ $("${docker_cmd[@]}" network inspect "${project}_default" --format '{{.Internal}}') == true ]] \
  || fail 'HA network is not isolated'

query() { "${compose[@]}" exec -T postgres psql -XAtq -v ON_ERROR_STOP=1 -U "${HA_DB_USER:-corgi}" -d "${HA_DB_NAME:-corgi}" -c "$1"; }
empty=$(query "SELECT NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema')")
[[ $empty == t ]] || fail 'Expected an empty PostgreSQL database'

"${compose[@]}" up -d --wait --wait-timeout 180
"${compose[@]}" logs --no-color flyway
version=$(query "SELECT version FROM public.flyway_schema_history WHERE success AND version IS NOT NULL ORDER BY installed_rank DESC LIMIT 1")
expected=$(ls "$here/../../db/migrations" | sed -nE 's/^V([0-9]+)__.*/\1/p' | sort -n | tail -1)
[[ $version == "$expected" ]] || fail "Expected Flyway V$expected, found V$version"
"${compose[@]}" run --rm --no-deps flyway validate -ignoreMigrationPatterns=
"${compose[@]}" exec -T minio mc stat "local/${HA_S3_BUCKET:-corgi-artifacts}"
echo 'PASS: Flyway empty DB migrate/validate and existing DB validate'
"${compose[@]}" exec -T minio cat /certs/public.crt > "$work/minio.crt"
curl -q --noproxy '*' -fsS --max-time 10 --cacert "$work/minio.crt" \
  "https://127.0.0.1:$HA_MINIO_PORT/minio/health/ready"
echo 'PASS: private MinIO bucket and local HTTPS ingress'

# shellcheck disable=SC2016
"${compose[@]}" exec -T gateway-1 sh -ec '
  for name in corgi-gateway corgi corgi-bridge; do
    command -v "$name" >/dev/null
  done
  test -s "$GATEWAY_ADMIN_DIR/index.html"
'
"${compose[@]}" exec -T gateway-1 corgi-gateway --help 2>&1 | grep -F 'all|control-plane|data-plane|worker'
curl -q --noproxy '*' -fsS --max-time 10 "$base/admin/" -o "$work/admin.html"
grep -Eiq '<html([ >])' "$work/admin.html" || fail 'Expected bundled admin UI'
echo 'PASS: shared image binaries, Gateway mode flag and admin UI'

for service in gateway-1 gateway-2; do
  "${compose[@]}" exec -T "$service" curl -fsS --max-time 5 "http://127.0.0.1:8080$jwks" > "$work/$service.json"
done
cmp -s "$work/gateway-1.json" "$work/gateway-2.json" || fail 'Gateway signing keys differ'
python3 - "$work/gateway-1.json" <<'PY'
import base64
import json
import sys

with open(sys.argv[1]) as f:
    keys = json.load(f)["keys"]
key, = keys
if (key["kty"], key["crv"], key["alg"], key["use"], key["kid"]) != ("OKP", "Ed25519", "EdDSA", "sig", "gateway"):
    raise SystemExit("Unexpected JWKS")
if len(base64.urlsafe_b64decode(key["x"] + "=")) != 32:
    raise SystemExit("Invalid Ed25519 public key")
PY

upstream() {
  local id
  id=$("${compose[@]}" ps -q "$1")
  "${docker_cmd[@]}" inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}:8080' "$id"
}
first=$(upstream gateway-1)
second=$(upstream gateway-2)
[[ $first != "$second" && $first != :8080 && $second != :8080 ]] || fail 'Expected two distinct Gateway addresses'

probe() {
  local status
  status=$(curl -q --noproxy '*' -fsS --connect-timeout 3 --max-time 10 \
    -D "$work/headers" -o "$work/body" -w '%{http_code}' "$base$1") || return 1
  [[ $status == 200 ]] || return 1
  if [[ $1 == "$jwks" ]]; then
    cmp -s "$work/body" "$work/gateway-1.json" || return 1
  else
    grep -q '"status":"ok"' "$work/body" || return 1
  fi
  awk 'tolower($1) == "x-corgi-upstream:" { sub(/^[^:]+:[[:space:]]*/, ""); sub(/\r$/, ""); print }' "$work/headers"
}

# 兩條路徑都需命中雙實例。
for path in /readyz "$jwks"; do
  seen_first=0
  seen_second=0
  for attempt in {1..8}; do
    backend=$(probe "$path") || fail "Probe $attempt failed: $path"
    case "$backend" in
      "$first") seen_first=1 ;;
      "$second") seen_second=1 ;;
      *) fail "Unexpected upstream at $path: $backend" ;;
    esac
  done
  (( seen_first && seen_second )) || fail "Load balancing failed: $path"
  echo "PASS: $path served by both Gateway instances"
done

"${compose[@]}" stop gateway-1
for path in /readyz "$jwks"; do
  for attempt in {1..8}; do
    backend=$(probe "$path") || fail "Failover probe $attempt failed: $path"
    # 發生連線重試時，Nginx 會依序列出嘗試過的 upstream。
    [[ ${backend##*, } == "$second" ]] || fail "Failover did not use the surviving Gateway: $backend"
  done
  echo "PASS: $path served by gateway-2 after stopping gateway-1"
done
