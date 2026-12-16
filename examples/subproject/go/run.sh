#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../../sdks/go"
exec env -u GOROOT go run ../../examples/subproject/go/main.go
