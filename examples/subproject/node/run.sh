#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
if [[ ! -x sdks/node/node_modules/.bin/tsc ]]; then
  npm --prefix sdks/node ci --no-audit --no-fund --silent
fi
npm --prefix sdks/node run build --silent
exec node examples/subproject/node/main.mjs
