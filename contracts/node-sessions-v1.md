# Corgi 節點 session v1 契約

狀態：**已凍結**（契約版本 `1`，凍結日 2026-12-07）。本契約定義節點與 `outbound` 推論供應服務主動連向 Gateway 的 session、傳輸、通知、Manager 模式群組與推論反向呼叫。需求與決策（D1–D9）見[規格](../docs/requirements/outbound-sessions/spec.md)，設計理由見[介面設計](../docs/requirements/outbound-sessions/interfaces.md)。既有端點的欄位維持 [HTTP v1](http-v1.md)、[節點契約](agent-nodes-v1.md)、[Provider 契約](workbench-providers-v1.md)與 [Worker MCP v1](worker-mcp-v1.md)，本契約只新增、不改寫。

範例資料位於 [`fixtures/node-sessions/`](fixtures/node-sessions/README.md)，由 `node_sessions_test.go` 解析並檢查。OpenAPI 的新端點已全部實作並收在 [`openapi-v1.json`](openapi-v1.json) 的 `paths`（`x-corgi-planned-paths` 已清空，見[OpenAPI 狀態](#openapi-狀態)）。

## 通則

| 項目 | 規則 |
| --- | --- |
| 方向 | 只有客戶端向 Gateway 發起連線。Gateway 不保存也不使用客戶端回連位址。 |
| 驗證 | 節點用既有 node token，`outbound` 推論供應服務用 D7 核發的 Bearer token。HTTP 與 WebSocket 升級都以 `Authorization: Bearer` 傳送，拒絕重新導向，沿用 `gateway_ca_file`。其他身分的有效 token 回 `404 not_found`。 |
| 識別碼 | `session_id`、`call_id`、`credential_id` 由 Gateway 產生，格式為 [v1 識別碼](http-v1.md#通用格式與身分)。 |
| 時間 | UTC RFC 3339。 |
| 信封 | 錯誤沿用 `{"error":{"code","message"}}`。WebSocket 的關閉原因（reason）為同一個 `code` 字串。 |
| 狀態變更 | 領件、提交、工具授權、資源回報、推論接受與結果一律走 HTTP 端點並帶冪等鍵。WebSocket 與長輪詢只傳心跳與狀態通知（D1）。 |
| 狀態型通知（D2） | 每則 `state` 都是完整的最新狀態，遺失只會延遲。客戶端以最新一則為準，不依賴順序。 |
| 重連退避 | 連線失敗或 `5xx`：閒置時 `sleep = random(0, min(30, 2^n))` 秒；持有未結束的 attempt（節點）或已接受的呼叫（推論供應服務）時上限改為 2 秒，`sleep = random(0, min(2, 2^n))`，確保中斷 45 秒後仍能在租約到期前恢復（SA4）。收到 `state` 後 `n` 歸零。`429`、`503` 依 `Retry-After`，持有租約時最多等 2 秒。 |
| 容量保護 | 每個 Gateway 實例的 WebSocket 連線與掛住中的長輪詢各預設上限 10,000。超過回 `503` 並附 `Retry-After: 5`。 |
| 等待時不占資源 | WebSocket 閒置與長輪詢掛住期間不持有資料庫連線或交易。 |
| Proxy | 須允許 `Upgrade: websocket`、讀取逾時大於 60 秒、不緩衝回應。不允許升級時改用長輪詢，讀取逾時須大於 35 秒。 |

### 錯誤碼

既有錯誤碼與信封不變。下列為新增或有新語意者。

| HTTP | WebSocket 關閉碼 | `error.code` | 條件 | 客戶端動作 |
| --- | --- | --- | --- | --- |
| 409 | 4009 | `session_superseded` | 同一身分已開了較新的 session | 停止領件並結束程序，不自動重開。 |
| 409 | 4010 | `session_expired` | session 超過 `LeaseTTL` 沒有心跳，已被 Gateway 關閉 | 重開 session，用租約對帳後再領件。 |
| — | 4011 | `transport_replaced` | 同一 session 改由另一條傳輸連線 | 關閉此連線，不重連。 |
| 401 | 4001 | `unauthenticated` | 憑證無效、已撤銷或已到期 | 停止並回報部署者。 |
| — | 4400 | `invalid_request` | WebSocket 訊息不是合法 JSON、`type` 未知或欄位不合 | 關閉並重開 session。 |
| 400 | — | `invalid_request` | 欄位無效、`wait_seconds` 超出範圍、群組宣告不合 | 修正請求。 |
| 404 | — | `not_found` | session、`call_id` 或 Provider 不屬於此身分 | 依既有規則處理。 |
| 409 | — | `invalid_state` | 節點未 `register` 就開 session；Provider 不是 `outbound`；`accept` 的 session 不是持有者 | 先完成前置步驟。 |
| 409 | — | `manager_revision_conflict` | 清冊 revision 較舊，或同 revision 內容不同 | 取得最新清冊後以新 revision 重開。 |
| 409 | — | `capacity_exhausted` | `/claim` 指定的群組沒有名額，或 `worker_slot` 已有未結束的 attempt | 等候下一則 `state`。 |
| 409 | — | `idempotency_conflict` | 推論結果內容與先前不同，或呼叫已終結 | 以原內容重送，或放棄。 |
| 503 | 1013 | — | 超過容量保護 | 依 `Retry-After` 退避。 |

Gateway 關機以 `1001` 關閉 WebSocket，客戶端依重連退避處理。`4001`、`4009`、`4010`、`4011`、`4400` 為本契約保留的應用程式關閉碼。

## Session 與傳輸

| 對象 | 路徑前綴 | 驗證 |
| --- | --- | --- |
| 節點（Manager 模式、Worker 模式、內建節點） | `/v1/nodes/{node_id}` | node token |
| 推論供應服務 | `/v1/model-providers/{provider_id}` | Provider token（`outbound`） |

| 方法與路徑（接在前綴後） | 用途 | 成功回應 |
| --- | --- | --- |
| `POST /sessions` | 開 session，使同一身分較舊的 session 失效 | `200 SessionOpened` |
| `GET /sessions/{session_id}/stream` | WebSocket 升級，子協定 `corgi.session.v1` | `101` |
| `POST /sessions/{session_id}/poll` | 長輪詢 | `200 state` |
| `DELETE /sessions/{session_id}` | 關閉 session，不改變租約 | `204` |

### 開 session

節點請求：`{"protocol_version":1,"client_name":"worker-mcp","client_version":"1.4.0","transport_fallbacks":0}`。`client_name`、`client_version` 為 1–64 字元的顯示用字串，`transport_fallbacks` 為客戶端自前次 session 起切換傳輸的次數（指標用）。`protocol_version` 不是 `1` 回 `400 invalid_request`。推論供應服務另帶清冊欄位，見[推論供應反向呼叫](#推論供應反向呼叫)。

`SessionOpened`：

```json
{
  "session_id": "sess-7Yq2",
  "epoch": 4,
  "transports": {
    "websocket": "/v1/nodes/notes-team/sessions/sess-7Yq2/stream",
    "long_poll": "/v1/nodes/notes-team/sessions/sess-7Yq2/poll"
  },
  "heartbeat_interval_seconds": 10,
  "lease_ttl_seconds": 60,
  "poll_wait_max_seconds": 25,
  "model_call_timeout_seconds": 300
}
```

- `epoch` 對同一身分單調遞增。`transports` 路徑為部署根之後的路徑，客戶端沿用自己的 `gateway_url` 前綴。
- 新 session 開啟時，舊 session 立即失效：舊 WebSocket 以 `4009` 關閉，舊長輪詢回 `409 session_superseded`，舊 session 之後的任何請求同樣回 `409 session_superseded`。
- session 超過 `lease_ttl_seconds` 沒有心跳即關閉，之後的請求回 `409 session_expired`。已關閉超過 10 分鐘的 session 回 `404 not_found`。
- `DELETE` 後該 session 的請求回 `404 not_found`。

### WebSocket

升級請求帶 `Sec-WebSocket-Protocol: corgi.session.v1`。所有訊息為 JSON 文字框，帶 `type`。

| 方向 | `type` | 內容與時機 |
| --- | --- | --- |
| 客戶端 → Gateway | `heartbeat` | 每 `heartbeat_interval_seconds` 一次，或本機狀態改變時立即送出。帶正整數 `seq`（同一連線內遞增）與該對象的心跳內容。 |
| Gateway → 客戶端 | `state` | 回覆心跳時 `ack` 為該 `seq`；主動通知時 `ack` 為 `null`。 |

- Gateway 每 20 秒送 ping；客戶端 45 秒內沒收到任何訊息或 pong 就關閉並重連。
- Gateway 每條連線單一寫出 goroutine，寫出逾時 10 秒，逾時關閉連線。訊息上限 1 MiB。
- 同一 session 同時只有一條有效傳輸。新傳輸連上時，舊 WebSocket 以 `4011` 關閉，舊長輪詢立即回應 `wake_reason: "replaced"`。

### 長輪詢

請求為心跳內容加 `wait_seconds`（整數 1–60，省略為 25）。Gateway 先處理心跳，再決定立即回應或掛住。回應一律 `200`，內容與 WebSocket `state` 相同（不含 `type`、`ack`）。客戶端收到後立即送下一個長輪詢。

Gateway 實際等待 `min(wait_seconds, poll_wait_max_seconds, lease_ttl_seconds ÷ 2 − 5)` 秒，逾時以 `wake_reason: "timeout"` 回應。`LeaseTTL` 預設 60 秒（D5），故預設最長 25 秒。

### 傳輸選擇與備援（D1）

1. 開 session 後先嘗試 WebSocket。
2. 升級回應不是 `101`：`401` 停止；`409` 依錯誤碼處理；其他狀態（如 Proxy 的 400、403、426、502）立即改用長輪詢。
3. WebSocket 已建立，但 5 分鐘內異常中斷 3 次且其間沒收到 `state`，改用長輪詢。
4. 長輪詢期間每 30 分鐘（加隨機抖動）重試 WebSocket，成功後長輪詢自然被取代。
5. 傳輸切換不改變 `session_id`、`epoch` 與租約。

## 節點 session

### 心跳內容

即既有 [`/heartbeat`](http-v1.md#執行節點) 請求的全部欄位（`draining`、`leases`、`ready_model_ids`、`ready_models`、`agent_resource_capabilities`），Manager 模式與 Worker 模式另可帶 `worker_pools`。心跳是對 `/heartbeat` 的等價替代：Gateway 在 session 上處理心跳時執行同一個交易。

### `state`

| 欄位 | 說明 |
| --- | --- |
| `type`、`ack` | 僅 WebSocket。 |
| `agent` | 既有 `NodeStatus`，Manager 模式另含 `worker_pools`（每筆 `pool_id`、`model`、`capacity`、`busy`）。 |
| `assignments` | 既有 Assignment 陣列，含 `cancel_requested` 的精簡取消格式。Manager 模式的 Assignment 另有 `worker_pool`、`worker_slot`、`worker_model`。 |
| `heartbeat_interval_seconds`、`lease_ttl_seconds` | 以 Gateway 實際值為準。 |
| `work_available` | 布林。為 `true` 表示可能有可領的任務（提示，領件可能得到 `204`）。 |
| `session` | `session_id`、`epoch`、`transport`（`websocket`、`long_poll`）、`wake_reason`。 |

### `wake_reason`（節點）

| 值 | 觸發 |
| --- | --- |
| `heartbeat` | 回覆客戶端心跳（WebSocket 的 `ack` 回覆，或長輪詢因條件成立而立即回應）。 |
| `timeout` | 長輪詢等待逾時，沒有事件。 |
| `work` | 任務入列、重新入列（回收、恢復 `waiting_input`、重試），且範圍、能力與群組模型相符。`work_available` 為 `true`。 |
| `lease` | 取消、租約撤銷、模型版本取消，持有該 attempt 的節點收到，對應 assignment 為 `cancel_requested: true`。 |
| `policy` | 節點被停用、停派、範圍或能力變更。 |
| `replaced` | 同一 session 的傳輸被另一條取代（只出現在被取代的長輪詢）。 |

長輪詢在下列任一條件成立時立即回應，否則掛住：任一 assignment 為 `cancel_requested`；請求的 `leases` 與 Gateway 端的 assignments 不一致；節點被停派、停用或範圍縮小；上次回應後收過 `work_available` 通知。

通知使用 PostgreSQL `NOTIFY`，在寫入交易內送出，提交後才發布；各實例以一條 LISTEN 連線接收，斷線自動重連。客戶端有空名額時，距上次領件超過 25 秒也呼叫一次 `/claim` 以修正遺失的通知。

### 處理順序

1. 驗證 token、節點與 `session_id` 的 `epoch`。
2. 執行與 `/heartbeat` 相同的交易（更新 `last_heartbeat_at`、續租 `leases`、套用 `draining`、能力與群組宣告），提交後釋放資料庫連線。
3. WebSocket 一律立即回 `state`；長輪詢依上節條件決定。
4. 收到通知時以唯讀查詢組出 `state` 送出。

## Manager 模式

### 管理端設定

`POST /v1/admin/nodes` 與 `PUT /v1/admin/nodes/{node_id}` 接受 `kind: "manager"`、`mode: "self_managed"`、`model_route: "external"`，`capacity` 為 1–64，其餘限制與外部 Worker 相同（單一 `project_ids` 項目、非空 `workspace_ids`）。外部 `worker` 維持 `capacity: 1`。

公司 Agent 在 `model_route: "external"` 時可設定 `external_models`（識別碼陣列，至多 16 項）。省略或空陣列代表不限模型；有值時只派給宣告其中任一模型的群組。

### 群組宣告

`register` 與心跳（含 session 心跳）可帶 `worker_pools`，每筆：

| 欄位 | 規則 |
| --- | --- |
| `pool_id` | 識別碼，同一節點內唯一。 |
| `host_type` | 選用，顯示用，如 `claude_code`、`codex`。 |
| `model` | 識別碼。省略代表不限模型的群組。 |
| `capacity` | 1–64 的整數。 |

- 各群組 `capacity` 加總不得超過管理端設定的節點容量，超過回 `400 invalid_request`。
- 群組數上限 16。省略 `worker_pools`：Manager 視為單一不限模型群組（`pool_id: "default"`、容量為節點容量），Worker 模式視為單一容量 1 的不限模型群組。
- 心跳可改變群組。縮減時，執行中的 attempt 繼續到結束，新領件依新容量限制。心跳省略 `worker_pools` 沿用原宣告。
- 名額共同管理（D3）：Gateway 依「該群組未結束的 attempt 數」判斷是否還能派工；Manager 指定實際的 `worker_slot`（`0` 至 `capacity − 1`）。兩者不一致時以較嚴格者為準。

### 領件

`/claim` 新增選用的 `worker_pool` 與 `worker_slot`，須成對提供：

```json
{"request_id":"claim-claude-0-118","worker_pool":"claude","worker_slot":0}
```

| 情況 | 結果 |
| --- | --- |
| 群組不存在、`worker_slot` 不在 `0…capacity−1`、只提供其中一欄 | `400 invalid_request` |
| 群組沒有名額，或該 `worker_slot` 已有未結束的 attempt | `409 capacity_exhausted` |
| 沒有符合範圍、能力與 `external_models` 的任務 | `204` |
| 成功 | `200 {"assignment":Assignment}`，Assignment 增加 `worker_pool`、`worker_slot`、`worker_model`（群組未宣告模型時省略）。 |

`request_id` 的冪等規則不變；重送原 `request_id` 回原 assignment。未帶這兩欄的 `/claim` 沿用舊行為，只適用於容量 1 的節點與 `default` 群組。Gateway 在 attempt 記錄 `worker_pool`、`worker_slot`、`worker_model`，管理台任務 attempt 以相同欄位顯示。

### 管理端節點投影

`GET /v1/admin/nodes` 的節點物件（單一節點沒有 GET 路由）新增下列欄位，命名與 Provider 一致（1.0.1 補充，純新增）：

| 欄位 | 內容 |
| --- | --- |
| `connection_state` | `connected`（有未關閉且未過期的 session）或 `disconnected`。只用舊 `/heartbeat` 的節點為 `disconnected`，在線與否仍看既有 `status`。 |
| `transport` | `websocket`、`long_poll` 或 `null`。 |
| `last_seen_at` | session 最後活動時間（RFC 3339）或 `null`。 |
| `session_epoch` | 目前 session 的 epoch 或 `null`。 |
| `worker_pools` | 宣告的群組，每筆 `pool_id`、`host_type`、`model`、`capacity`、`busy`（未結束的 attempt 數）。未宣告時為 Gateway 推定的單一群組。 |

任務明細的每個 attempt 帶 `worker_pool`、`worker_slot`、`worker_model`，未記錄時為 `null`。

## 推論供應反向呼叫

### Provider 設定與憑證

`PUT /v1/admin/workbench/providers/{provider_id}` 對 `kind: "mcp_manager"` 新增 `connection_mode`：`inbound`（預設，省略即此值，行為不變）或 `outbound`。`outbound` 的 `endpoint` 須省略或為空字串，Gateway 不做背景同步，只接受推論供應服務開 session。`connection_mode` 建立後不可變更（`409 version_conflict`）。

Provider 回應新增：`connection_mode`、`connection_state`（`connected`、`disconnected`）、`transport`、`last_seen_at`、`session_epoch`。`inbound` Provider 的 `connection_state` 為 `disconnected`、其餘三欄為 `null`。

| 方法與路徑 | 動作 | 請求與回應 |
| --- | --- | --- |
| `POST /v1/admin/workbench/providers/{provider_id}/credentials` | `provider.settings.write` | 請求 `{"credential_type":"bearer"}`（可省略），回 `201 ProviderCredential`，含只出現一次的 `token`。`mtls` 為保留值，回 `400 invalid_request`（D7）。僅 `outbound` Provider 可核發，否則 `409 invalid_state`。 |
| `POST …/credentials/{credential_id}/rotate` | `provider.settings.write` | 請求 `{"overlap_seconds":3600}`（0–604800，省略為 3600），回 `201 ProviderCredential`（新 token），回應附 `previous_expires_at`。舊 token 在重疊期限到期後失效。 |
| `DELETE …/credentials/{credential_id}` | `provider.settings.write` | 撤銷，回 `204`。使用中的 session 收到 `4001` 或 `401`。 |

`ProviderCredential`：`{"credential_id","credential_type":"bearer","token","created_at","expires_at":null}`。Gateway 只保存雜湊與 `credential_type`、可為空的 `mtls_fingerprint`（預留）。

### Session 與心跳

開 session 請求在節點的共通欄位外增加：

```json
{"protocol_version":1,"client_name":"manager.py","client_version":"2.0.0","transport_fallbacks":0,
 "manager_id":"boreal","revision":2,"models":["summary-v1"],"max_workers":4,"busy_workers":0}
```

清冊驗證與 `corgi/models/list` 相同：`manager_id` 須等於 Provider ID；較舊 revision 或同 revision 內容不同回 `409 manager_revision_conflict`；`max_workers` 為正整數，`busy_workers` 介於 `0` 與 `max_workers`。成功即視為一次同步成功，更新 `last_sync_success_at`、`manager_revision`、`max_workers`、`busy_workers`。清冊變更時遞增 revision 並重開 session；`max_workers` 變更沿用原 revision，在心跳帶上。

心跳內容：`{"revision":2,"max_workers":4,"busy_workers":1,"free_slots":3}`。`revision` 與 session 的清冊不同回 `409 manager_revision_conflict`。

Provider 的 `state`：

| 欄位 | 說明 |
| --- | --- |
| `available_until` | 最後一次心跳時間 + 60 秒。session 關閉或過期但仍在此時間內，新推論立即得到 `not_sent`；超過此時間模型自清冊下架，`/model` 回 `403 policy_denied`，未結束的工作走既有取消流程，與 `inbound` 清冊失效相同。撤銷憑證立即下架。下架後以同一 `request_id` 重送或長推論輪詢，政策檢查先於收據回放，回 `403 policy_denied`；收據維持原終態（例如 `unknown`），不重送上游。 |
| `offers` | 待接受的呼叫陣列，每筆只含 `call_id` 與 `deadline`。**不含推論正文。** |
| `session` | 同節點，`wake_reason` 為下表之一。 |

| `wake_reason`（Provider） | 觸發 |
| --- | --- |
| `heartbeat`、`timeout`、`replaced` | 同節點。 |
| `call` | 有新的或重新提供的呼叫。 |
| `policy` | Provider 被停用、模型清冊被停用或憑證將到期。 |

### 提供、接受、結果（D2）

| 方法與路徑 | 請求 | 回應 |
| --- | --- | --- |
| `POST /v1/model-providers/{provider_id}/calls/{call_id}/accept` | `{"session_id"}` | `200 {"call_id","method":"corgi/models/chat","params":{…},"deadline"}`。同一 session 重送回相同內容；其他 session 回 `409 invalid_state`；已被取消、終結或逾 5 秒未接受而重回佇列者回 `409 invalid_state`。 |
| `POST /v1/model-providers/{provider_id}/calls/{call_id}/result` | `{"session_id","result":{…}}` 或 `{"session_id","error":{"code"}}` | `200 {"call_id","status"}` |

- `params` 與現行 `corgi/models/chat` 相同（`manager_id`、`revision`、`request`），`result` 與現行結果物件相同（`manager_id`、`revision`、`response`）。
- 名額共同管理（D3）：Gateway 每次最多提供 `min(free_slots, max_workers − Gateway 記錄的進行中數)` 筆。服務仍可用 `not_sent` 拒絕。
- 結果重送：同內容回原狀態；內容不同或呼叫已終結回 `409 idempotency_conflict`。`session_id` 須為接受該呼叫的 session，否則 `409 invalid_state`。

`error.code` 與收據對應：

| `error.code` | 服務的保證 | Gateway 收據（`status`） | 備援 |
| --- | --- | --- | --- |
| `not_sent` | 沒有聯絡上游（名額已滿、模型或 revision 不符） | `not_sent` | 可走備援路由 |
| `upstream_failed` | 上游回覆確定的錯誤 | `failed` | 不重送 |
| `unknown` | 逾時、連線中斷或回覆無法驗證 | `unknown` | 保留對帳，不重送上游 |

### 呼叫狀態

| 狀態 | 轉換 |
| --- | --- |
| `queued` | →`offered`（提供）；→`not_sent`（2 秒內沒有名額，或截止時間到）。 |
| `offered` | →`accepted`（`accept`）；→`queued`（5 秒未接受，重新提供）。 |
| `accepted` | →`succeeded`、`failed`、`not_sent`、`unknown`（`result`）；→`unknown`（截止時間到、session 被取代或過期）。 |

`succeeded`、`failed`、`unknown`、`not_sent` 為終態。截止時間 = 建立呼叫的時間 + `GATEWAY_MODEL_CALL_TIMEOUT`，以 `deadline` 告知服務，服務對上游的逾時取 `deadline − 現在 − 5 秒`。`accepted` 之前的任何失敗都是 `not_sent`（尚未交付正文）。呼叫正文在終結後清空，中繼資料保留 7 天（D8）。

## 推論期限與長推論（D6、D9）

| 項目 | 規則 |
| --- | --- |
| 設定 | `GATEWAY_MODEL_CALL_TIMEOUT`，單位秒，預設 300，範圍 10–3600。套用到 `openai_compatible`、`inbound` 與 `outbound`。 |
| 告知節點 | `register` 與開 session 的回應帶 `model_call_timeout_seconds`。`node_direct` 以此值作為直連上游的逾時。 |
| 長推論 | `POST /v1/nodes/{node_id}/attempts/{attempt_id}/model` 帶請求標頭 `X-Gateway-Model-Wait: 1`：Gateway 最多等 25 秒，未完成回 `202 {"request_id","status":"pending","retry_after_seconds":1}`。節點以完全相同的內容與 `request_id` 重送繼續等；完成後回原本的 `200`。重送打到其他實例時，透過 `NOTIFY` 取得結果。 |
| 舊客戶端 | 未帶標頭時同步等待，期限為 `min(GATEWAY_MODEL_CALL_TIMEOUT, 60 秒)`；進行中的重送回 `409 model_request_pending`。 |
| 失敗 | 超過 `GATEWAY_MODEL_CALL_TIMEOUT` 仍無結果，沿用既有 `unknown` 對帳，回 `502 model_provider_failed`。上游只呼叫一次。 |

`X-Gateway-Model-Wait` 值只接受 `1`，其他值回 `400 invalid_request`。`202` 不扣額度也不建立新收據，只回報既有請求的處理中狀態。

## 資料與遷移

遷移號碼由 OS01 保留。所有遷移只新增資料表或欄位，可重複執行，舊版 Gateway 讀寫不受影響。

| 遷移 | 負責任務 | 內容 |
| --- | --- | --- |
| `035.sql` | OS03 | `gateway_node_sessions`（`node_id` 主鍵、`session_id`、`epoch`、`protocol_version`、`transport`、`client_name`、`client_version`、`opened_at`、`last_seen_at`、`closed_at`） |
| `036.sql` | OS07 | 節點 `worker_pools`；attempt 的 `worker_pool`、`worker_slot`、`worker_model`；公司 Agent 的 `external_models`；放寬外部 `manager` 節點的容量檢查 |
| `037.sql` | OS09 | Provider `connection_mode`；`gateway_provider_credentials`（`credential_type` 預留 `mtls`、`token_hash`、可為空的 `mtls_fingerprint`、到期、撤銷）；`gateway_model_provider_sessions`；`gateway_model_provider_calls`（`call_id`、`provider_id`、`attempt_id`、`request_id`、`state`、`session_id`、`epoch`、`request_ciphertext`、`result_ciphertext`、`error_code`、`deadline`、各狀態時間） |

## 相依與授權

Go 端 WebSocket 使用 `github.com/coder/websocket` **v1.8.13**（ISC 授權，`go.mod` 要求 Go 1.19，相容本專案 Go 1.23）。`go.sum` 已鎖定雜湊，`go mod verify` 通過。Python 推論供應服務使用 `websockets` 套件，未安裝時只用長輪詢。升級此相依須走下節變更流程。

## 相容與變更流程

### 相容規則

- 客戶端以 `POST /sessions` 是否回 `404`（路由不存在）判斷 Gateway 是否支援；不支援時退回既有 `/heartbeat` 與輪詢，記錄一次警告。
- Gateway 繼續完整支援 `/heartbeat`、`/claim`、同步 `/model` 與 `inbound` 推論供應服務。新舊方式可在同一節點的不同程序之間切換，但同時只能有一個程序持有該節點憑證。
- 新增的請求欄位皆為選用，省略時行為與舊版相同。接收端對本契約列出的訊息拒絕未知欄位的請求（`400 invalid_request`），對 Gateway 回應與 `state` 則客戶端須忽略未知欄位，以便後續擴充。
- 既有 `ErrorCode` 列舉不變；本契約新增的錯誤碼在 OpenAPI 另以 `SessionErrorCode` 描述，實作任務將其併入。

### OpenAPI 狀態

`TestOpenAPIV1MatchesRoutes` 要求 `paths` 與已註冊路由一致。本契約的端點都已實作並收在 `paths`；`openapi-v1.json` 頂層的 `x-corgi-planned-paths` 目前為空。若日後新增端點先於實作，可暫記於 `x-corgi-planned-paths`（結構同 `paths`）與 `x-corgi-planned-changes`（既有端點的欄位變更）；實作任務註冊路由時，須同時把對應項目從 `x-corgi-planned-paths` 移入 `paths`，`node_sessions_test.go` 確保每個端點只存在其中一處。

### 變更流程

1. 本契約與 `interfaces.md` 已凍結。任何變更先由實作任務以 `hc send` 向 PM 提出，說明原因、影響的任務與相容性。
2. 只有 OS01 寫入本契約、fixture 與 OpenAPI。PM 核可後由 OS01 修改，更新下表並重跑 `go test -race -count=1 ./contracts/...`。
3. 相容的新增（新選用欄位、新 `wake_reason`、新錯誤碼）遞增次版號；不相容的變更（刪改欄位、改語意、改關閉碼）須新版本 `v2` 與雙軌期，不在 v1 內修改。
4. 變更不得改動已保留的遷移號碼 035–037 的負責任務。

| 版本 | 日期 | 內容 |
| --- | --- | --- |
| 1.0.3 | 2026-12-07 | 持有租約時重連退避上限 2 秒（OS12 outage_45s 實測：30 秒上限超過租約餘量 5–15 秒）。 |
| 1.0.2 | 2026-12-07 | 釐清 `available_until` 到期後的行為（OS09 判斷 3）；outbound `result` 本文上限 2 MiB，與 inbound 相同。 |
| 1.0.1 | 2026-12-07 | 管理端節點投影新增 `connection_state`、`transport`、`last_seen_at`、`session_epoch`、`worker_pools`，attempt 帶 `worker_pool`、`worker_slot`、`worker_model`（純新增）。 |
| 1.0 | 2026-12-07 | S0 契約凍結。凍結時補定義：關閉碼 `4400`／`1013`、`/claim` 的群組錯誤對應、Provider 憑證端點的請求與回應、`overlap_seconds`、`202` 的標頭規則。 |
