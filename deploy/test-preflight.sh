#!/usr/bin/env bash
# Exercise the packaged entry point with a real Gateway and synthetic inputs.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
: "${TMPDIR:?set a dedicated test directory}"
work=$(mktemp -d "$TMPDIR/preflight.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
bundle=$work/bundle
mkdir -p "$bundle"/{bin,admin,db,deploy,scripts}
go build -mod=readonly -o "$bundle/bin/corgi-gateway" ./cmd/corgi-gateway
cp deploy/release.sh "$bundle/deploy/"
cp LICENSE NOTICE "$bundle/"
cp scripts/flyway.sh "$bundle/scripts/"
cp -R db/migrations db/flyway.toml "$bundle/db/"
cd "$bundle"
for name in corgi corgi-bridge; do
  printf '#!/bin/sh\nexit 1\n' > "bin/$name"
  chmod 700 "bin/$name"
done
echo '<html></html>' > admin/index.html
revision=$(printf '%040d' 1)
echo "$revision" > REVISION
find admin bin db scripts deploy LICENSE NOTICE REVISION -type f -print | LC_ALL=C sort |
  while IFS= read -r file; do shasum -a 256 "$file"; done > SHA256SUMS
digest=$(shasum -a 256 SHA256SUMS | cut -d' ' -f1)
key=$(python3 -I -B -c 'import base64; print(base64.b64encode(bytes(range(32))).decode())')
check() {
  env -i PATH="$PATH" TMPDIR="$work" CORGI_REVISION="$revision" CORGI_MANIFEST_SHA256="$digest" \
    GATEWAY_DATABASE_URL=postgres://example.invalid/test GATEWAY_REDIS_ADDRS=example.invalid:6379 \
    GATEWAY_ENCRYPTION_KEY="$key" GATEWAY_SIGNING_SEED="$key" "$@" deploy/release.sh preflight
}
reject() {
  if check "$@" > "$work/output" 2>&1; then echo 'Expected rejection' >&2; exit 1; fi
  if grep -Fq "$key" "$work/output"; then echo 'Configuration leaked' >&2; exit 1; fi
}
check
reject CORGI_MANIFEST_SHA256="$(printf '%064d' 0)"
reject CORGI_REVISION="$(printf '%040d' 2)"
reject GATEWAY_SIGNING_SEED=
reject GATEWAY_MODE=invalid
reject GATEWAY_ENCRYPTION_KEY_FILE="$work/missing"
reject GATEWAY_MISSPELLED=1
touch db/migrations/V2__extra.sql
reject
rm db/migrations/V2__extra.sql
ln -s REVISION unexpected
reject
rm unexpected
echo changed >> admin/index.html
reject
echo 'Preflight passed 1 positive and 9 negative cases'
