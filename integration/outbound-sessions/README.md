# 對外常駐連線驗收工具（OS12）

多實例、網路故障、負載、參考客戶端與推論供應服務腳本，依[節點 session 契約](../../contracts/node-sessions-v1.md)撰寫。已授權節點在候選版本開啟 session 應回 200。

## 安全規則

- 從 `GATEWAY_TEST_DATABASE_URL` 取得隔離 PostgreSQL，帳號需具備 `CREATEDB`。Gateway 與測試工具都使用本機迴路位址。
- 每次執行建立獨立資料庫，先以 `scripts/flyway.sh migrate` 遷移，再啟動 Gateway。測試結束後回收本次的資料庫。
- Gateway 的管理與指標 token 為每次執行隨機產生，只存在於環境變數與暫存目錄，不輸出。輸出只含 HTTP 狀態與錯誤碼，不含 Authorization 標頭或推論正文。

## 指令

從儲存庫根目錄執行。需要 Go 1.26 以上與 `curl`、`python3`；toxiproxy 選用（需要 Docker）。

| 腳本 | 內容 | 對應驗收 |
| --- | --- | --- |
| `multi-instance.sh [-n 20] [-d 5]` | 兩個 Gateway 共用一個 PostgreSQL。階段：單實例 WebSocket（p95 ≤ 1 秒）、跨實例 WebSocket 與長輪詢（≤ 2 秒）、終止 LISTEN 連線後的退化（≤ 25 秒，並讀取 `gateway_notify_listener_up`）。 | SA2 |
| `netfault.sh [-s 情境]` | 中斷 45／70 秒、Proxy 拒絕升級、Proxy 60 秒讀取逾時、Gateway 滾動重啟。每個情境一行 JSON：租約狀態、傳輸切換序列、重連秒數、重複執行檢查。 | SA3、SA4、SA12 |
| `refclient.sh` | 以 `cmd/node` 為參考客戶端：同一身分兩個程序（舊者收到 `session_superseded` 並停止）、他人 token 開 session 回 `404`。節點用 `gateway` 路由（`cmd/node` 不支援 `external`，external 由 `worker-mcp` 負責）。 | SA5 |
| `load.sh [-n 2000] [-d 30m] [-r 2]` | 單一 Gateway 維持 N 個閒置 WebSocket 與 N 個長輪詢 session，同時以基準流量送件；取樣 RSS、goroutine、資料庫連線數與 session 數，輸出 p95 通知延遲。結束後自動執行 SA13 掃描。 | 負載列 |
| `provider.sh [-c 案例[,案例…]] [-w WS_PYTHON]` | 啟動假上游及主動連出的推論 Provider，驗證清冊、批次停用與重送、重連保留停用、收據、容量、連線中斷及推論期限。`sa9_nows` 用未安裝 websockets 的 Python，其餘案例需要已安裝 websockets 的 Python。 | SA1、SA9–SA11 |

```sh
./integration/outbound-sessions/multi-instance.sh
PROXY_BACKEND=go ./integration/outbound-sessions/netfault.sh -s outage_45s
./integration/outbound-sessions/load.sh -n 2000 -d 30m
./integration/outbound-sessions/provider.sh -c sa9_nows
```

`load.sh` 會嘗試提高 `ulimit -n`；N=2000 約需 8,000 個檔案描述符。

## 檢查（不需 Gateway 端點）

```sh
for f in integration/outbound-sessions/*.sh; do bash -n "$f"; done
go vet ./integration/outbound-sessions/... && go test -race -count=1 ./integration/outbound-sessions/...
```

## 結構與判定

- `osctl/`：Go 工具。`database`（建立／回收驗收資料庫）、`notify`、`fault`、`load`、`proxy`（單獨執行故障 proxy）。包含依契約撰寫的最小參考客戶端（WebSocket 優先、`upgrade` 失敗改長輪詢、45 秒無訊息重連、指數退避、定時重試 WebSocket）。
- 退出碼：`0` 全部 pass 或 skipped；`1` 有 fail；`2` 參數或安全檢查不符。
- 各情境判定：
  - `outage_45s`：恢復後收到 `state`，原 attempt 提交 `200`（租約版本不變）。
  - `outage_70s`：租約被回收，提交回 `409 stale_lease`，沒有提交成功（`duplicate_execution: false`）。
  - `reject_upgrade`：改用長輪詢；解除阻擋後回到 WebSocket，租約不變、只領件一次。
  - `proxy_read_timeout_60s`：觀察 150 秒沒有非預期斷線。
  - `gateway_rolling_restart`：逐一重啟兩個實例（`-restart-cmd`，由 `netfault.sh` 提供），客戶端恢復、租約保留、沒有重複領件。

## Proxy 後端

- 預設內建 Go TCP proxy（`osctl/proxy.go`）：可模擬中斷、拒絕 WebSocket 升級（回指定 HTTP 狀態）、下游讀取逾時（回 `504`）、多上游容錯。
- `PROXY_BACKEND=auto`（預設）在能取得 `ghcr.io/shopify/toxiproxy` 時，中斷情境改用 toxiproxy；toxiproxy 不檢視 HTTP，其餘情境仍用內建 proxy。toxiproxy 在容器內以 `host.docker.internal` 連回本機 Gateway，Linux 主機需讓 Gateway 監聽容器可達的位址，否則請設 `PROXY_BACKEND=go`。

## 已知限制與待驗

- 關閉 LISTEN 以 `pg_terminate_backend` 持續終止 `LISTEN` 連線模擬；若 OS02 提供關閉 LISTEN 的設定，可改用該設定。
- 領件、提交使用既有 `/claim`、`/finish` 端點；Assignment 欄位名稱依 [HTTP v1](../../contracts/http-v1.md#節點與租約)。
- 通知延遲以送件回應後起算；`wake_reason` 與 `work_available` 依契約解析。
- 受管測試節點在 `register` 宣告任務能力、就緒模型及資源格式。Gateway 通知範圍、能力及路由相符且可派工的節點。

## EG13 隔離網段驗收（AT-19）

先依 [Connector 部署](../../deploy/outbound-sessions/connector.md) 完成宿主接線。節點驗收的 Go 與 Python 送件端都透過 Workspace 的 `/api-keys` 核發服務憑證，送出最新 `revision` 與限制動作及別名的專案授權。送件和取消使用 `/v1/projects/{project}/agents/{alias}/http`。

`provider.sh` 與 `netfault.sh` 先啟動準備用 Gateway，以 Slug 建立專案並取得正式 ID。關閉準備程序後，兩個測試實例及重啟程序共用同一份節點核准清單。其餘案例由 osctl 在建立測試資料時取得 ID。

```sh
go test ./internal/connector/session -run '^TestConnectorProtocols$'
go test -v ./internal/gateway -run '^TestPostgresConnectorAT19$' -count=1
```

第二項需設定隔離的 GATEWAY_TEST_DATABASE_URL。驗證兩個 Gateway 共用 Flyway 資料庫，僅 Connector 的測試傳輸能到達上游。替換、逾期、撤權後，舊連線不得領取或完成工作。測試略過不算通過。

實機另需封鎖 Gateway 對隔離網段的主動連線，確認名片同步、HTTP+JSON／JSON-RPC 派送與取消、核准推播、MCP 工具呼叫均由 Connector 送出。中斷已領取操作後重連，核對上游沒有重送，原任務透過查詢對帳。撤權後確認推播能力停止宣告且無直連。只記錄狀態、請求次數與驗收結論。
