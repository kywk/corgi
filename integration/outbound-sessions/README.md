# 對外常駐連線測試骨架（OS12）

多實例、網路故障與負載三套腳本，依[節點 session 契約](../../contracts/node-sessions-v1.md)撰寫。Gateway 端點尚未實作時（`POST /sessions` 回 `404`），情境輸出 `skipped` 並以退出碼 `0` 結束；有實作後同一指令即產生實測結果。

## 安全規則

- 只連本機迴路位址，**永遠拒絕 18081**（工具與腳本都有檢查）。資料庫預設 `postgres://ostest:ostest@127.0.0.1:55437/os12?sslmode=disable`，可用 `OS_DB_BASE` 覆寫（仍限本機）。
- 每次執行建立獨立 schema（`os12_<名稱>_<時間>_<PID>`），結束時刪除；隔離資料庫不可用時回報 `skipped`。
- Gateway 的管理與指標 token 為每次執行隨機產生，只存在於環境變數與暫存目錄，不輸出。輸出只含 HTTP 狀態與錯誤碼，不含 Authorization 標頭或推論正文。

## 指令

從儲存庫根目錄執行。需要 Go 1.23 以上與 `curl`、`python3`；toxiproxy 選用（需要 Docker）。

| 腳本 | 內容 | 對應驗收 |
| --- | --- | --- |
| `multi-instance.sh [-n 20] [-d 5]` | 兩個 Gateway 共用一個 PostgreSQL。階段：單實例 WebSocket（p95 ≤ 1 秒）、跨實例 WebSocket 與長輪詢（≤ 2 秒）、終止 LISTEN 連線後的退化（≤ 25 秒，並讀取 `gateway_notify_listener_up`）。 | SA2 |
| `netfault.sh [-s 情境]` | 中斷 45／70 秒、Proxy 拒絕升級、Proxy 60 秒讀取逾時、Gateway 滾動重啟。每個情境一行 JSON：租約狀態、傳輸切換序列、重連秒數、重複執行檢查。 | SA3、SA4、SA12 |
| `refclient.sh` | 以 `cmd/node` 為參考客戶端：同一身分兩個程序（舊者收到 `session_superseded` 並停止）、他人 token 開 session 回 `404`、`disable_session` 舊協定與直接 `/heartbeat` 回歸。節點用 `gateway` 路由（`cmd/node` 不支援 `external`，external 由 `worker-mcp` 負責）。 | SA5 |
| `rollback.sh [-r develop]` | 新版 → 前一版（git ref 建置到暫存目錄）→ 新版 Gateway，同一隔離資料庫。新版 `cmd/node` 與 `worker-mcp`：舊版 `POST /sessions` 回 404、客戶端（重啟後）退回舊協定並完成一件任務、切回新版恢復 session。結束後 SA13 掃描（資料庫所有文字欄位、Gateway／客戶端日誌、HTTP 回應無 token 與合成提示詞）；`credential_type: "mtls"` 回 400。 | SA12、SA13 |
| `load.sh [-n 2000] [-d 30m] [-r 2]` | 單一 Gateway 維持 N 個閒置 WebSocket 與 N 個長輪詢 session，同時以基準流量送件；取樣 RSS、goroutine、資料庫連線數與 session 數，輸出 p95 通知延遲。結束後自動執行 SA13 掃描。結果與[容量基準](../../docs/guides/enterprise-capacity-baseline.md)比較。 | 負載列 |

```sh
./integration/outbound-sessions/multi-instance.sh
PROXY_BACKEND=go ./integration/outbound-sessions/netfault.sh -s outage_45s
./integration/outbound-sessions/load.sh -n 2000 -d 30m
```

`load.sh` 會嘗試提高 `ulimit -n`；N=2000 約需 8,000 個檔案描述符。

## 檢查（不需 Gateway 端點）

```sh
for f in integration/outbound-sessions/*.sh; do bash -n "$f"; done
go vet ./integration/outbound-sessions/... && go test -race -count=1 ./integration/outbound-sessions/...
```

## 結構與判定

- `osctl/`：Go 工具。`schema`（建立／刪除 schema）、`notify`、`fault`、`load`、`proxy`（單獨執行故障 proxy）。包含依契約撰寫的最小參考客戶端（WebSocket 優先、`upgrade` 失敗改長輪詢、45 秒無訊息重連、指數退避、定時重試 WebSocket）。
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
- 測試節點須在 `register` 宣告任務的 `capabilities`：Gateway 只通知同 Project、範圍、能力與路由相符且啟用未停派的已連線節點；external 路由的 `ready_model_ids` 必須省略。
- 結果記錄於 `HANDOFF-os12.md`，驗收紀錄（[acceptance.md](../../docs/requirements/outbound-sessions/acceptance.md)）在寫入範圍之外，由 PM 更新。
