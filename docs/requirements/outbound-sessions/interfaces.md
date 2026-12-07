# 對外常駐連線介面設計

**狀態：已凍結（契約版本 1，2026-12-07）。** 本文件是設計說明；可實作的正式契約為 [節點 session v1](../../../contracts/node-sessions-v1.md)（session、傳輸、Manager 模式、推論供應反向呼叫與推論期限），範例資料見 [fixtures](../../../contracts/fixtures/node-sessions/README.md)，OpenAPI 的新端點已全部實作並移入 [`openapi-v1.json`](../../../contracts/openapi-v1.json) 的 `paths`（`x-corgi-planned-paths` 為空）。兩者不一致時以契約與 fixture 為準；凍結時補定義的項目（關閉碼 `4400`／`1013`、`/claim` 群組錯誤對應、憑證端點請求與回應、`202` 標頭規則）只寫在契約中。

| 項目 | 內容 |
| --- | --- |
| 版本 | 契約 1.0.3（2026-12-07）；本文件已與 1.0.1–1.0.3 的補充對齊，見下節。版本紀錄在契約的「變更流程」。 |
| 相依 | Go 端 `github.com/coder/websocket` v1.8.13（ISC 授權），已寫入 `go.mod`／`go.sum`。 |
| 遷移號碼 | 035（OS03）、036（OS07）、037（OS09）已保留。 |

### 變更流程

1. 實作任務發現需要變更時，先以 `hc send` 向 PM 提出原因、影響的任務與相容性，不得自行修改本文件、契約、fixture 或 OpenAPI。
2. PM 核可後只由 OS01 修改，並重跑 `go test -race -count=1 ./contracts/...`。
3. 相容的新增（選用欄位、`wake_reason`、錯誤碼）遞增次版號；不相容的變更須新版本 `v2` 與雙軌期。
4. 已決議的 D1–D9 不在此流程內調整，須由 PM 重新決議。

### 與契約 1.0.1–1.0.3 的補充對齊

下列補充以契約為準，本文件各章節已同步修正：

| 契約版本 | 補充 | 對應章節 |
| --- | --- | --- |
| 1.0.1 | `GET /v1/admin/nodes` 的節點物件新增 `connection_state`、`transport`、`last_seen_at`、`session_epoch`、`worker_pools`（含 `busy`）；任務明細的 attempt 帶 `worker_pool`、`worker_slot`、`worker_model`。 | Manager 模式 |
| 1.0.2 | `available_until` 到期後的行為；outbound `result` 本文上限 2 MiB（與 inbound 相同）。 | 推論供應反向呼叫 |
| 1.0.3 | 持有未結束的 attempt 或已接受的呼叫時，重連退避上限 2 秒（閒置維持 30 秒）。 | 共通規則 |

本文件下列章節為原設計草案，保留作為設計理由。凍結後，session、傳輸與 Manager 模式寫入 `contracts/node-sessions-v1.md`；推論供應服務寫入 [Provider 契約](../../../contracts/workbench-providers-v1.md)的新章節；推論期限寫入 [節點契約](../../../contracts/agent-nodes-v1.md#受管模型呼叫)。需求與決策編號見[規格](spec.md)。

## 共通規則

| 項目 | 規則 |
| --- | --- |
| 方向 | 只有客戶端向 Gateway 發起連線。Gateway 不保存也不使用客戶端的回連位址。 |
| 驗證 | 節點使用既有 node token；`outbound` 推論供應服務使用 D7 核發的 token。HTTP 請求與 WebSocket 升級請求都以 `Authorization: Bearer` 傳送，拒絕重新導向，沿用 `gateway_ca_file`。 |
| 識別碼 | `session_id`、`call_id` 採 [v1 識別碼格式](../../../contracts/http-v1.md#通用格式與身分)，由 Gateway 產生。 |
| 時間 | 長輪詢等待上限 `poll_wait_max_seconds` 預設 25。Gateway 實際等待 `min(wait_seconds, poll_wait_max_seconds, LeaseTTL ÷ 2 − 5)`。所有時間為 UTC RFC 3339。 |
| 狀態變更 | 領件、提交、工具授權、資源回報、推論接受與結果一律走既有或新增的 HTTP 端點，帶冪等鍵。WebSocket 和長輪詢只傳遞心跳與狀態通知（D1）。 |
| 重連退避 | 連線失敗或 `5xx`：從 1 秒開始加倍，採完全隨機抖動。閒置時上限 30 秒（`sleep = random(0, min(30, 2^n))`）；持有未結束的 attempt（節點）或已接受的呼叫（推論供應服務）時上限改為 2 秒（`random(0, min(2, 2^n))`），確保中斷 45 秒後仍能在租約到期前恢復（契約 1.0.3）。收到狀態訊息後歸零。`429`、`503` 依 `Retry-After`，持有租約時最多等 2 秒。 |
| 容量保護 | 每個 Gateway 實例設定 WebSocket 連線數與掛住中的長輪詢上限（預設各 10,000）。超過時回 `503` 並附 `Retry-After: 5`。 |
| 等待時的資源 | WebSocket 閒置與長輪詢掛住期間都不得持有資料庫連線或交易。 |
| Proxy 要求 | 反向代理須允許 `Upgrade: websocket`，讀取逾時大於 60 秒，而且不緩衝回應。不允許升級時，客戶端改用長輪詢，此時讀取逾時須大於 35 秒。 |

### 新增錯誤碼

既有錯誤碼與信封維持不變。

| HTTP／WebSocket 關閉碼 | `error.code` | 條件 | 客戶端動作 |
| --- | --- | --- | --- |
| 409／4009 | `session_superseded` | 同一身分已開了較新的 session | 停止領件並結束程序。不自動重開，避免兩個程序互搶。 |
| 409／4010 | `session_expired` | session 超過 `LeaseTTL` 沒有心跳，已被 Gateway 關閉 | 重開 session，用租約對帳後再領件。 |
| —／4011 | `transport_replaced` | 同一 session 改由另一條傳輸連線 | 關閉此連線，不重連。 |
| 401／4001 | `unauthenticated` | 憑證無效或已撤銷 | 停止並回報部署者。 |
| 404 | `not_found` | session 或 `call_id` 不屬於此身分 | 依既有規則處理。 |
| 409 | `invalid_state` | 節點未 `register` 就開 session，或 Provider 不是 `outbound` | 先完成前置步驟。 |

## Session 與傳輸

節點與推論供應服務使用同一套 session 機制，差別只在路徑前綴與訊息內容。

| 對象 | 路徑前綴 |
| --- | --- |
| 節點（Manager 模式、Worker 模式、內建節點） | `/v1/nodes/{node_id}` |
| 推論供應服務 | `/v1/model-providers/{provider_id}` |

| 方法與路徑（接在前綴後） | 用途 |
| --- | --- |
| `POST /sessions` | 開 session，回傳 `session_id`、`epoch`、兩種傳輸的路徑與時間參數。讓較舊的 session 失效。 |
| `GET /sessions/{session_id}/stream` | WebSocket 升級，子協定 `corgi.session.v1`。 |
| `POST /sessions/{session_id}/poll` | 長輪詢。 |
| `DELETE /sessions/{session_id}` | 關閉 session，不改變租約，回 `204`。 |

開 session 的回應範例：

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

### WebSocket 訊息

所有訊息為 JSON 文字框，帶 `type`。

| 方向 | `type` | 內容與時機 |
| --- | --- | --- |
| 客戶端 → Gateway | `heartbeat` | 每 `heartbeat_interval_seconds` 一次，或本機狀態改變時立即送出。帶遞增的 `seq` 與該對象的心跳內容（見下兩節）。 |
| Gateway → 客戶端 | `state` | 回覆心跳時帶 `ack: <seq>`；主動通知時 `ack` 為 `null` 並帶 `wake_reason`。內容與長輪詢回應相同。 |

- Gateway 每 20 秒送一次 WebSocket ping。客戶端 45 秒內沒收到任何訊息或 pong，就關閉並重連。
- Gateway 每條連線使用單一寫出 goroutine，寫出逾時 10 秒，逾時就關閉連線。
- 同一 session 同時只有一條有效傳輸。新傳輸連上時，舊 WebSocket 以 `4011` 關閉，舊長輪詢立即回應 `wake_reason: "replaced"`。

### 長輪詢

請求是對象的心跳內容加上 `wait_seconds`（1–60）。Gateway 先處理心跳，再依下節條件決定立即回應或掛住。回應一律為 `200`，內容等同 WebSocket 的 `state` 訊息（不含 `type`、`ack`）。客戶端收到後立即送出下一個長輪詢。

### 傳輸選擇與備援（D1）

1. 開 session 後先嘗試 WebSocket。
2. 升級回應不是 `101` 時：`401` 停止；`409` 依錯誤碼處理；其他狀態（例如 Proxy 回的 400、403、426、502）立即改用長輪詢。
3. WebSocket 已建立，但 5 分鐘內異常中斷 3 次且其間沒收到 `state` 時，改用長輪詢。
4. 長輪詢期間每 30 分鐘（加隨機抖動）重試一次 WebSocket；成功後長輪詢自然被取代。
5. 傳輸切換不改變 `session_id`、`epoch` 與租約。

## 節點 session

### 心跳內容

即既有 `/heartbeat` 請求的全部欄位（`draining`、`leases`、`agent_resource_capabilities`、`ready_models` 等），Manager 模式另加 `worker_pools`（見下節）。

`state` 範例（Manager 模式）：

```json
{
  "type": "state",
  "ack": 12,
  "agent": {
    "node_id": "notes-team", "kind": "manager", "mode": "self_managed", "model_route": "external", "status": "busy",
    "worker_pools": [
      {"pool_id": "claude", "model": "claude-opus-5-5", "capacity": 3, "busy": 3},
      {"pool_id": "codex", "model": "gpt-6.2-sol", "capacity": 2, "busy": 1}
    ]
  },
  "assignments": [{"attempt_id": "attempt-1", "lease_version": 3, "task_id": "task-1", "worker_pool": "claude", "worker_slot": 0, "expires_at": "2026-12-08T03:01:00Z", "cancel_requested": false}],
  "heartbeat_interval_seconds": 10,
  "lease_ttl_seconds": 60,
  "work_available": true,
  "session": {"session_id": "sess-7Yq2", "epoch": 4, "transport": "websocket", "wake_reason": "work"}
}
```

### Gateway 處理順序

1. 驗證 token、節點與 `session_id` 的 `epoch`。
2. 執行與 `/heartbeat` 相同的交易：更新 `last_heartbeat_at`、續租 `leases`、套用 `draining`、能力與群組宣告。交易提交後釋放連線。
3. WebSocket 一律立即回 `state`。長輪詢在下列任一條件成立時立即回應，否則掛住：
   - 任一 assignment 為 `cancel_requested`；
   - 請求的 `leases` 與 Gateway 端的 assignments 不一致；
   - 節點被停派、停用或範圍縮小；
   - 該 session 上次回應後收過 `work_available` 通知。
4. 收到通知時，以唯讀查詢組出 `state` 並送出（WebSocket）或回應（長輪詢）。`wake_reason` 為 `heartbeat`、`timeout`、`work`、`lease`、`policy`、`replaced` 其中之一。

### 通知來源

| 事件 | 寫入交易 | 通知對象 |
| --- | --- | --- |
| 任務入列、重新入列（回收、恢復 `waiting_input`、重試） | 任務／attempt 交易 | 範圍、能力與群組模型相符的節點，設 `work_available` |
| 取消、租約撤銷、模型版本取消 | 取消交易 | 持有該 attempt 的節點 |
| 節點停用、停派、範圍或能力變更 | 節點管理交易 | 該節點 |
| 新 session 開啟 | session 交易 | 舊 session，以 `session_superseded` 結束 |

通知使用 PostgreSQL `NOTIFY`，在寫入交易內送出，提交後才發布。各實例以一條 LISTEN 連線接收，斷線自動重連。`work_available` 只是提示：客戶端對有空名額的群組呼叫 `/claim`，可能得到 `204`。為修正遺失的通知，客戶端在有空名額時，距上次領件超過 25 秒也會呼叫一次 `/claim`。

## Manager 模式

### 管理端設定

`POST /v1/admin/nodes` 接受 `kind: "manager"`、`mode: "self_managed"`、`model_route: "external"`，`capacity` 為 1–64，其餘限制與外部 Worker 相同（單一 Project、非空 `workspace_ids`）。外部 `worker` 仍限定 `capacity: 1`。

公司 Agent 在 `model_route: "external"` 時可設定 `external_models`（字串陣列）。省略或空陣列代表不限模型；有值時只派給宣告其中任一模型的群組。

### 群組宣告

`register` 與心跳加入 `worker_pools`。Worker 模式可宣告一個 `capacity: 1` 的群組，讓有 `external_models` 的 Agent 也能派給它；不宣告時視為一個不限模型的群組。

```json
{"kind":"manager","model_route":"external","capabilities":["notes.summarize"],
 "worker_pools":[{"pool_id":"claude","host_type":"claude_code","model":"claude-opus-5-5","capacity":3},
                 {"pool_id":"codex","host_type":"codex","model":"gpt-6.2-sol","capacity":2}]}
```

| 規則 | 內容 |
| --- | --- |
| 容量 | 各群組 `capacity` 加總不得超過管理端設定的節點容量，超過回 `400 invalid_request`。 |
| 變更 | 心跳可改變群組。縮減時，執行中的 attempt 繼續到結束，新領件依新容量限制。 |
| 共同管理（D3） | Gateway 依「該群組未結束的 attempt 數」判斷是否還能派工；Manager 指定實際的 `worker_slot`。兩者不一致時以較嚴格者為準。 |

### 領件

`/claim` 增加 `worker_pool` 與 `worker_slot`：

```json
{"request_id":"claim-claude-0-118","worker_pool":"claude","worker_slot":0}
```

`GET /v1/admin/nodes` 的節點物件新增 `connection_state`、`transport`、`last_seen_at`、`session_epoch` 與 `worker_pools`（每筆含 `busy`，即未結束的 attempt 數），命名與 Provider 一致；任務明細的每個 attempt 帶 `worker_pool`、`worker_slot`、`worker_model`，未記錄時為 `null`（契約 1.0.1）。

Gateway 核對：群組存在、該群組還有名額、該 `worker_slot` 沒有未結束的 attempt、任務 Agent 的 `external_models` 與群組模型相符，以及既有的所有派工條件。Assignment 增加 `worker_pool`、`worker_slot`、`worker_model`，attempt 也記錄這三個欄位供追查。

## 常駐服務

`cmd/worker-mcp` 新增兩個子命令，常駐模式為預設部署方式（D4）。舊的無子命令模式保留單件工作階段行為，用於相容與除錯（OS-11）。

| 子命令 | 執行者 | 行為 |
| --- | --- | --- |
| `worker-mcp serve -config node.json` | launchd／systemd 常駐 | 持有節點 session 與 journal。每個空的 Worker 名額各自領件，領到後建立該 attempt 專屬的 attach socket 並啟動對應群組的宿主指令，監看子程序。 |
| `worker-mcp attach` | Agent 宿主的 stdio MCP 設定 | 讀取環境變數 `CORGI_WORKER_ATTACH`，雙向轉送 stdio 與 socket，不持有任何憑證。 |

### 設定新增欄位

```json
{
  "kind": "manager",
  "transport": {"prefer": "websocket"},
  "worker_pools": [
    {
      "pool_id": "claude",
      "model": "claude-opus-5-5",
      "capacity": 3,
      "host": {
        "type": "claude_code",
        "command": ["claude", "-p", "--plugin-dir", "/opt/corgi/plugins/worker", "使用 corgi-worker Skill 處理一件 Corgi 任務"],
        "working_dir": "/srv/corgi/work",
        "env_allowlist": ["PATH", "HOME", "ANTHROPIC_API_KEY"],
        "max_runtime_seconds": 3600,
        "stop_grace_seconds": 30
      }
    }
  ]
}
```

- Worker 模式設定 `kind: "worker"` 與一個 `capacity: 1` 的群組。
- `command` 是 argv 陣列，不經 shell 解析；任務內容不得改變指令或參數。
- 每個 Worker 名額使用獨立的工作目錄 `working_dir/<pool_id>-<slot>`，避免互相干擾。
- 子程序只繼承 `env_allowlist` 列出的環境變數，再加上 `CORGI_WORKER_ATTACH`。節點 token 與 callback 憑證不會傳給子程序。
- attach socket 位於 `state_dir/attach/<attempt_id>.sock`，權限 `0600`，子程序結束後刪除。一個 socket 只服務一個 attempt。
- journal 改為以 attempt 為單位保存，以支援同時多個 attempt。

### attach 模式下的 MCP 工具

工具名稱與參數和 [Worker MCP v1](../../../contracts/worker-mcp-v1.md#工具輸入與輸出)相同，Skill 的任務流程不需要修改。

| 工具 | attach 模式的差異 |
| --- | --- |
| `corgi_worker_check_in` | 立即回 `ready`。資源能力仍依宿主宣告協商，由常駐服務代為與 Gateway 核對。 |
| `corgi_worker_claim` | 回傳常駐服務已領到、綁定在此 socket 的 assignment；重複呼叫回原 assignment。 |
| `corgi_worker_status`、`call_tool`、`resources_loaded`、`finish` | 由常駐服務以同一租約處理，語意不變。 |

### 子程序監看與回收

| 情況 | 常駐服務的處理 |
| --- | --- |
| 子程序正常結束且已 `finish` | 刪除 socket，釋放名額。 |
| 子程序結束但沒有 `finish` | 確認沒有進行中的領域工具呼叫後提交 `failed`；有結果未明的工具呼叫時，保留 `tool_outcome_unknown` 收據再提交 `failed`。 |
| 收到取消 | `status` 回 `cancelling`，等候 `stop_grace_seconds`；仍未結束就對整個程序群組送 SIGTERM，再送 SIGKILL。確認程序群組已結束後，以 `cancelled`、`reclaimed: true` 回覆。 |
| 超過 `max_runtime_seconds` | 同取消流程，提交 `failed`。 |
| 常駐服務重啟 | 依 journal 對帳每個舊租約。舊子程序若仍存在，依取消流程終止，不重新執行舊工作。 |

常駐服務能直接確認子程序群組已結束，比現行「MCP 連線中止」更能證明外部動作已停止，符合 [Worker MCP v1 的回收條件](../../../contracts/worker-mcp-v1.md#一次領件與回收)。

## 推論供應反向呼叫

### Provider 設定

`PUT /v1/admin/workbench/providers/{provider_id}` 對 `kind: "mcp_manager"` 新增 `connection_mode`。

| 值 | 行為 |
| --- | --- |
| `inbound`（預設，省略即此值） | 現行契約：Gateway 連到 `endpoint`，背景同步清冊。 |
| `outbound` | `endpoint` 須省略或為空字串。Gateway 不做背景同步，只接受推論供應服務開 session。 |

| 方法與路徑 | 動作 | 說明 |
| --- | --- | --- |
| `POST /v1/admin/workbench/providers/{provider_id}/credentials` | `provider.settings.write` | 核發 token，只在此回應出現一次。請求可帶 `credential_type`，本版只接受 `bearer`；`mtls` 為保留值，回 `400 invalid_request`（D7）。 |
| `POST /v1/admin/workbench/providers/{provider_id}/credentials/{credential_id}/rotate` | `provider.settings.write` | 核發新 token，舊 token 保留到設定的重疊期限。 |
| `DELETE /v1/admin/workbench/providers/{provider_id}/credentials/{credential_id}` | `provider.settings.write` | 撤銷。使用中的 session 收到 `4001` 或 `401`。 |

Provider 回應新增 `connection_mode`、`connection_state`（`connected`、`disconnected`）、`transport`、`last_seen_at`、`session_epoch`。

### Session 與心跳

開 session 的請求：

```json
{"protocol_version":1,"manager_id":"boreal","revision":2,"models":["summary-v1"],"max_workers":4,"busy_workers":0}
```

清冊驗證與 `corgi/models/list` 相同：`manager_id` 須等於 Provider ID；較舊的 revision，或同 revision 但內容不同，回 `409 manager_revision_conflict`。成功即視為一次同步成功，更新 `last_sync_success_at`、`manager_revision`、`max_workers`、`busy_workers`。清冊變更時遞增 revision 並重開 session；`max_workers` 變更沿用原 revision，在心跳帶上即可。

心跳內容為 `{"revision","max_workers","busy_workers","free_slots"}`。`state` 內容：

```json
{
  "type": "state",
  "ack": null,
  "available_until": "2026-12-08T03:01:25Z",
  "offers": [{"call_id": "call-Q8f1", "deadline": "2026-12-08T03:05:00Z"}],
  "session": {"session_id": "msess-2", "epoch": 7, "transport": "websocket", "wake_reason": "call"}
}
```

`available_until` = 最後一次心跳時間 + 60 秒。session 關閉或過期但仍在此時間內，新推論立即得到 `not_sent`；超過此時間，模型自清冊下架，`/model` 回 `403 policy_denied`，未結束的工作走既有取消流程，與 `inbound` 清冊失效相同。撤銷憑證立即下架。下架後以同一 `request_id` 重送或長推論輪詢，政策檢查先於收據回放，回 `403 policy_denied`；收據維持原終態（例如 `unknown`），不重送上游（契約 1.0.2）。

### 提供、接受、結果（D2）

| 方法與路徑 | 請求 | 回應 |
| --- | --- | --- |
| `POST /v1/model-providers/{provider_id}/calls/{call_id}/accept` | `{"session_id"}` | `200 {"call_id","method":"corgi/models/chat","params":{…},"deadline"}`。同一 session 重送回相同內容；其他 session 回 `409 invalid_state`。 |
| `POST /v1/model-providers/{provider_id}/calls/{call_id}/result` | `{"session_id","result":{…}}` 或 `{"session_id","error":{"code"}}` | `200 {"call_id","status"}` |

- `offers` 只含識別與期限，推論正文只在 `accept` 回應中傳送。
- `params` 與現行 `corgi/models/chat` 相同（`manager_id`、`revision`、`request`），`result` 與現行結果物件相同（`manager_id`、`revision`、`response`），推論供應服務可沿用既有處理函式。
- 名額共同管理（D3）：Gateway 每次最多提供 `min(free_slots, max_workers − Gateway 記錄的進行中數)` 筆。推論供應服務仍可用 `not_sent` 拒絕。
- 結果重送：同內容回原狀態；內容不同或呼叫已終結回 `409 idempotency_conflict`。`result` 本文上限 2 MiB，與 `inbound` 相同（契約 1.0.2）。

| `error.code` | 推論供應服務的保證 | Gateway 收據 |
| --- | --- | --- |
| `not_sent` | 沒有聯絡上游，例如名額已滿、模型或 revision 不符 | `not_sent`，可走備援路由 |
| `upstream_failed` | 上游回覆了確定的錯誤 | `failed` |
| `unknown` | 逾時、連線中斷或回覆無法驗證 | `unknown` |

### 呼叫狀態

```
queued ──提供──▶ offered ──accept──▶ accepted ──result──▶ succeeded | failed | unknown | not_sent
  │                │                    │
  │                └─5 秒未接受─▶ queued  └─截止時間到、session 被取代或過期─▶ unknown
  └─2 秒內沒有名額或截止時間到─▶ not_sent
```

截止時間 = 建立呼叫的時間 + `GATEWAY_MODEL_CALL_TIMEOUT`，以 `deadline` 告知推論供應服務。服務對上游的逾時取 `deadline − 現在 − 5 秒`。

## 推論期限與長推論（D6、D9）

| 項目 | 規則 |
| --- | --- |
| 設定 | `GATEWAY_MODEL_CALL_TIMEOUT`，單位秒，預設 300，範圍 10–3600。套用到 `openai_compatible`、`inbound` 與 `outbound` 推論供應服務。Gateway 呼叫模型的 HTTP 逾時改用此值。 |
| 告知節點 | 開 session 與 `register` 的回應帶 `model_call_timeout_seconds`。`node_direct` 節點以此值作為直連上游的逾時。 |
| 長推論 | 節點呼叫 `POST /v1/nodes/{node_id}/attempts/{attempt_id}/model` 時帶 `X-Gateway-Model-Wait: 1`。Gateway 最多等 25 秒；未完成就回 `202 {"request_id","status":"pending","retry_after_seconds":1}`。節點以完全相同的內容與 `request_id` 重送，繼續等待；完成後回原本的 `200` 結果。重送打到其他 Gateway 實例時，透過 `NOTIFY` 取得結果。 |
| 舊客戶端 | 未帶標頭時維持同步等待，實際期限為 `min(GATEWAY_MODEL_CALL_TIMEOUT, 60 秒)`；進行中的重送仍回 `409 model_request_pending`。 |

## 資料與遷移

遷移號碼由 OS01 保留，避免平行分支衝突。所有遷移只新增資料表或欄位，可以重複執行，舊版 Gateway 讀寫不受影響。

| 遷移 | 負責任務 | 內容 |
| --- | --- | --- |
| `035.sql` | OS03 | `gateway_node_sessions`（`node_id` 主鍵、`session_id`、`epoch`、`protocol_version`、`transport`、`client_name`、`client_version`、`opened_at`、`last_seen_at`、`closed_at`） |
| `036.sql` | OS07 | 節點 `worker_pools`；attempt 的 `worker_pool`、`worker_slot`、`worker_model`；公司 Agent 的 `external_models`；放寬外部 `manager` 節點的容量檢查 |
| `037.sql` | OS09 | Provider `connection_mode`；`gateway_provider_credentials`（`credential_type` 預留 `mtls`、`token_hash`、可為空的 `mtls_fingerprint`、到期、撤銷）；`gateway_model_provider_sessions`；`gateway_model_provider_calls`（`call_id`、`provider_id`、`attempt_id`、`request_id`、`state`、`session_id`、`epoch`、`request_ciphertext`、`result_ciphertext`、`error_code`、`deadline`、各狀態時間） |

呼叫正文在終結後清空，中繼資料保留 7 天（D8）。

## 指標

| 指標 | 型別 | 標籤 |
| --- | --- | --- |
| `gateway_sessions_active` | gauge | `kind`（`node`、`model_provider`）、`transport` |
| `gateway_poll_waiters` | gauge | `kind` |
| `gateway_session_wake_total` | counter | `kind`、`reason` |
| `gateway_wake_latency_seconds` | histogram | `kind`、`transport`（從寫入交易提交到訊息送出） |
| `gateway_session_superseded_total` | counter | `kind` |
| `gateway_transport_fallback_total` | counter | `kind`（由客戶端在開 session 時回報前次切換次數） |
| `gateway_notify_listener_up` | gauge | 無 |
| `gateway_worker_pool_slots` | gauge | `node_id`、`pool_id`、`state`（`capacity`、`busy`） |
| `gateway_model_provider_calls_total` | counter | `status` |

## 版本與相容

- 客戶端以 `POST /sessions` 是否回 `404`（路由不存在）判斷 Gateway 是否支援。不支援時退回既有 `/heartbeat` 與輪詢，記錄一次警告。
- Gateway 繼續完整支援 `/heartbeat`、`/claim`、同步 `/model` 與 `inbound` 推論供應服務。新舊方式可在同一節點的不同程序之間切換，但同時只能有一個程序持有該節點憑證（沿用[節點契約](../../../contracts/agent-nodes-v1.md#角色與模型路由)）。
- 推論供應服務沒有安裝 `websockets` 套件時只用長輪詢，功能相同。
