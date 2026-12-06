#!/bin/sh
set -eu
skill_dir=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
build_dir=$(mktemp -d)
trap 'rm -rf "$build_dir"' EXIT
tar -xzf "$skill_dir/assets/worker-src.tar.gz" -C "$build_dir"
(cd "$build_dir" && GOWORK=off GOPROXY=off GOTOOLCHAIN=local CGO_ENABLED=0 go build -o "$build_dir/worker-mcp" ./cmd/worker-mcp)
"$build_dir/worker-mcp" "$@"
