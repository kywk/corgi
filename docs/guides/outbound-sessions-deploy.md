# 對外常駐連線部署指南（草稿）

狀態：**草稿**，待 OS06／OS08 的 `serve` 子命令與 OS03 的 session 端點落地後，由 PM 依實際參數校對。契約見 [node-sessions v1](../../contracts/node-sessions-v1.md)，部署順序與退回見[實作計畫](../requirements/outbound-sessions/implementation.md)。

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

以下為部署形態草稿，實際子命令與旗標以 OS06／OS08 交付為準。

| 項目 | 建議 |
| --- | --- |
| 執行身分 | 專用的非特權使用者；工作目錄與 `state_dir` 僅該使用者可讀寫（權限 `0700`）。 |
| 憑證 | 以環境變數或僅本人可讀的檔案提供；不寫入設定檔範例、日誌或程序參數。 |
| 子程序環境 | 只傳白名單環境變數；不要讓子程序繼承節點 token。 |
| 重啟 | 服務重啟會先對帳舊租約、終止舊子程序，再領新件。重啟前先 `draining`，等處理中的任務結束。 |
| 停止 | 送 `SIGTERM`；超過 `stop_grace_seconds` 才強制結束程序群組。 |
| 資源 | 每個 Worker 同時只處理一件；Manager 模式的群組容量加總不得超過管理端設定的節點容量。 |

systemd 單元範例（路徑與子命令為占位，請依實際調整）：

```ini
[Unit]
Description=Corgi resident worker service
After=network-online.target
Wants=network-online.target

[Service]
User=corgi
EnvironmentFile=/etc/corgi/worker.env   # 權限 0600，僅含 GATEWAY_NODE_TOKEN 等憑證
ExecStart=/usr/local/bin/worker-mcp serve --config /etc/corgi/worker.json
Restart=on-failure
RestartSec=5
KillMode=control-group
TimeoutStopSec=60
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=/var/lib/corgi

[Install]
WantedBy=multi-user.target
```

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
| 內建節點 | 以設定關閉 session，退回 `PollInterval` 輪詢。 | 同上。 |
| 推論供應服務 | 把 grant 移回 `inbound` Provider，停止連出模式。處理中的呼叫依截止時間結算為 `unknown` 或 `not_sent`。 | 呼叫中繼資料與模型收據。 |
| Gateway | 部署前一版；新增資料表與欄位保留不刪。新客戶端偵測到 `404` 自動退回舊協定。 | 所有資料。 |

## 五、驗收與觀測

測試骨架見[`integration/outbound-sessions/`](../../integration/outbound-sessions/README.md)。日常觀測的指標：`gateway_sessions_active`、`gateway_poll_waiters`、`gateway_session_wake_total`、`gateway_wake_latency_seconds`、`gateway_transport_fallback_total`、`gateway_notify_listener_up`（為 0 時功能正確但延遲退化到輪詢等級，需處理 LISTEN 連線）。

## 待驗項目

- `serve` 子命令的實際旗標、單元與 launchd 範例：待 OS06／OS08。
- 試行環境的試行（72 小時）：待環境，標示「待驗」。
