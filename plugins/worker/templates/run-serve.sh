#!/bin/sh
# 載入部署者控制的 node.env（GATEWAY_NODE_TOKEN 等），再啟動常駐服務。
# 以 CORGI_WORKER_DIR 指定含 node.json 與 node.env 的目錄。
set -eu
dir=${CORGI_WORKER_DIR:?set CORGI_WORKER_DIR to the directory holding node.json and node.env}
set -a
. "$dir/node.env"
set +a
exec /bin/sh "$(CDPATH='' cd "$(dirname "$0")/.." && pwd)/skills/corgi-worker/scripts/worker.sh" serve -config "$dir/node.json"
