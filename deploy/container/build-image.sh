#!/usr/bin/env bash
# Build one Gateway image from a fixed commit. Uncommitted and ignored files never enter the image.
set -euo pipefail
umask 077
[[ $# == 2 ]] || { echo 'Usage: deploy/container/build-image.sh COMMIT IMAGE:TAG' >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
revision=$(git -C "$root" rev-parse --verify "$1^{commit}")
image=$2
mkdir -p "${WORK_DIR:=${TMPDIR:-/tmp}}"
context=$(mktemp -d "$WORK_DIR/corgi-build.XXXXXX")
trap 'rm -rf -- "$context"' EXIT
git -C "$root" archive "$revision" | tar -xpf - -C "$context"

# A site patch must match exactly. A fuzzy match could silently change other code.
patch_digest=none
if [[ -n ${SITE_PATCH:-} ]]; then
  patch -d "$context" -p1 -F0 --forward --batch < "$SITE_PATCH"
  patch_digest=$(shasum -a 256 "$SITE_PATCH" | awk '{print $1}')
fi
[[ ${CHECK_ONLY:-} != 1 ]] || { echo "Source $revision is ready to build"; exit 0; }

args=()
for item in ${BUILD_ARGS:-}; do args+=(--build-arg "$item"); done
docker buildx build --platform "${PLATFORM:-linux/amd64}" --load ${args[@]+"${args[@]}"} \
  --label "org.opencontainers.image.revision=$revision" \
  --label "io.corgi.site-patch.sha256=$patch_digest" --tag "$image" "$context"

# The image runs as a non-root user, who must be able to read every admin asset.
docker run --rm --platform "${PLATFORM:-linux/amd64}" --network none --entrypoint /bin/sh "$image" -ec '
  for f in /app/admin/index.html /app/admin/assets/*; do test -r "$f"; test -s "$f"; done'
docker image inspect -f 'Built {{.Id}} {{.Os}}/{{.Architecture}}' "$image"
