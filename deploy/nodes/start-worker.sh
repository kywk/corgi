#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  printf '使用方式 %s <worker.json>\n' "$0" >&2
  exit 2
fi

exec "${CORGI_NODE_BIN:-corgi-node}" -kind worker -config "$1"
