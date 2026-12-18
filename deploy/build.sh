#!/usr/bin/env bash
# Package a clean checkout for the target OS/architecture. Never copy local settings.
set -euo pipefail
umask 077
unset GOROOT
export GOWORK=off
cd "$(dirname "$0")/.."
[[ $# == 1 && $1 == /* ]] || { echo "Usage: deploy/build.sh /new/absolute/release-dir" >&2; exit 2; }
rev=$(git rev-parse HEAD)
changes=$(git status --porcelain)
[[ -z $changes ]] || { echo 'Use a clean checkout.' >&2; exit 1; }
mkdir "$1"
out=$(cd "$1" && pwd -P)
mkdir "$out"/{bin,db,scripts,deploy}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git archive "$rev" ui contracts/fixtures | tar -x -C "$tmp"
(
  cd "$tmp/ui"
  unset VITE_ENTERPRISE_FIXTURES
  npm ci --no-audit --no-fund
  npm run build:ui
  npm run build -w @agent-gateway/admin
  test -s admin/dist/index.html
  cp -R admin/dist "$out/admin"
)
for cmd in gateway node worker-mcp corgi; do
  name=$cmd
  if [[ $cmd == node ]]; then name=corgi-node; fi
  go build -trimpath -buildvcs=true -o "$out/bin/$name" "./cmd/$cmd"
  go version -m "$out/bin/$name" > "$tmp/version"
  grep -Fq "vcs.revision=$rev" "$tmp/version"
  grep -Fq 'vcs.modified=false' "$tmp/version"
done
git archive "$rev" db/migrations db/flyway.toml scripts/flyway.sh deploy/check-subproject.sql | tar -x -C "$out"
install -m 700 deploy/release.sh "$out/deploy/release.sh"
cd "$out"
printf '%s\n' "$rev" > REVISION
find admin bin db scripts deploy -type f -print | LC_ALL=C sort > "$tmp/files"
echo REVISION >> "$tmp/files"
while IFS= read -r file; do shasum -a 256 "$file"; done < "$tmp/files" > "$tmp/sums"
cp "$tmp/sums" SHA256SUMS
printf 'Built %s in %s\n' "$rev" "$out"
