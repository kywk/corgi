#!/usr/bin/env bash
set -euo pipefail
if (( $# )); then
  echo "Usage: bash integration/run.sh" >&2
  exit 2
fi
exec bash "$(dirname "$0")/gateway-v1.sh"
