# 對外常駐連線部署指南

狀態：S5 負載與退回演練已依本機隔離環境校對（結果見第六節）；站點試行待驗。契約見 [node-sessions v1](../../contracts/node-sessions-v1.md)，部署順序與退回見[實作計畫](../requirements/outbound-sessions/implementation.md)。

## 結論

1. **Gateway 先升級**，再部署任何新客戶端。
2. **先確認 Proxy**：允許 WebSocket 升級、讀取逾時大於 60 秒、不緩衝。不允許升級也可上線，客戶端會改用長輪詢（讀取逾時須大於 35 秒）。
3. 逐節點切換，同一身分同時只有一個程序。
4. 任何一層出問題，都可依下方「退回」逐層退。

## 一、Proxy 檢查

範例設定：[`deploy/outbound-sessions/nginx.example.conf`](../../deploy/outbound-sessions/nginx.example.conf)，含站台根路徑與 測試環境的 `/corgi` 子路徑兩種寫法。

| 項目 | 要求 | nginx 設定 | 不符時的現象 |
| --- | --- | --- | --- |
| WebSocket 升級 | 放行 `Upgrade: websocket` | `proxy_http_version 1.1`、`Upgrade`／`Connection` 標頭 | 升級回 400／403／426／502，客戶端改用長輪詢（30 秒內）。 |
| 讀取逾時 | > 60 秒（長輪詢至少 > 35 秒） | `proxy_read_timeout 90s` | WebSocket 或長輪詢被切斷，重連次數上升；指標 `gateway_transport_fallback_total` 增加。 |
| 緩衝 | 關閉 | `proxy_buffering off` | 長輪詢回應延遲到逾時才送達。 |
| 子路徑 | 客戶端 `gateway_url` 保留 `/corgi` | `rewrite ^/corgi(/.*)$ $1 break` | `404`：客戶端會誤判 Gateway 不支援 session 而退回舊協定。 |
| 重新導向 | 不可對 `/v1/` 做重新導向 | — | 客戶端拒絕重新導向，連線失敗。 |

驗證方式（不需要真的節點）：用測試環境的節點 token 從節點主機以 `curl` 對 `POST …/sessions` 檢查回 `200`；再以 `curl --http1.1 -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' …/stream` 看是否回 `101`（缺少金鑰標頭時 Gateway 回 `400` 屬正常，重點是請求有抵達 Gateway 而非被 Proxy 拒絕）。token 請以環境變數帶入，不要寫入 shell 歷史或貼到工單。

## 二、部署順序

| 步驟 | 動作 | 通過條件 |
| --- | --- | --- |
| 1 | 所有 Gateway 實例升級（遷移只新增資料表與欄位）。 | `/healthz` 正常；舊節點照常運作。 |
| 2 | 檢查 Proxy（上節）。 | 升級與長輪詢都能抵達 Gateway。 |
| 3 | 用新的節點身分驗證新客戶端，再更換常駐節點。同一身分在新舊程序間切換時，先停舊程序再啟新程序。 | 新程序收到 `state`；舊程序收到 `session_superseded` 後結束。 |
| 4 | 以新的 `manager` 節點身分建立 Manager 模式，只分配到測試 Workspace。 | 群組派工正確後再擴大範圍。 |
| 5 | 建立 `outbound` Provider、核發 token、啟動連出模式；推論成功後把 Workspace grant 移到新 Provider，再停舊的 `inbound` 服務。 | `connection_state` 為 `connected`，收據與用量正確。 |
| 6 | 先維持 `GATEWAY_MODEL_CALL_TIMEOUT` 預設值；長推論需求確認後再調整。 | — |

## 三、常駐服務（Worker 模式／Manager 模式）

### serve 參數與範本

| 項目 | 內容 |
| --- | --- |
| 啟動 | `worker-mcp serve -config node.json`（唯一旗標 `-config`，預設 `node.json`）。宿主端 MCP 改用 `worker-mcp attach`（不持有憑證）。單件 stdio 模式為不帶子命令的 `worker-mcp -config node.json`，也是退回目標。 |
| 設定 | `worker_pools[]`：`pool_id`、`capacity`、`host`（`type`、`command` argv、`working_dir` 絕對路徑、`env_allowlist`、`max_runtime_seconds`、`stop_grace_seconds`）。範例：[`node.serve.example.json`](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)。Worker 模式一組一個名額。`env_allowlist` 不得列入節點 token 或 callback 憑證名稱。 |
| 憑證 | `node.env`（權限 `0600`）放 `GATEWAY_NODE_TOKEN` 等；由範本 `run-serve.sh` 載入，不進設定檔、日誌或程序參數。 |
| launchd | [`plugins/worker/templates/com.corgi.worker.plist`](../../plugins/worker/templates/com.corgi.worker.plist)：`launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.corgi.worker.plist`；停止 `launchctl bootout gui/$(id -u)/com.corgi.worker`。 |
| systemd（使用者層級） | [`plugins/worker/templates/corgi-worker.service`](../../plugins/worker/templates/corgi-worker.service)：`systemctl --user enable --now corgi-worker`；`KillMode=process`，宿主程序群組由 serve 自行回收。 |
| 啟動腳本 | [`plugins/worker/templates/run-serve.sh`](../../plugins/worker/templates/run-serve.sh)：以 `CORGI_WORKER_DIR`（含 `node.json` 與 `node.env`）載入環境後 `exec` serve。 |

### 部署原則

| 項目 | 建議 |
| --- | --- |
| 執行身分 | 專用的非特權使用者；`state_dir` 與工作目錄僅該使用者可讀寫（`0700`）。 |
| 子程序環境 | 只傳白名單環境變數；不要讓子程序繼承節點 token。 |
| 重啟 | 服務重啟會先對帳舊租約、終止舊子程序，再領新件。 |
| 停止 | 送 `SIGTERM`；超過 `stop_grace_seconds` 才強制結束程序群組。 |
| 資源 | 每個 Worker 同時只處理一件；Manager 模式的群組容量加總不得超過管理端設定的節點容量。 |

## 資料庫連線池與心跳負載

| 設定 | 預設 | 範圍 | 說明 |
| --- | --- | --- | --- |
| `GATEWAY_DB_MAX_OPEN_CONNS` | 40 | 4–500 | 單一 Gateway 實例的 PostgreSQL 連線池上限（原固定 12）。部署多個實例時，各實例總和需低於 PostgreSQL `max_connections` 並保留管理連線。 |

負載實測（單一 Gateway、N 條 WebSocket 與 N 條長輪詢）顯示瓶頸是全域 advisory lock 序列化，而非連線池本身：每個 session 交易原本都取鎖並跑完整的租約到期查詢。現行行為：

- 閒置心跳（未回報 `leases`、未回報 `agent_resource_capabilities`）、長輪詢 Authorize 與狀態讀取不取全域鎖。需要時（租約續期、資源能力回報、每秒一次的到期掃描、要停止 Workbench 租約）改取鎖，租約、epoch 與取代語意不變。
- Session 路徑的租約到期掃描每實例最多每秒一次；背景 sweep 仍每個心跳間隔掃描一次。回報 `leases` 的心跳一律先掃描再續期。
- WebSocket 取代公告改為非同步合併發送，不占用請求的連線池。公告逾時或失敗只記錄 `session replacement could not be announced`。
- 判讀：`corgi_gateway_db_pool_wait_seconds_total` 與 `corgi_gateway_db_advisory_lock_acquire_duration_seconds` 持續上升代表仍有序列化壓力，先看這兩項再考慮加大連線池。

## 四、退回

| 層級 | 退回方式 | 保留項目 |
| --- | --- | --- |
| 常駐服務 | 停止服務，改回單件 stdio 模式。 | journal、租約、attempt 收據。 |
| Manager 模式 | 停派該節點，待執行中的 attempt 結束，改用 Worker 模式節點。 | attempt 上的群組紀錄。 |
| 內建節點 | 設定 `disable_session: true` 並重啟，退回 `PollInterval` 輪詢。 | 同上。 |
| 推論供應服務 | 把 grant 移回 `inbound` Provider，停止連出模式。處理中的呼叫依截止時間結算為 `unknown` 或 `not_sent`。 | 呼叫中繼資料與模型收據。 |
| Gateway | 見下方步驟。新增資料表與欄位保留不刪。 | 所有資料。 |

### Gateway 退回步驟（SA12 已演練）

1. 先停新版 Gateway，在同一位址以前一版二進位啟動（資料庫不需回復；新增資料表與欄位舊版不讀取）。確認 `/healthz` 正常。
2. 客戶端對舊版開 session 回 `404 not_found`，**新啟動**的客戶端會自動退回 `/heartbeat` 舊協定：`cmd/node` 持續在線，`worker-mcp` 照常 check_in、claim、finish。
3. 已在執行的 `cmd/node` 重連遇 `404` 也會退回舊協定（整合分支 dac0867 修正；實測約 31 秒內改用 `/heartbeat`，不需重啟）。早於 dac0867 的客戶端須重啟才會退回。
4. 切回新版後，客戶端自動恢復 session（實測 0.3 秒，epoch 遞增）；新啟動的 `worker-mcp` 直接使用 session。
5. 以 `integration/outbound-sessions/rollback.sh` 重跑演練（建置前一版、同一隔離資料庫來回切換）。

## 五、驗收與觀測

測試骨架見[`integration/outbound-sessions/`](../../integration/outbound-sessions/README.md)。日常觀測的指標：`gateway_sessions_active`、`gateway_poll_waiters`、`gateway_session_wake_total`、`gateway_wake_latency_seconds`、`gateway_transport_fallback_total`、`gateway_notify_listener_up`（為 0 時功能正確但延遲退化到輪詢等級，需處理 LISTEN 連線）。

## 六、負載結果摘要（本機隔離環境，一次）

環境：macOS（本機迴路）、單一 Gateway 實例、隔離 PostgreSQL、`ulimit -n` 放寬至 12,096（`load.sh` 自行提高）；基準流量每秒 2 件送件，送出 2 秒後取消。Gateway 的 DB 連線池上限為 12。

| 規模 | 結果 | RSS 峰值 | DB 連線峰值 | p95 通知延遲（WS／長輪詢） | 備註 |
| --- | --- | --- | --- | --- | --- |
| `-n 2000 -d 30m`（4,000 session） | **未通過**：只建立 3,666／4,000 個 session | 276 MB | 13 | 68.7 秒／70.1 秒 | 30 分鐘僅送出 57 件（32 件 `POST /v1/tasks` 失敗）；Gateway 日誌 21,000 多行 `session replacement could not be announced`。已交 OS02 修正，修正後重跑。 |
| `-n 500 -d 10m`（1,000 session） | 通過（全部建立） | 115 MB | 13 | 10.6 秒／10.1 秒 | 通知延遲仍遠高於 SA2 的 1 秒（WS）與 2 秒（跨實例）門檻；10 分鐘僅送出 72 件，送件速度偏低。 |

與[容量基準](enterprise-capacity-baseline.md)比較：基準以 8 個 Worker 輪詢，每秒 40＋2 件送件，未含常駐 session；本次 2,000 規模在 12 條連線池下，session 開啟與基準流量的資料庫操作相互排擠，不能同時滿足。Gateway 目前未輸出 `go_goroutines`，goroutine 數無法量測；`gateway_sessions_active` 在 `load.sh` 取樣中為 0（指標格式待核對）。

## 待驗項目

- `-n 2000` 修正後重跑；p95 通知延遲須回到 SA2 門檻內。
- 試行環境的試行（72 小時）：待環境，標示「待驗」。
- Manager 模式（OS08）的 serve 旗標與範本：待 OS08 合併後補充。
