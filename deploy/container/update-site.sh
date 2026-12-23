#!/usr/bin/env bash
# Update one Docker Compose site over SSH, keeping its data, secrets and settings.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
fail() { echo "ERROR: $*" >&2; exit 1; }
[[ $# -ge 2 && -s $1 ]] || { echo 'Usage: deploy/container/update-site.sh SITE_ENV check|rehearse|deploy|rollback|status [COMMIT]' >&2; exit 2; }
config=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
command=$2
revision=$(git -C "$root" rev-parse --verify "${3:-HEAD}^{commit}")
cd "$(dirname "$config")"
# shellcheck source=/dev/null
. "$config"
: "${SSH_TARGET:?}" "${SITE_DIR:?}" "${SERVICE:?}" "${CONTAINER:?}" "${IMAGE_REPOSITORY:?}" "${DB_EXEC:?}" "${DB_NAME:?}" "${PUBLIC_URL:?}" "${WORK_DIR:?}"
export SITE_PATCH=${SITE_PATCH:-} BUILD_ARGS=${BUILD_ARGS:-} PLATFORM=${PLATFORM:-linux/amd64} WORK_DIR
DB_SCHEMA=${DB_SCHEMA:-public}
image=$IMAGE_REPOSITORY:${IMAGE_TAG_PREFIX:-}${revision:0:8}
# "1:<checksum>,2:<checksum>" for the migrations of this release, as Flyway records them.
checksum=$(git -C "$root" ls-tree --name-only "$revision" db/migrations/ | sed -nE 's#^(db/migrations/V([0-9]+)__.+\.sql)$#\2 \1#p' | sort -n |
  while read -r version file; do echo "$version:$(git -C "$root" show "$revision:$file" | python3 "$here/schema-checksum.py")"; done | paste -sd, -)
[[ $checksum == 1:* ]] || fail "$revision has no Flyway baseline"
remote() { ssh -q -oBatchMode=yes -oConnectTimeout=10 -oStrictHostKeyChecking=yes "$SSH_TARGET" "$@"; }

# Upload the host script with its settings. Secrets stay on the host.
stage() {
  local dir id=$1 name
  dir=$(mktemp -d "$WORK_DIR/release.XXXXXX")
  for name in SITE_DIR SERVICE CONTAINER IMAGE_REPOSITORY DB_EXEC DB_NAME DB_SCHEMA; do printf '%s=%q\n' "$name" "${!name}"; done > "$dir/release.env"
  printf '%s=%q\n' IMAGE "$image" IMAGE_ID "$(docker image inspect -f '{{.Id}}' "$image" 2>/dev/null || true)" \
    SCHEMA_CHECKSUM "$checksum" ALLOW_ACTIVE_TASKS "${ALLOW_ACTIVE_TASKS:-}" >> "$dir/release.env"
  cp "$here/site-remote.sh" "$dir/"
  [[ -z ${MIGRATE_SQL:-} ]] || cp "$MIGRATE_SQL" "$dir/migrate.sql"
  [[ -z ${ROLLBACK_SQL:-} ]] || cp "$ROLLBACK_SQL" "$dir/rollback.sql"
  COPYFILE_DISABLE=1 tar --no-xattrs -C "$dir" -cf - . | remote "umask 077; mkdir -p '$SITE_DIR/releases/$id' && tar -xmf - -C '$SITE_DIR/releases/$id' --no-same-owner"
  rm -rf -- "$dir"
}
on_host() { remote "bash '$SITE_DIR/releases/$1/site-remote.sh' $2"; }

probe() {
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    if GATEWAY_PUBLIC_URL=$PUBLIC_URL GATEWAY_ADMIN_BASE_PATH=${ADMIN_BASE_PATH:-/admin} CURL_CA_BUNDLE=${CA_FILE:-} "$root/deploy/release.sh" probe; then return 0; fi
    sleep 2
  done
  fail 'the public entry point does not answer. Check the proxy, then roll back if needed'
}

build() {
  local labels
  labels=$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}} {{index .Config.Labels "io.corgi.site-patch.sha256"}}' "$image" 2>/dev/null || true)
  local digest=none
  [[ -z $SITE_PATCH ]] || digest=$(shasum -a 256 "$SITE_PATCH" | awk '{print $1}')
  if [[ $labels == "$revision $digest" ]]; then echo "Using existing image $image"; else "$here/build-image.sh" "$revision" "$image"; fi
}

upload() {
  local id
  id=$(docker image inspect -f '{{.Id}}' "$image")
  if [[ $(remote "docker image inspect -f '{{.Id}}' '$image' 2>/dev/null" || true) == "$id" ]]; then echo 'Image already on the host'; return; fi
  # Reusing the running tag for another image would leave nothing to roll back to.
  [[ $(remote "docker inspect -f '{{.Config.Image}}' '$CONTAINER'") != "$image" ]] || fail "$image is running with other content. Change IMAGE_TAG_PREFIX"
  docker save "$image" | gzip -c | remote 'gzip -dc | docker load'
}

mkdir -p "$WORK_DIR"
[[ -z ${CA_FILE:-} || -s $CA_FILE ]] || fail 'CA_FILE is missing'
case $command in
  status) stage status; on_host status status; probe ;;
  check)
    CHECK_ONLY=1 "$here/build-image.sh" "$revision" "$image"
    stage status; on_host status status ;;
  rehearse)
    remote "$DB_EXEC pg_dump -Fc -d '$DB_NAME' < /dev/null" > "$WORK_DIR/site.dump"
    trap 'rm -f -- "$WORK_DIR/site.dump"' EXIT
    MIGRATE_SQL=${MIGRATE_SQL:-} ROLLBACK_SQL=${ROLLBACK_SQL:-} DB_OWNER=${DB_OWNER:-$DB_NAME} DB_SCHEMA=$DB_SCHEMA "$here/rehearse-db.sh" "$revision" "$WORK_DIR/site.dump" ;;
  deploy)
    build; upload
    id=$(date -u +%Y%m%dT%H%M%SZ)-${revision:0:8}
    stage "$id"; on_host "$id" deploy; probe
    echo "Deployed $revision as release $id" ;;
  rollback)
    id=$(remote "cat '$SITE_DIR/releases/latest'") || fail 'no release to roll back'
    [[ $id =~ ^[0-9TZ]+-[0-9a-f]{8}$ ]] || fail 'unexpected release name'
    on_host "$id" rollback; probe ;;
  *) fail 'expected check, rehearse, deploy, rollback or status' ;;
esac
