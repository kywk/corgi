#!/usr/bin/env bash
# 網路故障：中斷 45／70 秒、Proxy 拒絕 WebSocket 升級、Proxy 60 秒讀取逾時、Gateway 滾動重啟。
# 每個情境輸出一行 JSON：租約狀態、傳輸切換、重連時間、重複執行檢查。
# 端點尚未實作時情境回報 skipped（退出碼 0）。
#
#   PROXY_BACKEND=auto|toxiproxy|go   auto：能取得 toxiproxy 映像就用它做中斷情境，其餘情境（需檢視 HTTP）
#                                     與無法取得映像時用內建 Go TCP proxy。
set -euo pipefail
usage() { echo 'Usage: integration/outbound-sessions/netfault.sh [-s SCENARIO]   (all|outage_45s|outage_70s|reject_upgrade|proxy_read_timeout_60s|gateway_rolling_restart)'; }
scenario=all
# 內部：供 osctl 滾動重啟時回呼。
if [[ ${1:-} == __hook ]]; then HOOK=1; shift; fi
while getopts 's:h' opt; do
  case $opt in s) scenario=$OPTARG ;; h) usage; exit 0 ;; *) usage >&2; exit 2 ;; esac
done

# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
os_init netfault
os_db_prepare
os_start_gateway 1
os_start_gateway 2

# 滾動重啟回呼：先停止指定編號的 Gateway，等 3 秒後以相同位址與設定重新啟動，再等就緒。
# 檔案含本次隨機產生的憑證，僅限本人讀取，結束時隨暫存目錄刪除。
hook="$OS_TMP/restart-hook.sh"
for n in 1 2; do echo "${OS_PIDS[$n]}" >"$OS_TMP/gw-$n.pid"; done
cat >"$hook" <<HOOK
#!/usr/bin/env bash
set -euo pipefail
[[ \$1 == restart ]] || exit 2
n=\$2
pidfile="$OS_TMP/gw-\$n.pid"
kill "\$(cat "\$pidfile")" 2>/dev/null || true
sleep 3
port=\$(( $OS_BASE_PORT + n )); mport=\$(( $OS_BASE_PORT + 100 + n ))
env GATEWAY_DATABASE_URL="$(os_db_url)" GATEWAY_ADMIN_TOKEN="$OS_ADMIN_TOKEN" GATEWAY_ENCRYPTION_KEY="$OS_ENC_KEY" \\
  GATEWAY_ADDR="127.0.0.1:\$port" GATEWAY_METRICS_ADDR="127.0.0.1:\$mport" GATEWAY_METRICS_TOKEN="$OS_METRICS_TOKEN" \\
  "$OS_GATEWAY_BIN" >>"$OS_TMP/gateway-\$n.log" 2>&1 &
echo \$! >"\$pidfile"
disown
for _ in \$(seq 1 60); do curl -fsS -o /dev/null "http://127.0.0.1:\$port/healthz" 2>/dev/null && exit 0; sleep 0.5; done
exit 1
HOOK
chmod 700 "$hook"

backend=go
tox_container=""
if [[ ${PROXY_BACKEND:-auto} != go ]] && command -v docker >/dev/null 2>&1; then
  if docker image inspect ghcr.io/shopify/toxiproxy >/dev/null 2>&1 || docker pull -q ghcr.io/shopify/toxiproxy >/dev/null 2>&1; then
    tox_container=$(docker run -d --rm --add-host=host.docker.internal:host-gateway -p 127.0.0.1:8474:8474 -p 127.0.0.1:18480:18480 ghcr.io/shopify/toxiproxy 2>/dev/null || true)
    [[ -n "$tox_container" ]] && backend=toxiproxy
  fi
  if [[ ${PROXY_BACKEND:-auto} == toxiproxy && $backend != toxiproxy ]]; then os_log 'toxiproxy 不可用'; exit 2; fi
fi
[[ -z "$tox_container" ]] || trap 'docker rm -f "$tox_container" >/dev/null 2>&1 || true; os_cleanup' EXIT
os_log "proxy 後端：$backend"
# toxiproxy 在容器內以 host.docker.internal 連回本機 Gateway（Docker Desktop 可直接使用；
# Linux 需讓 Gateway 監聽容器可達的位址，否則請改用 PROXY_BACKEND=go）。toxiproxy 只做中斷情境。
out="$OS_TMP/netfault.jsonl"
set +e
if [[ $backend == toxiproxy ]]; then
  # 中斷情境走 toxiproxy；其餘情境改用內建 proxy（需檢視 HTTP）。
  : >"$out"
  for s in outage_45s outage_70s; do
    [[ $scenario == all || $scenario == "$s" ]] || continue
    "$OS_TMP/osctl" fault -gateway "$OS_GW_URL_1" -gateway "$OS_GW_URL_2" -scenario "$s" -proxy-backend toxiproxy -toxiproxy-upstream-host host.docker.internal >>"$out"
  done
  for s in reject_upgrade proxy_read_timeout_60s gateway_rolling_restart; do
    [[ $scenario == all || $scenario == "$s" ]] || continue
    "$OS_TMP/osctl" fault -gateway "$OS_GW_URL_1" -gateway "$OS_GW_URL_2" -scenario "$s" -restart-cmd "$hook" >>"$out"
  done
else
  "$OS_TMP/osctl" fault -gateway "$OS_GW_URL_1" -gateway "$OS_GW_URL_2" -scenario "$scenario" -restart-cmd "$hook" >"$out"
fi
status=$?
set -e
cat "$out"
os_summarize "$out"
exit "$status"
