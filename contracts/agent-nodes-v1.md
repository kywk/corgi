# Corgi 執行節點 v1 擴充契約

本契約定義執行節點的模型路由與額度交易。現行 Gateway 路由與欄位以 [HTTP v1](http-v1.md) 及 [OpenAPI](openapi-v1.json) 為準。互動式外部 Agent 的介面見 [Worker MCP v1](worker-mcp-v1.md)。

## 角色與模型路由

Gateway 管理 Project 政策、排程、席位、租約、工具授權與受管模型額度。Manager 以確定性 runtime 管理租約並呼叫同程序的 Worker。獨立 Worker 以自己的節點身分領件並管理其執行。兩者使用各自的 node ID 和 token，主動連 Gateway，可獨立啟停。一組憑證同時交由一個程序使用。共用實體資源時沿用 `pool_id` 的席位規則。

| `kind` | `mode` | `model_route` | 可領取的任務與模型出口 |
| --- | --- | --- | --- |
| `manager` 或 `worker` | `managed` | `gateway` | Gateway 呼叫 Agent 指定的受管模型，逐次計量。 |
| `manager` 或 `worker` | `managed` | `node_direct` | 領取含模型的任務，由節點呼叫部署綁定的 provider，Gateway 逐次放行與計量。 |
| `manager` 或 `worker` | `self_managed` | `none` | 沿用既有 `self_managed` 節點行為，領取未指定受管模型的任務。 |
| `worker` | `self_managed` | `external` | 領取未指定受管模型的任務。互動 Agent 使用自己的模型，Gateway 無法逐次計量。 |

superadmin為公司 Agent 指定 `model_route`。路由有 `gateway`、`node_direct` 與 `external`，三者都必填 `provider_id` 與 `model_id`：`gateway` 和 `node_direct` 另需正整數 `model_requests`；`external` 的 `provider_id` 指向外部 MCP AI Manager Provider、`model_id` 為其宣告的模型，`model_requests` 為 `0`，外部 Worker 群組須以 `provider_id`、`model` 宣告相同組合。Gateway 依任務快照配對派工，以 `worker_provider_id` 和 `worker_model` 記錄實際領件群組。送件與 A2A 透過 Agent ID 取得授權及設定快照。Gateway 依快照中的路由、Project／Workspace 範圍、能力、工具、就緒模型、席位及額度決定派工。受管任務的 attempt 綁定快照中的模型出口及派工時的模型設定版本。備援目標必須由superadmin在同一模型版本、Project 與出口內配置。缺少相符就緒模型時維持排隊，沿用 `model_not_ready`。若範圍、能力或路由無任何相符節點，沿用 `no_eligible_node`。[HTTP 公司 Agent 契約](http-v1.md#公司-agent-目錄與-project-agent) · [受管模型備援](http-v1.md#受管模型備援)

## Gateway 配置與報到

Rudy Sandbox 專用 Worker 由獨立領件路徑取件。真實測試站模式須同時註冊 `rudy.sandbox` 與 `rudy.sandbox.test-site`。測試站工單的目的地與憑證由 Gateway 管理。 [隔離試跑與 Worker 契約](rudy-sandbox-v1.md#worker)

- `superadmin` 可在 `POST /v1/admin/nodes` 提供 `model_route`。省略時，`managed` 對應 `gateway`，`self_managed` 對應 `none`。`node_direct` 與 `external` 必須明確設定，並用新 node ID 與 token 啟用。`PUT /v1/admin/nodes/{node_id}` 對這兩種身分保留原路由，變更 `kind`、`mode` 或 `model_route` 回 `409 invalid_state`。`managed` 與 `self_managed` 節點可更新 `kind` 或 `mode`，由 `mode` 決定路由。
- 外部節點的管理請求須設定 `capacity: 1` 及恰好一筆 `projects`（`{workspace_id,project_id}`），Project 須屬於該 Workspace。明確配置 `external` 即為 `superadmin` 對該範圍的允許。`PUT` 省略 `projects` 時沿用原範圍。Gateway 在主動或指定接單、續租、授權及提交成果時核對該範圍與現行政策。縮小範圍使不再符合的 attempt 進入取消，由原節點確認回收。互動操作者受信任處理核發範圍內的任務，領件沿用任務原本的使用者身分。
- `PUT /v1/admin/providers/{provider_id}/models/{model_id}` 的 `routes` 為非空陣列，可包含 `gateway`、`node_direct` 或兩者。建立時省略代表 `["gateway"]`，更新時省略沿用原值。受管模型仍須 `enabled: true` 且列於 Project 的 `model_ids` 政策，Workspace 並已獲該 Provider 授權。含 `gateway` 時使用 Provider 的 `endpoint` 與憑證設定，並須具備 Gateway 憑證才可在該路由派工。僅含 `node_direct` 時，不使用 Gateway 的上游連線。模型更新依現行版本規則取消舊版本的執行中 attempt，後續 attempt 使用新版。
- `POST /v1/nodes/{node_id}/register` 對 `node_direct` 與 `external` 要求提供 `kind` 和 `model_route`。若提供這兩欄，必須符合核發身分。`node_direct` 以 `ready_models` 回報各 Project 的就緒 model ID 陣列，每項含 `workspace_id`、`project_id`。session 心跳可更新同一欄，省略則沿用，空陣列清空。Project 必須在節點的 `projects` 內。註冊時省略 `ready_models` 等同空陣列。`node_direct` 與 `external` 只接受省略或空的 `ready_model_ids`，`external` 也只接受省略或空的 `ready_models`。報到不傳 provider 設定或憑證。
- 管理端模型回應以 `routes` 表示路由，省略即為 `["gateway"]`。從 `GET /v1/admin/nodes` 可查節點的 `model_route` 與 `ready_model_ids`，直連節點另帶 `ready_models`，節點另帶 `projects`。節點透過 `register` 回應的 `agent.model_route` 確認路由。公司 Agent 的工作 Assignment 帶有快照中的 `model_route`，取消指示使用精簡格式。

以下為直連 `assistant` 的配置。管理者先建立 Workspace `ws-notes` 與 Project `pr-notes`，建立 Provider `notes-provider` 並授權給 `ws-notes`，再允許 `notes.summarize` 能力、`assistant` 模型與 `local` 資源池。建立 `notes-summary` 公司 Agent 時指定 `provider_id: "notes-provider"`、`model_id: "assistant"`、`model_route: "node_direct"` 和 `model_requests: 2`，再將它分配給 `pr-notes`。節點報到後，消費端以 `agent_id: "notes-summary"` 送件。符合派工條件時 `/claim` 回 `200`，`assignment` 含 `model_route: "node_direct"`。[Agent 建立與分配](http-v1.md#公司-agent-目錄與-project-agent)

`POST /v1/admin/nodes`

```json
{"id":"notes-local-worker","name":"Notes local worker","kind":"worker","mode":"managed","model_route":"node_direct","pool_id":"local","capacity":1,"projects":[{"workspace_id":"ws-notes","project_id":"pr-notes"}]}
```

`PUT /v1/admin/providers/notes-provider/models/assistant`

```json
{"name":"Assistant","enabled":true,"routes":["node_direct"]}
```

`POST /v1/nodes/notes-local-worker/register`

```json
{"kind":"worker","model_route":"node_direct","capabilities":["notes.summarize"],"ready_models":[{"workspace_id":"ws-notes","project_id":"pr-notes","model_ids":["assistant"]}]}
```

不支援的欄位組合回 `400 invalid_request`，報到身分或路由與核發值不符回 `409 invalid_state`。其他 node ID 的有效 token 回 `404 not_found`。

## 常駐 session 與 Manager 模式

節點只透過主動連出的常駐 session 連線：`POST /v1/nodes/{node_id}/sessions` 開 session，以 WebSocket 為主、長輪詢為備援，心跳與狀態通知走同一個 session，領件、提交與授權仍用既有 HTTP 端點。`register` 與開 session 的回應帶 `model_call_timeout_seconds`。外部 `manager`（`self_managed`、`external`）可設定容量 1–64，於 `register` 與心跳宣告 `worker_pools`。指定模型的群組須同時填入已獲該 Workspace 授權的 MCP AI Manager Provider ID。兩欄同時省略表示不綁定模型。`/claim` 以 `worker_pool` 與 `worker_slot` 指定名額；公司 Agent 的固定 `provider_id` 與 `model_id` 指定外部 MCP AI Manager Provider 與其宣告的模型。外部 `worker` 維持容量 1。Gateway 不支援 session（開 session 回 `404`）時，節點退回既有 `/heartbeat`，行為不變。完整訊息、錯誤碼與範例見 [節點 session v1](node-sessions-v1.md)。

## 節點設定 v1

`gateway_url` 指向部署根路徑，例如 `https://gateway.example.internal/corgi`。節點移除尾斜線、保留 `/corgi`，再附加 `/v1/nodes/...`，使用 `GATEWAY_NODE_TOKEN` 的 Bearer 憑證。遠端使用 HTTPS，沿用系統的 TLS 信任根，可用 `gateway_ca_file` 載入 Gateway 的私有 CA PEM。URL 不含帳密、query 或 fragment，Gateway 呼叫拒絕重新導向。`capacity` 是本機執行上限，管理端容量另外限制實際席位。新部署明確設定 `kind` 與 `model_route`。

```json
{
  "gateway_url": "https://gateway.example.internal/corgi",
  "gateway_ca_file": "/etc/corgi/gateway-ca.pem",
  "node_id": "notes-local-worker",
  "kind": "worker",
  "model_route": "node_direct",
  "capacity": 1,
  "capabilities": ["notes.summarize"],
  "projects": [
    {
      "workspace_id": "notes",
      "project_id": "notes-project",
      "result_url": "https://notes.example.internal/results",
      "token_env": "NOTES_RESULT_TOKEN",
      "models": {
        "assistant": {
          "endpoint": "https://provider.example/v1/chat/completions",
          "model": "provider-assistant",
          "credential_env": "NOTES_PROVIDER_TOKEN"
        }
      }
    }
  ]
}
```

`projects[]` 每項以 `workspace_id` 加 `project_id` 識別，且不得重複；`projects[].models` 只用於 `node_direct`，以 `model_id` 查找完整 Chat Completions URL、供應商模型名稱及 Bearer 環境變數。節點按 Project 隔離同名模型，以有效端點與存在的憑證產生 `ready_models`，作業時以該 attempt 的 Project 和 model ID 精確查找，使用系統 TLS 信任根並拒絕重新導向。端點須使用 HTTPS，測試 fixture 可用 loopback HTTP。設定缺漏不得標記該模型就緒。`gateway` 使用既有 `ready_model_ids` 與 Gateway 模型設定。Manager 可從既有節點設定加上 `kind: "manager"`、`model_route: "gateway"` 後，以核發的 Manager 身分啟動。`tool_urls`、`mcp`、`result_url` 與 callback `token_env` 沿用[既有 runtime 配置與格式](../runtime/README.md#獨立節點)。

設定由部署者持有。任務或 Agent 無法覆寫路由、provider 設定、節點憑證、工具或結果端點。啟動以 `register` 回應中的 `agent` 及後續心跳確認報到，依回傳的 TTL 及 session 的租約續期間隔管理租約。停止時先停派新件，再停止工作並對帳已知 attempt。重啟用相同身分前須確認前一個程序已停止，重新報到後先核對舊租約再領件。

## 受管模型呼叫

接單在同一交易保留席位及整筆 `model_requests`。逐次放行時，在同一交易核對節點、目前 attempt 與 lease_version、有效期限、取消、模型版本與政策、attempt 剩餘額度，以及 Project 現行額度（已結算用量加上未回收 attempt 已放行的用量）。一次放行扣一個 attempt 額度。被拒的請求不扣額度。`gateway` 沿用 `POST /v1/nodes/{node_id}/attempts/{attempt_id}/model`，由 Gateway 在呼叫 provider 前完成同樣檢查。相同 `request_id` 與原內容重送時沿用既有回應、`model_request_pending` 或 `model_provider_failed`，不會再次呼叫 provider。

未選用分階段帳務協定的 `node_direct` 使用以下介面。兩者皆以節點 Bearer 驗證，使用 `/v1/nodes/{node_id}/attempts/{attempt_id}/model` 為路徑前綴。

| 方法與後綴 | JSON body | 200 回應 |
| --- | --- | --- |
| `POST /reserve` | `lease_version`（正整數）、`request_id`（v1 識別碼）、`request_sha256`（小寫 64 位十六進位 SHA-256） | `request_id`、`status`、`dispatch`。首次放行另有 `dispatch_before`（UTC RFC 3339）。 |
| `POST /settle` | `lease_version`、`request_id`、`status`（`succeeded`、`failed`、`unknown`） | `request_id`、`status`。 |

1. 節點準備單一非串流 Chat Completions 請求，沿用受管請求格式，注入本機綁定的供應商模型。`request_sha256` 為送出 JSON body 位元組的摘要。Gateway 只接收摘要及收據欄位，provider 憑證只放在節點送往已綁定 provider 的 Authorization 標頭。
2. Gateway 以 `(attempt_id, request_id)` 去重，在首次放行時記錄 `reserved` 並回 `dispatch: true`、`dispatch_before`（核准時的租約到期時間）。節點只在收到這份回應、尚未達時限且本地租約仍有效時送一次 provider 請求。收到取消、撤權或到期時停止新呼叫並取消執行中的請求。放行與實際送出之間若發生取消競態，已放行用量仍保留。
3. 以相同 ID 與摘要重送 `/reserve` 時，回既有狀態與 `dispatch: false`，即使原租約已停止也只查收據。沒有收到首次放行回應且連線恢復時，用原 ID 與摘要對帳。若先前交易未提交，仍可依有效租約首次放行。已提交的放行交易保留一次用量。收到 `dispatch: false` 時禁止重送 provider，包含以新 ID 重試同一個結果不明的呼叫。
4. 已收到可用結果以 `succeeded` 結算。可確認請求未送出、provider 拒絕或回覆無效時以 `failed` 結算。斷線、逾時或程序中斷而無法確認結果時以 `unknown` 結算。`/settle` 只更新原節點、attempt、lease_version 與 request ID 的收據。取消或過期後仍可結算原本已放行的呼叫。相同終態重送回原收據，不同終態回 `409 idempotency_conflict`。終態不得改寫。
5. 已知結算尚未確認時，節點用原請求重送，並在清理時先對帳再 `/finish`。回收交易將殘留的 `reserved`（Gateway 路徑為尚未確認的 `pending`）以結果未知計入，釋放 attempt 的全部預留並將已放行數加入已使用額度。`failed` 與 `unknown` 各計一次，重送 `/finish` 不重複結算。模型收據與任務結果分開，舊 attempt 即使可對帳也無法發布新結果。

單次推論期限由 Gateway 的 `GATEWAY_MODEL_CALL_TIMEOUT`（預設 300 秒，範圍 10–3600）決定，`node_direct` 節點以 `model_call_timeout_seconds` 作為直連上游的逾時。節點呼叫 `gateway` 路由的 `/model` 時可帶 `X-Gateway-Model-Wait: 1`：Gateway 最多等 25 秒，未完成回 `202 {"request_id","status":"pending","retry_after_seconds":1}`，節點以完全相同的內容與 `request_id` 重送直到取得原本的 `200`。未帶標頭的舊客戶端維持同步等待，上限為 `min(GATEWAY_MODEL_CALL_TIMEOUT, 60 秒)`，進行中的重送仍回 `409 model_request_pending`。見 [節點 session v1](node-sessions-v1.md#推論期限與長推論d6d9)。

### 受管模型帳務與路由嘗試

支援帳務的 `node_direct` runtime 在報到、心跳、領件與模型請求帶 `X-Gateway-Model-Accounting: 1`。預留另帶 `X-Gateway-Model-Binding-SHA256`，以核對核准的供應商綁定。只有回應帶有 `accounting_version: 1` 時，runtime 才使用下列分階段協定。硬上限下，直連必須使用此協定並核對綁定。

| 方法 | 行為 |
| --- | --- |
| `POST /reserve` | 沿用原 body，`request_sha256` 為套用供應商上限前的請求摘要。回 `accounting_version:1`、`route_attempt:1`、`ledger_state` 及適用的 `limits`（輸入上界、輸出上界及輸出限制欄位）。此階段 `dispatch:false`。 |
| `POST /start` | 提供 `lease_version`、`request_id`、`route_attempt:1`、套用限制後的實際送出 JSON 摘要 `request_sha256`。首次同時回 `dispatch:true`、`dispatch_before` 及 `dispatch_token`。相同請求重送只回狀態。 |
| `POST /settle` | 以原識別碼與 `route_attempt:1` 回報 `status` 及選用的 `usage`。未取得許可即可確認 `not_sent`。若已取得許可但可證明未送出，附該次的 `dispatch_token`。 |

runtime 套用核准的 `max_tokens` 或 `max_completion_tokens`，由供應商綁定限制所有可計價輸入。只有取得一次性許可且租約仍有效時才送出。供應商回應提供可驗證的 `prompt_tokens` 或 `completion_tokens` 時，分別回報為 `input_tokens`、`output_tokens`。缺少的值保持未知，無效或無法表示的供應商用量以 `usage.invalid: true` 記錄。傳輸中止或回應逾時可能已送出，保留待對帳，收到更明確的證據可用原識別碼補充。回收及再接單沿用原租約流程。

### 路由嘗試與備援協定

受管請求以 `(attempt_id, request_id)` 關聯原始請求摘要及模型請求額度。每次路由嘗試使用 `(attempt_id, request_id, route_attempt)` 識別，從 1 依序遞增。Reserve 固定該次核准的 `route_key`、價目及計費週期，Start 提交後才回一次性送出許可，Reconcile 由 `POST /settle` 接受該次結果與可取得的用量。Reserve 和 Start 重送皆讀該次嘗試的狀態，已釋放的回 `not_sent`。摘要或已綁定的路由鍵衝突回 409。先前的送出許可與 token 無法透過重送重新取得。

支援備援的直連 runtime 在第一次 `POST /reserve` 加上 `X-Gateway-Model-Fallback`，值為本次請求所需的 `chat` 或 `chat_tools`。初次 body 使用 E5 格式，會套用 `route_attempt: 1` 與 `route_key: "primary"`。Gateway 核對主綁定摘要及 Project 模型政策。符合備援配置時，回應另含 `route_key`、`route_deadline` 及按核准順序排列的 `next_route_keys`。沒有核准的後續目標時省略 `next_route_keys`。未協商備援時使用 E5 格式。

| 請求 | 備援協定增加的欄位與行為 |
| --- | --- |
| `POST /reserve` | 後續預留送出新的 `route_attempt`、核准的 `route_key` 及對應的 `X-Gateway-Model-Binding-SHA256`，沿用第一筆的邏輯 `request_sha256`。新預留必須有上一筆已釋放且明確未送出的收據，並通過同出口、順序、總時限及帳務檢查。 |
| `POST /start` | 帶該次 `route_attempt`、`route_key` 及實際送出 JSON 摘要。許可最晚可在 `dispatch_before` 前使用，以租約與共用總時限較早者為準。冷卻閘門回 `dispatch: false`、`ledger_state: "released"`、`route_failure: "model_route_cooldown"`。 |
| `POST /settle` | 帶該次 `route_attempt`、`route_key`。若已有許可且傳輸證明 DNS／TCP 建立失敗，送出 `status: "not_sent"`、`route_failure: "provider_connect_failed"` 及該次 `dispatch_token`。回應帶同一組路由識別碼。 |

節點收到釋放確認後，才在 `next_route_keys` 依順序選取已部署且有本機憑證的目標。總時限適用整個邏輯請求，連線故障、部分發送或失去送出許可回應時，節點依證據回報 `not_sent` 或保留待對帳。可能已送出的請求維持原嘗試與週期。直連備援沿用原節點及 Project 設定，端點、供應商名稱和憑證由本機持有。[備援政策與冷卻](http-v1.md#受管模型備援)

### 直連範例與錯誤

以下 provider 請求範例以單行 UTF-8 編碼且省略結尾換行，摘要用於第一筆 `/reserve`。

```json
{"model":"provider-assistant","messages":[{"role":"user","content":"fixture"}],"stream":false,"store":false}
```

`POST /v1/nodes/notes-local-worker/attempts/attempt-1/model/reserve`

```json
{"lease_version":1,"request_id":"model-1","request_sha256":"1d98edd0d0e9369a4ae5a77034d90d3d8c905a0561fa9fcaba28cfd522f8bfa8"}
```

```json
{"request_id":"model-1","status":"reserved","dispatch":true,"dispatch_before":"2026-11-30T05:00:30Z"}
```

`POST /v1/nodes/notes-local-worker/attempts/attempt-1/model/settle`

```json
{"lease_version":1,"request_id":"model-1","status":"unknown"}
```

```json
{"request_id":"model-1","status":"unknown"}
```

再次送出同一 `/reserve` 回 `{"request_id":"model-1","status":"unknown","dispatch":false}`。同一 ID 更改摘要回 `409 idempotency_conflict`。不屬於該節點的 attempt 或未放行的結算 ID 回 `404 not_found`。錯用模型路徑或模型政策遭撤銷回 `403 policy_denied`。租約版本不符，或用過期、已取消的租約申請新放行回 `409 stale_lease`。新放行超過任一額度時回 HTTP 409。

```json
{"error":{"code":"model_budget_exhausted","message":"Model request budget exhausted"}}
```

用 `node_id`、`attempt_id`、`request_id`、`model_route` 與結果碼關聯放行及結算的稽核紀錄。provider 錯誤以去識別的錯誤碼回報，回應、稽核、日誌與結果不得包含憑證、Authorization 標頭或原始 provider 錯誤本文。

## 直連故障與契約案例

直連故障時先讓故障節點進入 `draining`，完成原 attempt 對帳。若 Gateway 達不到 provider，相關模型維持 `node_direct` 路由，待合格節點就緒再派工。使用 Gateway 模型路由的既有節點照常領取符合原配置的任務。

| 驗收 | 正例 | 反例 |
| --- | --- | --- |
| A2 | 先確認 Gateway 無法連 fixture provider，僅開 `node_direct`。用已分配 Agent ID 送件，核對一次 provider 呼叫、同一 attempt 的模型收據，以及原使用者可讀的 `result_ref`。更換節點後，原請求重送仍回原任務，同一 Agent 可接受新工作。Gateway 掛於子路徑時，`gateway_url` 須包含該前綴。 | 移除該 Project 的就緒模型，claim 回 204、任務排隊。復原就緒後若 provider 中斷，對帳為 `unknown` 或 `failed`，Gateway 無 provider 呼叫。另一個 Project 的同名模型無法使任務就緒。 |
| A3 | `gateway` 路由的節點用 `/model` 完成任務且重送不再次呼叫 provider。直連 attempt 預留兩次，`succeeded` 一次、`unknown` 一次，重送後回收仍只增加兩次已使用額度。 | 兩條路徑對使用者取消後的新呼叫回 `409 stale_lease`，超出額度回 `409 model_budget_exhausted`。更換直連摘要回 `409 idempotency_conflict`。直連 provider 失敗時可關聯收據，回應及紀錄不含憑證。 |
| A5 | `manager/gateway` 與 `worker/node_direct` 各以獨立 ID、token 及設定報到。停止其中一個，另一個繼續心跳。重啟以原身分完成對帳再領件，兩者皆由節點主動連出。 | 用 Manager token 呼叫 Worker 的節點路徑回 `404 not_found`。以 Worker 的 token 提報 `kind: "manager"` 回 `409 invalid_state`。`/corgi` 路徑誤寫、TLS 未信任或憑證失效時皆無法完成報到。 |

## 完成執行

以節點 Bearer 呼叫 `POST /v1/nodes/{nodeId}/attempts/{attemptId}/finish`。從 claim 回應的 `assignment` 取出 `attemptId` 和 `version`。依 [OpenAPI](openapi-v1.json) 傳送 JSON，結構化成果直接放在 `output`。成功回應包含 `taskId`、新版本、狀態及 `receipt`，只有 `completed` 有簽章回條。版本不符、已完成或租約過期回 409。

## 子案消費端工具

受管節點從領件的 `consumer_tools` 讀取這次宣告。自訂 Worker 僅可對清單內的名稱請求消費端操作，不能藉此取得 Corgi grant、租約或執行權。完成當次回收後以原租約版本提交以下本文。

```json
{"version":1,"status":"input-required","output":{"toolCall":{"toolCallId":"lookup-1","name":"lookup","arguments":{"id":"example"}}}}
```

同一任務不得重用呼叫 ID。未宣告回 403 `tool_not_allowed`，重複呼叫衝突回 409 `tool_result_conflict`。消費端以 [HTTP v1 的工具回填](http-v1.md#消費端工具)回覆。下一次領件從 `resume_input.toolResult` 讀取結果。結果由消費端陳述，不能取代執行回條。參數及結果不得攜帶秘密。見[自訂 Worker 範例](../runtime/README.md)。
