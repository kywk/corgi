# Corgi HTTP v1

機器可讀的 [OpenAPI 3.1 規格](openapi-v1.json)逐一記載 Go 註冊的 v1 操作、身分驗證、請求與回應。執行 `go test ./contracts` 可驗證路由覆蓋。Go `ServeMux` 的 HEAD 請求沿用 GET handler 的狀態與標頭，並省略回應本文。

節點直連與外部 Worker 的後續欄位及介面見[執行節點 v1 擴充契約](agent-nodes-v1.md)。

獨立服務與自治宿主共用此契約。Go module 為 `github.com/whippet/corgi`，套件為 `gateway`。獨立服務入口為 `go run ./cmd/gateway`，預設監聽 `127.0.0.1:8080`。它以 `GATEWAY_DATABASE_URL` 連線至宿主管理的 PostgreSQL 並於啟動套用遷移，以 `GATEWAY_ADMIN_TOKEN` 初始化平台管理身分，以 `GATEWAY_ENCRYPTION_KEY`（base64 編碼的 32 bytes）保護模型憑證。重啟需保留資料庫與加密金鑰。自治宿主可呼叫 `gateway.Open(ctx, gateway.Config{DatabaseURL: dsn, AdminToken: token, EncryptionKey: key})`，掛載 `app.Handler()` 並在關閉時呼叫 `app.Close()`。兩個模式使用相同持久層。

## 通用格式與身分

路徑皆位於 `/v1`。有 JSON body 的請求使用 `Content-Type: application/json`，大小上限為 1 MiB。識別碼為 1–128 個 ASCII 字元，由英數起首，可含英數、點、底線、冒號及連字號。時間使用 UTC RFC 3339。錯誤形狀為 `{"error":{"code":"not_found","message":"Resource not found"}}`，自動化依 `code` 判定。列舉回應使用具名陣列，空清單為 `[]`。

| 身分 | 憑證／授權 |
| --- | --- |
| 消費端後端 | `Authorization: Bearer <project_key>` 取得 Project 及 Workspace 授權，`X-Gateway-User-ID` 傳遞宿主已驗證的使用者。每次請求都須有使用者。任務及外部資源租約限原使用者。 |
| 平台管理者 | Bootstrap Bearer 或管理 session。僅平台管理者可建立 Project、設定資源上限、管理節點及模型、管理公司 Agent 目錄與 Workspace 分配。 |
| Project 管理者 | 獨立的 `project_admin` Bearer，限所屬 Project。啟用政策受平台上限約束，Agent 可自訂欄位受 Workspace 分配的委派設定約束。 |
| 執行節點 | `Authorization: Bearer <node_token>` 綁定唯一 node_id。其他節點或其他角色不能使用此憑證租用席位。 |
| 宿主內嵌 | `Config.Identity` 為 `gateway.IdentityProvider`，型別為 `func(*http.Request) (gateway.Identity, error)`。由宿主驗證後填入 `Role Role`、`ProjectID string`、`WorkspaceIDs []string`、`UserID string`。空身分表示本次未識別，錯誤回 401。節點使用獨立憑證。 |

失效、撤銷或缺少憑證回 401 `unauthenticated`。有效身分使用其他角色的入口回 403 `forbidden`。已驗證身分查詢其他使用者、Workspace、Project 或節點的資源回 404 `not_found`。啟用政策不允許的能力、工具或模型回 403 `policy_denied`。無效欄位回 400 `invalid_request`。冪等內容不符回 409 `idempotency_conflict`。狀態不符回 409 `invalid_state`。過期或版本錯誤回 409 `stale_lease`。

## 消費端

| 方法與路徑 | Body／參數 | 成功回應 |
| --- | --- | --- |
| `GET /agents?workspace_id=…` | 必填一個 `workspace_id` | 200 `{"agents":[{"id":"notes-summary","name":"筆記摘要"}]}` |
| `POST /tasks` | `workspace_id`, `agent_id`, `input` (JSON), `idempotency_key` | 202 `{"task_id":"…"}` |
| `GET /tasks/{id}` | | 200 Task |
| `POST /tasks/{id}/cancel` | 空 body 或 `{}` | 200 Task |
| `POST /tasks/{id}/resume` | `input` (JSON), `idempotency_key` | 202 `{"task_id":"…"}` |
| `POST /tool-grants/{id}/consume` | `arguments` (JSON) | 200 ToolGrant |

探索清單只列出該 Project 和 Workspace 已獲配、已啟用且符合現行 Project 政策與模型路由設定的公司 Agent，每筆只有 `id` 和 `name`。以 `id` 作為送件的 `agent_id`。送件到未獲配、已撤銷或已停用的 Agent 回 404 `not_found`，Project 政策或模型設定不符回 403 `policy_denied`。

送件僅接受表列的四個 JSON 欄位。舊送件格式、額外欄位與查詢參數回 400 `invalid_request`。Gateway 解析所選 Agent 的能力、路由、模型、額度、工具、Harness、Skill 與費率，並保存生效快照。`input` 依宿主與 Agent 的業務契約處理。排程仍依 Project 政策、節點就緒、額度與席位判斷。

Task 包含 `task_id`, `project_id`, `workspace_id`, `user_id`, `capability`, `status`, `policy_version`, `created_at`, `updated_at`，以及適用時的 `agent_id`、`reason_code`、`result_ref`、`attempt`。既有任務可由原使用者按 `task_id` 查詢，歷史回應可省略 `agent_id`。Attempt 包含 `attempt_id`, `node_id`, `lease_version`, `expires_at`。結果參照為宿主定義的識別碼。狀態為 `queued`, `running`, `waiting_input`, `cancelling`, `succeeded`, `failed`, `cancelled`。固定排隊原因包含 `no_eligible_node`, `capacity_exhausted`, `project_concurrency_exhausted`, `model_not_ready`, `model_budget_exhausted`。固定終止／等待原因包含 `cancelled`, `policy_revoked`, `lease_expired`, `execution_failed`, `input_required`。

Task 建立冪等範圍為 Project，續行為 Task。授權有效時，以相同使用者、Workspace、Agent、鍵及 JSON 內容重送會回原 `task_id`。JSON 物件鍵順序無關。等待輸入時已回收原席位，續行會安排新 attempt 並沿用原任務的快照。每次實際執行以 `attempt_id` 與 `lease_version` 辨識。只有原任務使用者可讀結果參照。

```http
POST /v1/tasks
Authorization: Bearer gw_project_example
X-Gateway-User-ID: user-1
Content-Type: application/json

{"workspace_id":"qa","agent_id":"notes-summary","input":{"text":"請摘要這則筆記。"},"idempotency_key":"notes-1"}
```

成功回 202 `{"task_id":"task-…"}`。以同一 Project key 替換使用者讀取此任務回 404。以同一使用者及冪等鍵修改輸入回 409。暫無符合資格的執行節點時，任務保留在佇列。

## 節點與租約

管理者先於 `POST /admin/nodes` 建立節點並交付專用 token。所有方法皆為 POST，路徑以 `/nodes/{node_id}` 開頭。

| 後綴 | JSON body | 成功回應 |
| --- | --- | --- |
| `/register` | 選用 `capabilities`、`ready_model_ids`（string[]，省略時清空）與 `draining`（bool，預設 `false`） | 200 NodeHeartbeat |
| `/heartbeat` | 空 body，或包含選用的 `draining`、`ready_model_ids`、`leases`（`{attempt_id,lease_version}` 陣列） | 200 NodeHeartbeat |
| `/claim` | `request_id` (穩定的冪等識別碼), optional `task_id` | 200 `{"assignment":Assignment}` 或 204 |
| `/attempts/{attempt_id}/tool-grants` | `lease_version`, `call_id`, `tool_id`, `arguments` (JSON) | 200 ToolGrant |
| `/attempts/{attempt_id}/model` | `lease_version`, `request_id`, `request` (OpenAI-compatible Chat Completions JSON；Gateway 決定 model 且只支援非串流) | 200 供應商的 JSON 回應 |
| `/attempts/{attempt_id}/finish` | `lease_version`, `status` (`succeeded`, `failed`, `waiting_input`, `cancelled`), `reclaimed` (須為 true), optional `result_ref` | 200 Task |

NodeHeartbeat 為 `{"agent":NodeStatus,"assignments":[Assignment],"heartbeat_interval_seconds":10,"lease_ttl_seconds":30}`，間隔以伺服器實際回傳為準。執行中的 Assignment 包含 `task_id`, `attempt_id`, `lease_version`, `expires_at`, `project_id`, `workspace_id`, `user_id`, `capability`, `input`, `background`, `tools`, `policy_version` 與 `cancel_requested:false`，以及適用時的 `resume_input`, `prior_result_ref`, `model_id`, `model_requests`, `model_route`。公司 Agent 的工作另帶 `agent_id`，以及快照中的非空 `harness`、`domain_instructions` 和 `skills`。

節點以 attempt ID 保存本地執行與回收狀態並對帳。`register` 與 `heartbeat` 會回傳未回收的 assignment。需續租時送回目前正在管理的 leases。取消、授權撤銷或逾時後，該筆 assignment 只包含 `task_id`, `attempt_id`, `lease_version`, `expires_at`, `cancel_requested:true` 與 `reason_code`。節點應停止工作及釋放程序後，以原 attempt/version 回 `cancelled`、`reclaimed:true`。

NodeStatus 包含 `node_id`, `name`, `kind`（`manager` 或 `worker`）, `mode`（`managed` 或 `self_managed`）, `pool_id`, `capabilities`, `ready_model_ids`, `status`（`online`, `busy`, `draining`, `offline`）, `available_slots`, `last_heartbeat_at`（未報到時為 null），以及適用時的 `model_route`。管理端另可查詢節點的設定與狀態。[執行節點擴充契約](agent-nodes-v1.md#gateway-配置與報到)

省略 `task_id` 時，Gateway 依入列順序挑選符合 Workspace、政策、能力、模型路由與就緒、模型請求額度及實體／Project 席位的任務。資源池須同時符合提交快照與現行政策。指定 `task_id` 時，候選限該任務，套用相同的授權、就緒與席位檢查。宿主後端驗證其呼叫者與 Workspace，依該身分可領的隊列選擇候選，再以自己的節點憑證接單。指定任務不可派、超出節點範圍或無法查到時都回 204。節點憑證由宿主後端保管，MCP token 由宿主驗證。

```json
{"request_id":"host-claim-1","task_id":"task-example"}
```

同一節點的 `request_id` 綁定首次有效請求所指定的 `task_id` 或省略模式。收到 204 後可用相同參數再次輪詢。換成其他 `task_id`、新增或移除 `task_id` 都回 409 `idempotency_conflict`。已成功接單的相同請求在租約有效期間回原 assignment，租約結束後回 409 `stale_lease`。

遷移 `003` 將既有接單收據保留為省略 `task_id` 的模式。同一資料庫上的 Gateway 實例一起升級後即可使用指定接單。

重連及心跳維持原 lease_version。過期結果拒絕，該席位只能以原已指派節點及租約確認回收。相同 finish 重送可拿原回應。節點只在停止工作及回收資源後回報終態，取消中的租約只接受取消確認。

ToolGrant 包含 `grant_id`, `project_id`, `workspace_id`, `user_id`, `task_id`, `attempt_id`, `tool_id`, `expires_at`。同一 attempt 及 call_id 配相同工具與參數時回原 grant，內容不同回 409。已撤權、已取消、租約過期或尚未授權的工具不簽發。節點依其部署設定選擇受信任的工具執行端，工作輸入不提供工具回呼網址。領域後端使用自己的 Project key 與受信任的使用者身分，送相同 arguments 至 consume，並核對回傳的工具及領域權限後執行。Grant 單次消費，重用回 409 `invalid_state`。Gateway 只保存參數摘要，領域後端負責其寫入冪等。

```json
{"lease_version":1,"call_id":"read-1","tool_id":"records.read","arguments":{"record_id":"synthetic-1"}}
```

上述請求在該 attempt 快照及現行政策皆允許 `records.read` 時回 200。改為未授權的 `records.write` 回 403，使用新 attempt 的版本替舊 attempt 提交結果回 409。模型請求由 Gateway 使用設定的憑證送出；每次實際放行最多佔一個額度，同 request_id 不重送供應商。達上限回 409 `model_budget_exhausted`。只有宣告模型就緒的 managed 節點可接需要 Gateway 計量的任務。

模型額度單位是一次供應商請求。每個 attempt 預留 `model_requests`，已放行的請求包含供應商失敗，皆在回收時結算一次並釋放未使用的預留。供應商失敗回 502 `model_provider_failed`，進行中相同請求回 409 `model_request_pending`。模型設定更新以新版本提供給後續 attempt，現有該模型 attempt 走取消與回收。模型請求支援單一非串流 completion 與 function tool 宣告，工具實際執行走授權流程。

## 外部資源租約

消費端可為領域程序占用相同的實體席位。路徑以 `/resources/leases` 開頭。每筆回傳 `lease_id`, `project_id`, `workspace_id`, `user_id`, `node_id`, `lease_version`, `status` (`active`, `cancelling`, `released`), `expires_at`。

| 方法與後綴 | Body | 成功回應 |
| --- | --- | --- |
| POST 集合 | `workspace_id`, `node_id`, `idempotency_key` | 201 Lease |
| GET `/{id}` | | 200 Lease |
| POST `/{id}/renew` | `lease_version` | 200 Lease |
| POST `/{id}/release` | `lease_version`, `reclaimed:true` | 200 Lease |

節點資格依 Project 授權池、節點授權與健康狀態檢查，也計入 Project 併行額度。無席位回 409 `capacity_exhausted`。過期先標記 cancelling，宿主須確認領域程序回收後才釋出。

## 管理登入與設定

同源瀏覽器可用 `POST /admin/session` 與 `{"admin_token":"…"}` 登入。回 200 `{"role":"platform_admin"}` 與 HttpOnly、SameSite=Strict 的 `gateway_admin_session` cookie，session 存續 8 小時。請求使用 TLS 或管理 origin 設為 HTTPS 時加上 Secure。`GATEWAY_ADMIN_ORIGIN` 可指定管理頁在瀏覽器中的 origin，格式為 `scheme://host[:port]`。登入或使用管理 cookie 時，若帶 `Origin` 標頭，須與管理 origin 相符。GET 同路徑回傳目前角色，DELETE 登出回 204 並清除管理 cookie。管理 cookie 只供管理路徑。CLI 及宿主後端可使用管理 Bearer。

管理路徑皆以 `/admin` 開頭。

| 方法與後綴 | Body／參數 | 成功回應 |
| --- | --- | --- |
| GET `/projects` | 選用 `project_id` | 200 `{"projects":[Project]}` |
| POST `/projects` | `id`, `name`, optional `background`, `limits`, `policy` | 201 Project |
| GET `/projects/{project_id}` | | 200 Project |
| PATCH `/projects/{project_id}` | optional `name`, `background` | 200 Project |
| GET `/projects/{project_id}/workspaces` | | 200 `{"workspaces":[Workspace]}` |
| PUT `/projects/{project_id}/workspaces/{workspace_id}` | `name`, `enabled` | 200 Workspace |
| PUT `/projects/{project_id}/policy` | `expected_version`, `policy`, optional `limits` (平台管理專用) | 200 Project |
| GET/POST `/projects/{project_id}/keys` | POST `name`，選用 `role`（預設 `project`，也可指定 `project_admin`）。`project` 須提供非空的 `workspace_ids`，`project_admin` 提供空陣列或省略 | 200 `{"keys":[Key]}`／201 `{"key":Key,"token":"…"}` |
| POST `/projects/{project_id}/keys/{key_id}/rotate` | 空 body 或 `{}` | 201 `{"key":Key,"token":"…"}` |
| DELETE `/projects/{project_id}/keys/{key_id}` | | 204 |
| GET `/projects/{project_id}/models` | | 200 `{"models":[Model]}` |
| PUT `/projects/{project_id}/models/{model_id}` | `name`, `endpoint` (Chat Completions URL), `model` (供應商名稱), `enabled`, optional `credential` (更新時省略則沿用，空字串清除) | 200 Model |
| GET `/nodes` | | 200 `{"nodes":[Node]}` |
| POST `/nodes` | `id`, `name`, `kind`, `mode`, `pool_id`, `capacity`（正整數），選用 `project_ids`（預設空陣列）與 `enabled`（預設 `true`） | 201 `{"node":Node,"token":"…"}` |
| PUT `/nodes/{node_id}` | `name`, `kind`, `mode`, `pool_id`, `capacity`，選用 `project_ids`（省略時清空）、`enabled`（省略時維持原設定）與 `id`（非空時須與 `node_id` 相同） | 200 Node |
| GET `/resource-pools/{pool_id}` | 平台管理專用 | 200 ResourcePool |
| PUT `/resource-pools/{pool_id}` | `{"capacity":1}`，平台管理專用 | 200 ResourcePool |
| GET `/tasks` | 選用 `project_id`、`status`、`q`、`limit`、`cursor` | 200 `{"tasks":[AdminTask],"next_cursor":"…"}`，有下一頁時才回傳 `next_cursor` |
| GET `/tasks/{id}` | 選用 `project_id` | 200 AdminTask |
| GET `/audit?project_id=…&after_id=…&limit=…` | 游標為前頁最後一筆的數字 ID，limit 預設 50、上限 200 | 200 `{"events":[AuditEvent]}` |

Workspace 與模型的 PUT 可加上 `If-None-Match: *` 限定只新增。建立成功回 200，同一 Project 內的目標已存在時回 412 `already_exists`。省略此標頭時，PUT 可依 ID 新增或更新。

Project 為 `{id,name,background,policy_version,limits,policy,model_requests_used,model_requests_reserved}`。Policy 與 limits 的共用形狀如下。預設空陣列／零，`max_concurrency:0` 暫停派工。每個 allowlist 精確比對識別碼。`expected_version` 落後回 409 `version_conflict`。只有平台管理者可給 Project 管理角色。Project 管理者可管理自己名下的 consumer keys，使用範圍必須在已分配 Workspace 內。

```json
{
  "workspace_ids": ["qa"],
  "capabilities": ["summarize"],
  "tools": ["records.read"],
  "resource_pools": ["shared"],
  "model_ids": ["assistant"],
  "max_concurrency": 1,
  "model_request_budget": 40
}
```

Workspace 為 `{id,project_id,name,enabled}`，不同 Project 可使用同一 ID。Key 為 `{id,project_id,name,role,workspace_ids,created_at,revoked_at}`，revoked_at 可為 null。輪替發新 key，舊 key 於撤銷前可並行使用。模型 Model 為 `{id,project_id,name,endpoint,model,enabled,credential_configured,version}`。Node 包含 NodeStatus 欄位，加上 `capacity`, `project_ids`, `enabled`。AuditEvent 為 `{id,at,action,outcome,project_id?,workspace_id?,user_id?,task_id?,attempt_id?,node_id?,tool_id?,agent_id?,policy_version?}`，省略無關欄位。稽核僅保存範圍識別碼與結果碼。

### 公司 Agent 目錄與 Workspace 分配

以下路徑皆以 `/v1/admin` 開頭。平台管理者維護 `/company-agents` 目錄。平台與所屬 Project 管理者可查詢 `/projects/{project_id}/workspaces/{workspace_id}/agents` 的分配。

| 方法與路徑 | Body／參數 | 成功回應 |
| --- | --- | --- |
| `GET /company-agents` | | 200 `{"agents":[CompanyAgent]}` |
| `POST /company-agents` | CompanyAgent，`enabled` 必填 | 201 CompanyAgent |
| `GET /company-agents/{agent_id}` | | 200 CompanyAgent |
| `PATCH /company-agents/{agent_id}` | 欲更新的欄位，`id` 固定 | 200 CompanyAgent |
| `DELETE /company-agents/{agent_id}` | 移除分配並保留 ID | 204 |
| `GET /projects/{project_id}/workspaces/{workspace_id}/agents` | | 200 `{"assignments":[Assignment]}` |
| `GET /projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}` | | 200 Assignment |
| `PUT /projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}` | 平台管理專用，必填 `allow_project_customization` | 200 Assignment |
| `PATCH /projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}` | 委派啟用時可更新 `domain_instructions`、`skills` | 200 Assignment |
| `DELETE /projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}` | 平台管理專用 | 204 |

下例為 `POST /v1/admin/company-agents` 的主體。先建立 `notes-project` 與 `qa`，在平台政策及 Project 政策允許能力 `notes.summarize`、工具 `notes.read`、模型 `assistant` 及預定資源池。以 `PUT /v1/admin/projects/notes-project/models/assistant` 建立啟用的模型，並讓支援同一路由的節點報到。[模型與節點設定](agent-nodes-v1.md#gateway-配置與報到)

```json
{
  "id": "notes-summary",
  "name": "筆記摘要",
  "enabled": true,
  "capability": "notes.summarize",
  "model_id": "assistant",
  "model_route": "gateway",
  "model_requests": 2,
  "tools": ["notes.read"],
  "harness": "依核准的流程摘要筆記。",
  "skills": ["notes.format", "notes.review"],
  "pricing": {"kind": "fixed", "amount_minor": 125, "currency": "TWD"}
}
```

`gateway` 和 `node_direct` 須指定有效的 Project 模型 ID 及正整數 `model_requests`。`none` 和 `external` 使用空字串 `model_id` 及 `model_requests: 0`。`harness` 是平台指示文字，`tools` 和 `skills` 是核准的 ID 陣列。短暫停用使用 `PATCH /v1/admin/company-agents/notes-summary` 並送出 `{"enabled":false}`，原分配會保留。

以 `PUT /v1/admin/projects/notes-project/workspaces/qa/agents/notes-summary` 送出 `{"allow_project_customization":false}` 即完成分配。管理端 Assignment 包含 `project_id`、`workspace_id`、`agent_id`、`allow_project_customization`、`customization` 與 `agent`。`agent` 為目錄項目，`customization` 的初始值為 `{"domain_instructions":"","skills":null}`。

平台可將 `allow_project_customization` 設為 `true`，讓 Project 管理者對同一路徑送 `PATCH`，例如 `{"domain_instructions":"採用專案詞彙。","skills":["notes.format"]}`。省略欄位沿用原值。空的 `domain_instructions` 清除自訂文字，`skills:null` 繼承平台清單，`skills:[]` 選擇零個 Skill，非空陣列須為平台核准的子集。關閉委派會清除自訂內容。能力、模型、路由、工具、平台 Harness 與費率只由平台管理。

免費計價使用 `{"kind":"free","amount_minor":0,"currency":""}`。固定計價使用 `kind: "fixed"`、正整數最小貨幣單位 `amount_minor`、三個大寫英文字母的 `currency`。任務成功時依送件快照在同一交易結算一次。改價適用於後續新任務，失敗、取消及重送原任務或原完成請求均不會增加費用。受管模型請求額度按節點模型契約獨立計量。[模型呼叫與額度](agent-nodes-v1.md#受管模型呼叫)

### 管理任務查詢

傳入 `limit`、`cursor`、`status` 或 `q` 任一參數即啟用分頁。分頁時 `limit` 預設 50，範圍 1–200。四者皆省略時，沿用 v1 的完整清單 `{"tasks":[Task]}`，可單用 `project_id` 篩選。任務依 `created_at` 由新到舊排序，同一時間依 `task_id` 遞增。查詢下一頁時沿用篩選條件，並將 `next_cursor` 原樣帶入 `cursor`。

`status` 精確比對任務狀態。`q` 去除前後空白後，以不分大小寫的子字串比對 `task_id`、`capability`、`workspace_id`、`project_id`、`attempt.node_id` 或 `reason_code`（含即時計算的排隊原因）。無效的 `limit`、`cursor`、`status` 或 `q` 回 400 `invalid_request`。

清單與明細皆依 Project 授權。平台管理者可跨 Project 查詢或用 `project_id` 限縮範圍，Project 管理者限所屬 Project。明細依任務 ID 查單筆，查無或超出 Project 範圍回 404 `not_found`。AdminTask 包含 Task 的中繼資料並省略 `result_ref`。原使用者可透過消費端 API 查詢結果參照。

### 實體資源池上限

ResourcePool 為 `{pool_id,capacity,occupied_slots,available_slots}`。未設定上限的池回 `capacity:null` 和 `available_slots:null`，節點與 Project 各自的限制照常生效。PUT 接受非負整數，零代表暫停新保留，`{"capacity":null}` 恢復預設。容量調降可使 `occupied_slots` 高於上限，此時 `available_slots` 為零，既有保留繼續對帳。節點及資源池仍有符合派工資格的節點但席位已滿時，任務回 `capacity_exhausted`。

共用一組實體資源的節點各自使用獨立的 node token，並配置相同的 `pool_id`。Gateway 在同一交易檢查與保留節點、Project、資源池席位。不同 Project 的任務與外部租約各占池內一席。開始取消、租約逾時或調整節點歸屬時，席位仍計入保留當時的池，直到原執行端確認回收。資料庫升級時，既有保留以當時的節點池歸屬納入計算。

同一資料庫上的 Gateway 實例一起升級至遷移 `002` 後，再設定共用上限。節點持續使用原有 v1 登錄、接單及回收介面。

## 升級與回復

1. 盤點宿主目前各 Workspace 送件所使用的能力、工具、模型、路由及配額，規劃對應的穩定 Agent ID。保留已受理的 `task_id`、原使用者與冪等鍵。切換前暫停舊格式的新送件，備份 PostgreSQL 與 Gateway 加密金鑰。
2. 一起升級使用同一資料庫的 Gateway，完成 `007` 與 `008` 遷移後檢查 `/healthz`，以原使用者抽驗既有任務查詢。平台建立 Agent、確認 Project 的模型設定，並為每個目標 Workspace 建立分配。保留原有節點註冊及 provider 路由。
3. 為宿主交接 Agent ID、Workspace 範圍的 Project key、原使用者來源、業務輸入與結果參照處理方式。宿主以探索及測試任務驗證每個分配，再切換送件。A2A 部署的設定也改用對應 Agent ID。切換前已受理的工作以原 `task_id` 追蹤，新的工作使用新的冪等鍵。[消費端快速入門](../README.md#消費端快速入門) · [A2A 設定](a2a.md#設定)
4. 若切換後模型或節點有問題，平台可恢復先前可用的 Agent 設定與節點，先以同一 ID 驗證新送件。若必須回到舊版 API，先停止新送件，讓已受理任務完成或確認取消回收，備份切換後的任務與費用資料。成套回復切換前的資料庫備份、加密金鑰、Gateway、A2A 設定與宿主版本。恢復送件前比對切換後已受理的工作及已結算費用，以免重複處理。
