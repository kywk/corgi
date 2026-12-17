# 對外常駐連線部署指南

使用本版子專案時，請先完成[新庫及 Gateway 部署](../../deploy/README.md)。以下步驟處理節點與代理連線。全新環境須重新核發節點身分。

狀態：S5 負載演練已依本機隔離環境校對（結果見第五節）；測試環境試行中（見文末）。契約見 [node-sessions v1](../../contracts/node-sessions-v1.md)，部署順序見[實作計畫](../requirements/outbound-sessions/implementation.md)。

## 結論

1. **Gateway 先升級**，再部署任何新客戶端。
2. **先確認 Proxy**：允許 WebSocket 升級、讀取逾時大於 60 秒、不緩衝。不允許升級也可上線，客戶端會改用長輪詢（讀取逾時須大於 35 秒）。
3. 逐節點啟用，同一身分同時只有一個程序。
4. 節點以 session 連線；WebSocket 被拒時自動改用長輪詢，兩者不需另外設定。

隔離網段中的遠端 A2A 服務使用[Connector](../../deploy/outbound-sessions/connector.md)。為該路由設定 `GATEWAY_CONNECTORS` 及 `GATEWAY_REMOTE_TARGETS`，依[遠端登錄指南](agent-publication.md)驗證允許的名片與介面。下文節點與 Provider session 使用各自的憑證。

## 一、Proxy 檢查

範例設定：[`deploy/outbound-sessions/nginx.example.conf`](../../deploy/outbound-sessions/nginx.example.conf)，含站台根路徑與 測試環境的 `/corgi` 子路徑兩種寫法。

| 項目 | 要求 | nginx 設定 | 不符時的現象 |
| --- | --- | --- | --- |
| WebSocket 升級 | 放行 `Upgrade: websocket` | `proxy_http_version 1.1`、`Upgrade`／`Connection` 標頭 | 升級回 400／403／426／502，客戶端改用長輪詢（30 秒內）。 |
| 讀取逾時 | > 60 秒（長輪詢至少 > 35 秒） | `proxy_read_timeout 90s` | WebSocket 或長輪詢被切斷，重連次數上升；指標 `gateway_transport_fallback_total` 增加。 |
| 緩衝 | 關閉 | `proxy_buffering off` | 長輪詢回應延遲到逾時才送達。 |
| 子路徑 | 客戶端 `gateway_url` 保留 `/corgi` | `rewrite ^/corgi(/.*)$ $1 break` | `404`：session 路徑抵達不了 Gateway，節點無法連線。 |
| 重新導向 | 不可對 `/v1/` 做重新導向 | — | 客戶端拒絕重新導向，連線失敗。 |

驗證方式（不需要真的節點）：用測試環境的節點 token 從節點主機以 `curl` 對 `POST …/sessions` 檢查回 `200`；再以 `curl --http1.1 -i -H 'Connection: Upgrade' -H 'Upgrade: websocket' …/stream` 看是否回 `101`（缺少金鑰標頭時 Gateway 回 `400` 屬正常，重點是請求有抵達 Gateway 而非被 Proxy 拒絕）。token 請以環境變數帶入，不要寫入 shell 歷史或貼到工單。

## 二、部署順序

| 步驟 | 動作 | 通過條件 |
| --- | --- | --- |
| 1 | 所有 Gateway 實例啟動（Flyway 版本須與預期一致）。 | `/healthz` 正常。 |
| 2 | 檢查 Proxy（上節）。 | 升級與長輪詢都能抵達 Gateway。 |
| 3 | 用新的節點身分驗證新客戶端，再更換常駐節點。同一身分在新舊程序間切換時，先停舊程序再啟新程序。 | 新程序收到 `state`；舊程序收到 `session_superseded` 後結束。 |
| 4 | 以新的 `manager` 節點身分建立 Manager 模式，只分配到測試 Workspace。 | 群組派工正確後再擴大範圍。 |
| 5 | 建立 `outbound` Provider、核發 token、啟動連出模式；推論成功後把 Workspace grant 移到新 Provider，再停舊的 `inbound` 服務。 | `connection_state` 為 `connected`，收據與用量正確。 |
| 6 | 先維持 `GATEWAY_MODEL_CALL_TIMEOUT` 預設值；長推論需求確認後再調整。 | — |

### 外部 Manager 上線檢查

測試環境實機部署時，以下設定缺一項任務就會停在排隊或預檢失敗。依序核對：

| 項目 | 設定 | 缺少時的現象 |
| --- | --- | --- |
| Gateway 啟動 | 設定 `GATEWAY_BOOTSTRAP_TOKEN`；`GATEWAY_ADMIN_CONFIG` 只能有已定義欄位 | 未設 bootstrap 憑證或有未知欄位時拒絕啟動，健康檢查失敗。 |
| LDAPS 內部 CA | 設定 `ldap.ca_file` 指向可讀取的 PEM CA 檔 | 憑證驗證失敗時登入回 503。 |
| Project 限制 | 建立 Project 時 `policy` 不得超出 `limits` | `403 policy_denied`。 |
| Project 政策模型 | Project 政策的 `model_ids` 列入每個 Agent 綁定的模型 | 發布預檢回 `policy_denied`。 |
| Provider 在線 | `external` 路由需要在線的 `mcp_manager` Provider；Manager 設定 `model_provider`，且每組 `worker_pools[]` 宣告 `provider_id` 與 `model` | 該 Agent 的外部路由無法派工；發布或送件前先在管理台確認 Provider 為 `connected`。 |
| 資源能力 | Agent 帶資源政策時，`worker_pools[].host.agent_resource_capabilities` 申報能力，並在 `GATEWAY_ADMIN_CONFIG.agent_resource_policy_host_approvals` 核准該節點與範圍 | 任務停在 `queued`，原因 `resource_policy_host_not_ready`。 |
| 狀態目錄 | 資料庫清空重建後，節點改用新的 `state_dir`（舊目錄的 attempt 紀錄指向已不存在的租約） | `worker-mcp serve` 以 `state_unavailable` 結束。 |
| 宿主環境 | 以 launchd／systemd 常駐時，宿主命令需要的程式路徑要寫進服務定義的 `PATH` | 子程序找不到 CLI，attempt 立即失敗。 |

## 三、常駐服務（Worker 模式／Manager 模式）

### serve 參數與範本

| 項目 | 內容 |
| --- | --- |
| 啟動 | `worker-mcp serve -config node.json`（唯一旗標 `-config`，預設 `node.json`）。宿主端 MCP 改用 `worker-mcp attach`（不持有憑證）。單件 stdio 模式為不帶子命令的 `worker-mcp -config node.json`。 |
| 設定 | `worker_pools[]`：`pool_id`、`capacity`、`host`（`type`、`command` argv、`working_dir` 絕對路徑、`env_allowlist`、`max_runtime_seconds`、`stop_grace_seconds`）。範例：[`node.serve.example.json`](../../plugins/worker/skills/corgi-worker/assets/node.serve.example.json)。Worker 模式一組一個名額。`env_allowlist` 不得列入節點 token 或 callback 憑證名稱。 |
| `model_provider` | 外部 Manager 可設定 `provider_id` 與 `token_env` 兼任 `outbound` Provider。至少一組 `worker_pools[]` 須以同一 `provider_id` 與 `model` 宣告模型。Provider 憑證由管理端獨立核發，環境變數名稱不得列入 `env_allowlist`。保留 `state_dir` 供重啟沿用清冊 revision。[Manager 設定範本](../../plugins/worker/skills/corgi-worker/assets/node.manager.example.json) |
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

### 資料庫連線池與心跳負載

| 設定 | 預設 | 範圍 | 說明 |
| --- | --- | --- | --- |
| `GATEWAY_DB_MAX_OPEN_CONNS` | 40 | 4–500 | 單一 Gateway 實例的 PostgreSQL 連線池上限（原固定 12）。部署多個實例時，各實例總和需低於 PostgreSQL `max_connections` 並保留管理連線。 |

負載實測（單一 Gateway、N 條 WebSocket 與 N 條長輪詢）顯示瓶頸是全域 advisory lock 序列化，而非連線池本身：每個 session 交易原本都取鎖並跑完整的租約到期查詢。現行行為：

- 閒置心跳（未回報 `leases`、未回報 `agent_resource_capabilities`）、長輪詢 Authorize 與狀態讀取不取全域鎖。需要時（租約續期、資源能力回報、每秒一次的到期掃描、要停止 Workbench 租約）改取鎖，租約、epoch 與取代語意不變。
- Session 路徑的租約到期掃描每實例最多每秒一次；背景 sweep 仍每個心跳間隔掃描一次。回報 `leases` 的心跳一律先掃描再續期。
- WebSocket 取代公告改為非同步合併發送，不占用請求的連線池。公告逾時或失敗只記錄 `session replacement could not be announced`。
- 判讀：`corgi_gateway_db_pool_wait_seconds_total` 與 `corgi_gateway_db_advisory_lock_acquire_duration_seconds` 持續上升代表仍有序列化壓力，先看這兩項再考慮加大連線池。

## 四、驗收與觀測

測試骨架見[`integration/outbound-sessions/`](../../integration/outbound-sessions/README.md)。日常觀測的指標：`gateway_sessions_active`、`gateway_poll_waiters`、`gateway_session_wake_total`、`gateway_wake_latency_seconds`、`gateway_transport_fallback_total`、`gateway_notify_listener_up`（為 0 時功能正確但延遲退化到輪詢等級，需處理 LISTEN 連線）。

## 五、負載結果摘要（本機隔離環境）

環境：macOS（本機迴路）、單一 Gateway 實例、隔離 PostgreSQL 17、`ulimit -n` 由 `load.sh` 放寬；基準流量每秒 2 件送件，送出 2 秒後取消。`GATEWAY_DB_MAX_OPEN_CONNS` 為預設 40。

| 規模 | 結果 | RSS 峰值 | DB 連線峰值 | p95 通知延遲（WS／長輪詢） | 送件 |
| --- | --- | --- | --- | --- | --- |
| `-n 2000 -d 30m`（4,000 session，`3dcde14`） | 通過，4,000／4,000 建立 | 373 MB | 41 | 0.47 秒／0.10 秒 | 3,597 件，錯誤 0 |

修正前（連線池 12、每個 session 交易都取全域鎖）同規模只建立 3,666 個 session、p95 約 70 秒、送件大量失敗；修正內容見「資料庫連線池與心跳負載」。多實例部署時各實例連線池總和須低於 PostgreSQL `max_connections`。

## 待驗項目

- 測試環境的試行（72 小時）：2026-12-10 起以一個外部 Manager（三組模型、WebSocket）常駐試行，已完成端到端送件與回寫，Gateway 重新部署後 Manager 自動重連；72 小時連續運作尚待觀察。
