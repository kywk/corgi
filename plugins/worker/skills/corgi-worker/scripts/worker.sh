#!/bin/sh
set -eu
skill_dir=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
bundle="$skill_dir/assets/worker-src.tar.gz"
build_dir=$(mktemp -d)
partial=
trap 'rm -rf "$build_dir"; [ -z "$partial" ] || rm -f "$partial"' EXIT

build() {
  tar -xzf "$bundle" -C "$build_dir"
  (cd "$build_dir" && GOWORK=off GOPROXY=off GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=vendor \
    go build -o "$1" ./cmd/worker-mcp)
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi
}

# Cache the binary by the digest of the bundled source and the Go toolchain.
# It receives the node token, so it stays in a directory owned by this user.
cache_home=${XDG_CACHE_HOME:-${HOME:+$HOME/.cache}}
key=$({ go env GOVERSION GOOS GOARCH && cat "$bundle"; } | sha256 | cut -d' ' -f1)
cache_dir="$cache_home/corgi-worker/$key"
if [ -n "$cache_home" ] && (umask 077 && mkdir -p "$cache_dir") 2>/dev/null &&
  [ -O "$cache_dir" ] && [ -w "$cache_dir" ]; then
  binary="$cache_dir/worker-mcp"
  if [ ! -x "$binary" ]; then
    partial="$binary.$$"
    build "$partial"
    mv -f "$partial" "$binary"
    partial=
  fi
  rm -rf "$build_dir"
  trap - EXIT
  exec "$binary" "$@"
fi

build "$build_dir/worker-mcp"
"$build_dir/worker-mcp" "$@"
