# Corgi HTTP v1

子專案接入請依[下游改接順序](../docs/guides/subproject-consumer.md)核對[消費端註冊 OpenAPI](openapi-consumer-registration.json)。管理預算操作收錄於完整 OpenAPI。

機器可讀的 [OpenAPI 3.1 規格](openapi-v1.json)逐一記載操作、身分驗證、請求與回應。標準協定綁定與簽章下載另見下文。執行 `go test ./contracts/...` 可驗證契約文件與 fixture。一般 HEAD 請求沿用 GET 的狀態與標頭，並省略回應本文。

範圍統一為 Workspace ⊃ Project。標準委派與工具呼叫依 [A2A 與消費端 MCP](a2a.md) 驗證，以下通用格式適用於 `/v1`。

| 主題 | 契約 |
| --- | --- |
| 節點 | [執行節點 v1 擴充契約](agent-nodes-v1.md)、[節點 session v1](node-sessions-v1.md)、[Worker MCP](worker-mcp-v1.md) |
| Provider 與模型 | [Provider 契約](workbench-providers-v1.md)、[Rudy 模型排錯](rudy-model-diagnosis-v1.md) |
| 發布與調度 | [Project 發布契約](project-workbench-publication.md)、[調度演練](workbench-rehearsal-v1.md)、[消費端調度](workbench-dispatch-v1.md) |
| Rudy | [Rudy Gateway](rudy-gateway-v1.md)、[私人歷程與診斷交接](rudy-history-v1.md)、[線上客服](rudy-chat-v1.md)、[草稿套用](rudy-apply-v1.md)、[隔離試跑](rudy-sandbox-v1.md) |
| Agent 資源 | [Agent 資源庫](agent-resources-v1.md)、[Agent 資源政策](agent-resource-policy.md)、[runtime manifest v2](agent-resource-runtime-v2.md) |
| 消費端治理 | [消費端事件 v1](consumer-events-v1.md)，Key、申請單、複核與成本見本文[消費端治理管理路由](#消費端治理管理路由) |

獨立服務與自治宿主共用此契約。Go module 為 `github.com/whippet/corgi`，套件為 `gateway`。獨立服務入口為 `go run ./cmd/gateway`，預設監聽 `127.0.0.1:8080`。它以 `GATEWAY_DATABASE_URL` 連線至已由 Flyway 建立 schema 的 PostgreSQL，啟動時檢查 Flyway 版本與預期一致，不一致即拒絕啟動並說明目前與預期版本。以 `GATEWAY_BOOTSTRAP_TOKEN` 設定 bootstrap 憑證，以 `GATEWAY_ENCRYPTION_KEY`（base64 編碼的 32 bytes）保護模型憑證。重啟需保留資料庫與加密金鑰。自治宿主可呼叫 `gateway.Open(ctx, gateway.Config{DatabaseURL: dsn, BootstrapToken: token, EncryptionKey: key})`，掛載 `app.Handler()` 並在關閉時呼叫 `app.Close()`。兩個模式使用相同持久層。

## 通用格式與身分

除簽章下載及探索中繼資料外，路徑位於 `/v1`。有 JSON body 的請求使用 `Content-Type: application/json`，大小上限為 1 MiB。識別碼為 1–128 個 ASCII 字元，由英數起首，可含英數、點、底線、冒號及連字號。時間使用 UTC RFC 3339。錯誤形狀為 `{"error":{"code":"not_found","message":"Resource not found"}}`，自動化依 `code` 判定。列舉回應使用具名陣列，空清單為 `[]`。

### 範圍

Workspace ⊃ Project。Workspace API Key 屬於單一 Workspace，經 `grants` 逐專案授權。Agent 分配、發布、任務、成本與 Rudy 資料依 Workspace 和 Project 隔離。Key 與握手欄位使用 camelCase，請依個別契約讀取。

| 身分 | 憑證／授權 |
| --- | --- |
| 消費端後端 | 以 Bearer 憑證識別服務或委派主體，依[消費端授權](agent-consumers.md)決定範圍。Workspace API Key 代表服務，無管理權限。 |
| 管理者 | 具名 actor 的 LDAP 管理 session，或 bootstrap 憑證。bootstrap 憑證僅供建立第一位 `superadmin` 與自動化。授權為「角色 × 動作 × 範圍」，見[角色與動作](#角色與動作)。 |
| 執行節點 | `Authorization: Bearer <node_token>` 綁定唯一 node_id。其他節點或其他身分不能使用此憑證租用席位。 |
| 宿主內嵌 | `Config.Identity` 為 `gateway.IdentityProvider`，型別為 `func(*http.Request) (gateway.Identity, error)`。由宿主驗證後填入 `WorkspaceID string`、`ProjectID string`、`UserID string`。空身分表示本次未識別，錯誤回 401。節點使用獨立憑證。 |

失效、撤銷或缺少憑證回 401 `unauthenticated`。有效身分使用其角色不允許的入口回 403 `forbidden`。已驗證身分查詢其他使用者、Workspace、Project 或節點的資源回 404 `not_found`，與查無資料相同，不洩漏其他範圍的存在。啟用政策不允許的能力、工具或模型回 403 `policy_denied`。無效欄位回 400 `invalid_request`。冪等內容不符回 409 `idempotency_conflict`。狀態不符回 409 `invalid_state`。過期或版本錯誤回 409 `stale_lease`。

### 消費端身分與錯誤

Key 核發、正式環境申請與 OAuth 綁定可指定 `accessClient`，省略即建立獨立身分。握手回應在成功的 `projects[]` 提供 `accessClient`，permissions.actions 為授權交集。詳見[身分與權限](agent-consumers.md)。Workspace API Key 輪替後沿用同一消費端及譜系。任務與對話依發布別名、Workspace、Project、消費端及主體隔離。外部資源租約限原主體與原範圍。宿主共用服務身分時須自行驗證終端使用者的存取權。下表列出業務與治理路由的錯誤。

| HTTP | `error.code` | 條件 |
| --- | --- | --- |
| 400 | `invalid_request` | 超出治理設定上限、送出無效欄位或核發時缺少中繼資料 |
| 401 | `unauthenticated` | Key 缺少、無效、過期或撤銷 |
| 401 | `credential_suspended` | Key 暫停 |
| 403 | `forbidden` | 缺少必要動作或角色 |
| 403 | `project_suspended` | 暫停中的 Project 收到新任務或外部資源租約請求 |
| 403 | `target_disabled`、`action_denied` | 僅該目標停用或該動作遭拒 |
| 404 | `project_inaccessible`、`target_inaccessible` | 專案或目標不存在或不可見，不揭露其他範圍 |
| 409 | `revision_conflict`、`version_conflict` | Key 管理或啟停版本落後，重讀後確認差異 |
| 403 | `approval_required` | 請求直接核發 `prod` Key |
| 403 | `self_approval_forbidden` | 申請人審核自己的申請 |
| 404 | `not_found` | 物件不存在、超出作用域，或申請單由非申請人領取 |
| 409 | `invalid_state` | 物件狀態不允許操作，如重複領取、輪替暫停中的 Key或恢復已封存的 Project |
| 429 | `rate_limited` | 超過 Key 每秒請求數上限。回傳整數秒的 `Retry-After` |

客戶端遇到未知錯誤碼時，依 HTTP 狀態處理。

## 消費端

以 `Authorization: Bearer <Workspace API Key>` 呼叫。Workspace 由 Key 決定，`{project}` 限該 Workspace 的正式 ID 或 Slug。SDK 握手後固定使用正式 ID。直接 HTTP 可略過握手，每次操作仍須驗權。私有回應使用 `Cache-Control: no-store`。

### 握手與可用性

`POST /v1/handshake` 以物件清單協商每個 Project。舊字串陣列回 400。SDK 每次送一個 Project，HTTP 可批次查詢。無效 Key 回 401。個別拒絕仍回 200，依 index 對應，先檢查 errors 再採用成功結果。以下為使用 discover 的請求與回應。

```json
{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[{"ref":"accounting","manifestVersion":"1.0","source":"discover"}]}
```

```json
{"protocolVersion":"1.0","supported":["agent_bindings","incremental_sync"],"negotiated":["agent_bindings","incremental_sync"],"projects":[{"index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789abc","accessClient":"ac_erp","available":true,"revision":1,"agents":[],"missing":[],"slug":"accounting","name":"Accounting","parentProjectId":null,"permissions":{"access":true,"createSubproject":false,"actions":["discover","invoke"]}}],"errors":[],"workspace":{"id":"demo","name":"Demo"},"apiKey":{"name":"reports","expiresAt":"2027-12-31T23:59:59Z"}}
```

單純握手不建立申請。以 `manifest` 查宣告，或 `hybrid` 合併探索。申請端憑證可以在空 Project 提交需求。完整欄位、版本條件、錯誤與[補送範例](../docs/requirements/consumer-registration/interfaces.md#缺件補送範例)依註冊契約。握手和補送封包各上限 4 MiB，Manifest 展開後仍限 2 MiB。

- `POST /v1/projects/{project}/registrations` 輸入完整索引與缺件正文。新建 201、同份重送 200。申請不授權執行。
- `GET /v1/projects/{project}/registrations/{registrationId}` 由同一 Access Client 按申請動作讀取。不可見與不存在均回 404。
- `GET /v1/projects/{project}/bindings` 需 discover，只列授權範圍內的配給。
- `POST /v1/projects/{project}/retirements` 只提交退役申請，需 requestAgent，按 operationId 去重。
- `GET /v1/projects` 分頁列出 Key 可存取的專案，包含暫停項目。`GET /v1/projects/{project}` 回傳單一摘要（`id`、`slug`、`name`、`parentProjectId`）。列出專案不會自動連線，握手不核發 Session Token。一般專案摘要與母案握手的 `parentProjectId` 仍為 null。子案摘要的 `parentProjectId` 是母案正式 ID，`slug` 為 null。母案 Key 有 `discover` 且來源 Access Client 在該母案獲准建立時，`permissions.createSubproject` 才可為 true。
- `GET /v1/projects/{project}/availability` 須有 discover，一次讀取該 Project 的可見需求。可傳 manifestHash，若有未過期的同範圍快照，可用 If-None-Match 驗證。304 無正文，只更新連線時間，不延長原先的健康證據。
- `POST /v1/projects/{project}/availability/query` 指定已知需求及其摘要或固定配給，依輸入順序回應。無探索權時不可要求 includeDiscovered。每次回完整快照，未知與不可見配給同形。

每一輪只需一個請求。兩者均先驗證 API Key 及正式 Project ID，不觸發推論。選填 serverMinInterval 單位為秒。回應的 available 表示專案狀態，各需求另有自己的四項判定。

```json
{"id":"prj_019b4a2e-7c12-7000-8000-123456789abc","accessClient":"ac_reports","available":true,"revision":42,"agents":[{"name":"summary","bindingId":"bind_summary","bindingRevision":1,"enabled":true,"online":"online","available":true,"ready":false,"allowQueue":false,"reason":"capacity_busy","observedAt":"2026-12-16T02:00:00Z","onlineValidUntil":"2026-12-16T02:00:30Z","statusValidUntil":"2026-12-16T02:01:30Z"}]}
```

enabled 表示配給啟用，online 區分 online、offline、unknown。available 決定是否可送件，ready 表示目前有同一條健康且可立即執行的路徑，無法保留名額。詳見[心跳期限與觀測標頭](../docs/requirements/consumer-registration/heartbeat.md)。

### 子專案建立與查詢（SP1）

沿用母案 Workspace API Key，建立及清單須有母案 `discover`。路徑中的 `{project}` 是母案正式 ID 或 Slug，`{childId}` 只接受子案正式 ID。每次重驗母案與單案存取。建立者 Access Client 自動取得該子案的衍生存取，關閉建立權不撤回既有存取，撤回母案存取則中止衍生存取。單案明拒優先。這些操作不啟動心跳。支援獨立授權。跨工作區移轉後仍沿用原母案與正式子案 ID，見下方 SP4。

| 操作 | 請求與回應 |
| --- | --- |
| `POST /v1/projects/{project}/subprojects` | 另驗來源 Access Client 在母案的建立權，預設關閉。必填 `Idempotency-Key`，本文只收下例兩欄。新建回 201，既有可見同案回 200，均回摘要 |
| `GET /v1/projects/{project}/subprojects` | 可用 `externalProjectId` 精確比對及 `status` 篩選。`limit` 預設 50，範圍 1–100。`cursor` 綁定身分、母案及篩選。逐頁驗權，200 回 `subprojects` 摘要陣列，依內部 ID 排序，末頁 `nextCursor` 為 null |
| `GET /v1/projects/{project}/subprojects/{childId}` | 驗母子關係與子案存取。200 回摘要加 `agents`，只含可見需求及原因。待配置項目停用，原因為 `agent_not_configured`，無配給時省略 `bindingId`、`bindingRevision` |

`externalProjectId` 完整符合 `[A-Za-z0-9_.-]{1,128}`，允許純點號，區分大小寫，在同一母案下跨 Client 永久唯一。只經 JSON 或 query 傳送。`name` 沿用 Label，最多 256 個 UTF-8 位元組，可用中文，不可全空白或含 NUL。

```json
{"externalProjectId":"WS-001","name":"結帳流程測試"}
```

新案位於母案所在工作區，無配給且停用。`configured`、`available`、`total` 只計可見需求。[共用向量](../integration/testdata/subproject/cases.json)中的建立摘要如下。

```json
{"id":"prj_019b4a2e-7c12-7000-8000-123456789ab1","parentProjectId":"prj_019b4a2e-7c12-7000-8000-123456789ab0","externalProjectId":"WS-001","name":"結帳流程測試","status":"PENDING_CONFIGURATION","revision":1,"configured":0,"available":0,"total":2,"permissions":{"access":true,"createSubproject":false,"rename":false,"archive":false}}
```

先驗權，再依來源 Access Client、母案及冪等鍵查重。同鍵異內容回 409 `idempotency_conflict`。新鍵同外部 ID 比對現名，異名回 409 `external_project_id_conflict`。重播回現況，不重設配置、不重扣額度。封存後重建或建立孫案回 409 `invalid_state`。查重後才計額，達母案上限回 409 `subproject_limit_exceeded`，超過新增速率回 429 `rate_limited`。依 `Retry-After` 整數秒等待，逾時結果未知或限流後均沿用原鍵重試。

漏填、未知欄位、無效名稱、外部 ID 或游標回 400 `invalid_request`。無效或暫停憑證回 401 `unauthenticated` 或 `credential_suspended`。可見但缺操作權回 403 `forbidden`。錯母案、查無、其他未授權身分與單案明拒一律回 404 `{"error":{"code":"project_inaccessible","message":"Project inaccessible"}}`，清單直接排除。

### 子案批查、更名與封存（SP3）

P 為 `/v1/projects/{project}/subprojects`，C 為 `P/{childId}`。沿用 Workspace Key，每次驗 `discover` 與對應的子案權限。這些操作不啟動心跳。

| 操作 | 必填本文與結果 |
| --- | --- |
| `POST P/status-query` | `{"externalProjectIds":["WS-001","hidden","WS-001"]}`。1–100 筆，允許重複。200 回 `results`，依輸入順序逐列提供零起算 `index` 和 `subproject` 摘要或 `error`，兩者互斥。不可見列只回 `{"index":1,"error":{"code":"project_inaccessible","message":"Project inaccessible"}}` |
| `PATCH C` | `{"name":"更名","revision":1}`。限有 `rename` 權的建立者修改顯示名稱。重播原建立請求不覆蓋現名 |
| `POST C/archive` | `{"reason":"完成","revision":2}`。另需 `archive` 權。封存不可逆，停止新件、釋出名額，保留外部 ID、既有任務與費用歸屬。重複封存不重複寫入 |

更名與封存權預設關閉。兩者成功均回 200 與建立時相同格式的最新摘要。子案的 `permissions.createSubproject` 固定為 false，`rename`、`archive` 回目前有效的布林值。修訂過期回 409 `revision_conflict`，先重讀再確認。非法狀態回 409 `invalid_state`。

獨立授權可用正式子案 ID 直接存取，不授予母案清單權。撤回母案存取會中止衍生路徑。獨立路徑仍受原 Key 譜系保留的消費端動作及目標上限約束，輪替不擴權。每條路徑須獨自滿足本次動作與目標，不得拼接。憑證或來源身分停用、失效及單案明拒優先。其他身分只可見自身核准需求與建立者繼承集合的交集，摘要計數、詳情、握手及執行均不可洩漏私有需求。

### 子專案握手、心跳與執行（SP2）

`POST /v1/handshake` 每項必須擇一提供 `ref` 或 `subproject`。後者的 `parent` 為母案正式 ID 或 Slug 字串，`externalProjectId` 沿用建立規則。已知正式子案 ID 也可直接填入 `ref`。子案只接受 `discover`，不得帶 manifestHash、agents、resources 或另行註冊、退役需求。格式錯誤回 400 `invalid_request`。

```json
{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[{"subproject":{"parent":"testing","externalProjectId":"WS-001"},"source":"discover","manifestVersion":"1.0"}]}
```

依零起算的 `index` 對應各列。無權、錯母案與不存在同樣在 200 的 `errors` 回 `project_inaccessible`。成功列包含正式子案 ID、正式 `parentProjectId`、來源 `accessClient`、空的 `missing`，且 `permissions.createSubproject=false`。至少一個可見需求可接新件時，子案握手與心跳的 `available` 才為 true。

首次使用或主動開啟才握手。使用正式子案 ID 呼叫 `GET /v1/projects/{project}/availability`。傳入 manifestHash 或改用 POST availability/query 回 400 `invalid_request`。預設每 10 秒更新，同身分、Key 範圍及正式 ID 共用追蹤，最後一個使用者釋放後停止。304 不延長證據，失權時丟棄舊快照。

子案配給預覽可用當地管理端套件滿足母案已核准的專案 Skill。Gateway 依目前移轉期與來源 Access Client 核對母案配給固定的技能版本、命名空間引用權與啟用狀態。子案須以專案例外掛載唯一相符的套件，套件 slug 對應技能短名、文字 SHA-256 相同，母案有版本標籤時套件版本也須相同。選定的當地 Agent 必須實際納入該版本。缺件時預覽回報 `dependency_unavailable:skill:<完整名稱>`。此途徑不授予子案註冊權，也不重複載入技能文字。

子案持續繼承建立者在母案已核准的需求與必要 Skill。新增需求待配置，移除或不相容的版本立即阻擋該項新件。摘要的 `configured`、`available`、`total` 分別計算可見的已配置、可接新件與全部需求。狀態依序判定如下。

| 狀態 | 條件 |
| --- | --- |
| ARCHIVED | 子案已封存 |
| SUSPENDED | 母案或已啟用過的子案暫停 |
| AVAILABLE | 至少一項需求且全部可接新件 |
| PARTIALLY_AVAILABLE | 僅部分可接新件 |
| PENDING_CONFIGURATION | 無需求或全部待配置、核准、啟用或補件，含初建停用 |
| UNAVAILABLE | 其餘零可用情況，例如離線且不可排隊 |

以正式子案 ID 及當地 `bindingId`、`bindingRevision` 呼叫 messages:send 或 messages:stream。每次重驗授權、母子狀態、目標、需求、配給、資源與預算。接受時固定歸屬與費率，既有任務按快照完成，讀取結果仍驗原主體與現權。失權回 404 `project_inaccessible`，暫停或停用回 403 `project_suspended` 或 `target_disabled`。未配給或送件配給版本已失效回 409 `agent_not_configured`，不建立任務、不預留、不派工、不排隊、不改走母案。握手、心跳與送件的 HTTP 錯誤沿用註冊 `error` 物件，含 code、message、retryable、actionRequired、traceId。SDK 保留外部 ID、需求名與 retryable=false，不自動重送。

### 配給、試跑與啟用

管理員核准 Agent 時可在決策項目填入 `dispatchPolicy`。預設 `require-online`，只有明確核准 `allow-queue` 時才允許離線排隊。審核歷程記錄選定政策，消費端無法放寬。

管理操作使用具名管理者 Session，路徑以 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}` 起首。依[管理路由矩陣](../docs/requirements/consumer-registration/interfaces.md#管理路由矩陣)讀取申請、比對候選、隔離試跑、審核、管理版本與匯出。讀取申請不授予正文匯出權。每次異動提供 operationId 和契約要求的版本，遇到 409 重新讀取及確認，勿直接改版重送。自動建議、試跑通過和核准都不能代替啟用。

`POST /v1/projects/{project}/messages:send` 和 `POST /v1/projects/{project}/messages:stream` 共用以下輸入。以握手取得的名稱及固定版本呼叫。前者回傳 Task，後者回傳 text/event-stream，每個 data 為 Task。

```json
{"name":"invoice-reader","bindingId":"bind_reader","bindingRevision":7,"messageId":"invoice-42","input":{"invoice":"42"}}
```

新件需 invoke，補件需 resume 及原 taskId、contextId、名稱和配給版本。相同 messageId 不得改變輸入、Context 或版本。傳輸失敗時不要改選新版。原生請求缺版回 400，版本衝突回 409。A2A 及 MCP 的新件依授權主體、Project 和發布別名解析唯一指定的啟用版本，無配給拒絕，多義時不得自行選擇。以配給 actions 的 `set_default` 明確指定預設版，改派前用 `clear_default` 清除原預設。啟用本身不改派。工作流、派工、工具與續租均受[執行入口矩陣](../docs/requirements/consumer-registration/interfaces.md#既有入口變更清冊)限制。

### 一般專案原生任務

以正式專案 ID、受理時的需求名和任務 ID 組成 `T = /v1/projects/{project}/requirements/{name}/tasks/{taskId}`。原生送件或串流取得 taskId 後，使用原專案 Key 身分呼叫 `GET T`（read）或 `POST T:cancel`（cancel，本文 `{}`）。兩者均回 200 原生 Task。取消中回 `cancelling`，重送維持終態，不重派、不重扣。裸 POST 回 404。工具、回條及資源子路徑仍限子案。

Gateway 逐次檢查現權，依受理時的配給紀錄核對 Access Client、消費端、主體、需求及原發布目標。需求名與發布別名可不同，改派後也不跟隨新目標。不可存取的專案回 403 `project_inaccessible`，缺動作回 403 `task_action_denied`，可見專案內錯名、錯主體、目標不在授權範圍或任務不存在回 404 `task_not_found`。錯誤含 traceId。無 read 時取消只回狀態與識別碼。output 依原發布保存政策提供，`metadata_only` 在交付後清除內容。

### 子案原生任務（SP7）

HTTP v1 與握手 1.0 沿用原版本。以下以正式子案 ID、接受時的需求名及任務 ID 組成 `T = /v1/projects/{project}/requirements/{name}/tasks/{taskId}`。程序重啟後可重新開啟子案直接查詢或取消，不需記憶體中的配給、發布目錄或接新件資格。

| 操作 | 動作 | JSON 請求 | 200 回應 |
| --- | --- | --- | --- |
| GET T | read | 無 | 原生 Task |
| POST T:cancel | cancel | `{}` | 原生 Task。取消中為 `cancelling`，終態維持原狀。重送不重派、不重扣、不重複釋放 |
| POST T/tool-results | resume | 工具結果 | 原生 Task |
| POST T/receipt:verify | read | 整份 executionReceipt 物件，直接作為本文 | `{"valid":true}` |
| GET T/resources | read | 無 | 已驗證載入的技能清單 |

五條路由依序檢查以下條件。錯誤沿用註冊 error 外框及 traceId，保留 HTTP 狀態和原因碼，不自動重送有副作用的請求。

1. 逐次重驗母案 Key、來源、子案現權、目標與動作。查任務前，專案不存在或不可見一律回 403 `project_inaccessible`，可見但缺動作回 403 `task_action_denied`。握手、送件及既有歷史入口維持原隱匿規則。
2. 核對原主體、子案、需求名稱與穩定 ID、taskId。錯名、跨案、他人任務、不存在均回 404 `task_not_found`。刪除後重建的同名需求不能承接舊權限。
3. 依接受時快照比對歸屬期及配給版本。移轉回 409 `task_project_transferred`，換配給回 409 `task_binding_changed`。讀取及取消均不跟隨新目標。

送件、串流事件與上述 Task 回應共用 `{taskId,contextId,status,output?,executionReceipt?,toolCall?}`。非串流送件回當下快照，可能仍為 queued，原訊息原樣重放可能已完成。僅有 read 且可取回單一文字或資料 part 時內嵌 output。無 read 時也省略回條。

| 原生 status | A2A status.state |
| --- | --- |
| queued | TASK_STATE_SUBMITTED |
| working、cancelling | TASK_STATE_WORKING |
| input_required、auth_required | TASK_STATE_INPUT_REQUIRED、TASK_STATE_AUTH_REQUIRED |
| completed、failed、canceled、rejected | TASK_STATE_COMPLETED、TASK_STATE_FAILED、TASK_STATE_CANCELED、TASK_STATE_REJECTED |

#### 消費端工具

messages:send 和 messages:stream 可加 `"consumerTools":[{"name":"lookup","execution":"consumer"}]`，宣告隨核准的子案需求及配給固定，僅限受管節點。名稱由消費端選定，不加入節點工具權限。等待時 Task 帶 `"status":"input_required","toolCall":{"toolCallId":"call1","name":"lookup","arguments":{"id":42}}`。消費端負責授權、執行、去重與稽核，使用受管帳密，任務及工具欄位禁止夾帶秘密。子案仍禁止直接核銷、取得租約、註冊、工作流及借用母案授權。

以原主體、有效配給回填 `{"toolCallId":"call1","messageId":"m2","status":"completed","output":{"found":true}}`。失敗用 `failed`，仍須提供 output。完全相同的重送回原結果，內容衝突或不在等待中回 409 `tool_result_conflict`，未核准或未宣告回 403 `tool_not_allowed`。回填僅代表消費端陳述。

#### 最終執行回條

Gateway 僅依已接受的最終執行紀錄產生 `executionReceipt`，限具 read 的原主體及子案可見節點。無法證實時省略，禁止以最新派工推斷。欄位為字串 receiptId、taskId、nodeId、attemptId，整數 leaseVersion，小寫十六進位 SHA-256 resultDigest，以及 RFC 3339 時間 issuedAt、expiresAt。issuedAt 為完成時間，回條自完成起有效 24 小時，重讀不展延。resultDigest 取自受管節點成功完成後 Gateway 保存的 answer 資料 part 原始位元組。查核逐欄比對伺服器紀錄及結果摘要。偽造、錯誤 attempt 或撤銷回 403 `receipt_invalid`，過期回 410 `receipt_expired`。消費端須查核成功且結果摘要相符才採認。

#### 技能載入證據

消費端 Manifest 維持單正文。管理員發布[固定版本 Skill 套件](agent-resources-v1.md)，子案逐項配給與核准。Gateway 依該 attempt 已驗證的 [loaded 事件](agent-resource-runtime-v2.md)核對快照與套件清單，無須消費端持有回條。缺證回 409 `resource_load_unverified`，摘要不符回 409 `resource_digest_mismatch`。

成功回 `{skills:[{name,version,manifestSha256,files:[{path,sha256}],loaded:true}]}`，只含原任務可見且核准的技能。消費端核對套件版號、清單摘要及每個相對路徑的檔案摘要。不得回傳正文、主機路徑或其他資源。載入證據本身無法證明任務完成。

### 探索與成果

`GET /v1/projects/{project}/agents` 是 Workspace API Key 可用的分頁目錄。需配置公開基底，按 `discover` 和目標授權過濾有效發布。成功回 200，空頁的 `items` 為空陣列，不能據此判定停用。

```json
{"items":[{"alias":"summary","card_url":"https://gateway.example.invalid/v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/agents/summary/.well-known/agent-card.json"}],"next_cursor":"opaque"}
```

有下一頁時將 `next_cursor` 原值作為 `cursor` 查詢參數，游標綁定 Workspace、Project、呼叫者及發布版。已取得名片 URL 或專案 MCP URL（`/v1/projects/{project}/mcp`）可直接呼叫。[A2A 與消費端 MCP](a2a.md) 共用發布契約，送件時重新驗權，透過協議直接交付成果。

`GET /artifacts/download?project={正式ID}&task=…&artifact=…&part=…&expires=…&sig=…` 使用 Gateway 簽章網址及原主體的 Bearer。六個參數各一次，`project` 參與簽章。保留同源、部署前綴、路徑與完整查詢字串。禁止改成 Slug 或重組網址。過期、驗章失敗或不可見均回 404。

### 業務操作

`POST /v1/projects/{project}/tool-grants/{id}/consume` 接受 `arguments`（JSON），成功回 200 ToolGrant。外部席位另見[外部資源租約](#外部資源租約)。

### 固定兩步工作流試點

本機合成案例為「整理文件摘要 → 主管核准 → 產出交接草稿」。正式宿主待簽認。宿主保存流程定義，Gateway 用 `workflow_id` 與 `workflow_version` 識別宿主版本。Gateway 保存執行狀態與授權快照。表內消費端路徑以 `/v1/projects/{project}/workflow-runs` 為基底，核准使用完整管理路徑與具名身分。

| 方法與後綴 | 請求 | 成功回應 |
| --- | --- | --- |
| POST 集合 | `workflow_id`、正整數 `workflow_version`、`parent_agent_id`、`summary_agent_id`、`draft_agent_id`、`approver_id`、RFC 3339 `approval_deadline`、非負整數 `model_request_limit`、`idempotency_key` | 201 WorkflowRun，原請求重送回 200 |
| GET `/{run_id}` | 同 Project／Workspace 的原主體 | 200 WorkflowRun |
| POST `/{run_id}/steps/1/dispatch` | `workflow_version`、`idempotency_key`、`input`（JSON） | 202 WorkflowRun |
| POST `/v1/admin/workflow-runs/{run_id}/approval` | `workflow_version`、`approval_version` | 200 WorkflowRun |
| POST `/{run_id}/steps/2/dispatch` | `workflow_version`、`idempotency_key` | 202 WorkflowRun |
| POST `/{run_id}/reports` | `workflow_version`、`event_id`、第二步的 `task_id`、`attempt_id`、`outcome` | 200 WorkflowRun |
| POST `/{run_id}/steps/1/resume` | `input`、`idempotency_key` | 202 WorkflowRun |
| POST `/{run_id}/cancel` | `{}` | 200 WorkflowRun |

原主體建立工作流、派工與補件。取消父任務時須核對工作流歸屬。它在工作流開放期間使用既有 Task 的 `waiting_input` 與原因 `workflow_managed` 表示暫停，Gateway 不會派出父任務，也拒絕透過任務續行 API 啟動它。開始後只能建立兩個直接子任務。第一步為無工具的摘要，可由原主體補件，並保留同一子任務 ID。第二步的輸入由 Gateway 以已核准摘要的 `prior_task_id` 及 `prior_result_ref` 組成。第二步只核發一次 attempt，遇到補件回應會關閉 run 並保留待對帳狀態。

子任務沿用原主體、原憑證及 Project／Workspace。能力與 Harness 相同，工具、Skill 及模型使用權限在父層內，試點限受管路由或無模型。所有預留以當次生效版本與政策為準。Gateway 在第二步領件前檢查 E2 Project 政策、目錄和分配版本。父 Agent 的模型請求上限限制整個 run，每筆子任務 attempt 計入核發的請求額度，包含摘要補件。發出 worker 租約仍須通過 Project 請求數預留，受管模型呼叫沿用 E5 預留、許可及結算。

摘要完成且有結果參照後才開放核准。`approval.version` 綁定摘要完成的租約版本。核准者須為 `approver_id` 指定的具名人員，使用與原主體可比對的身分 ID，且在該 Project 範圍擁有動作 `workflow.approve`。核准本身不會建立子任務。準備、核准與尚未領件的工作在 `approval_deadline` 到期後停止。有效範圍內，過期回 409 `workflow_expired`，生效版本不符回 409 `version_conflict`，跳步或終止後的新派工回 409 `invalid_state`。

建立冪等範圍為 Workspace、Project、原主體與 Key 譜系，依 Key 與路徑專案共同決定，body 帶 `workspace_id` 回 400 `invalid_request`。派工冪等範圍為 run。同鍵同內容重送回同一 run 與子任務 ID，並反映當前狀態。同鍵異內容或跨步重用回 409 `idempotency_conflict`。同版本的核准重送回目前狀態。父任務取消時，排隊子任務直接取消，執行中子任務沿用任務取消與回收。

宿主流程回報使用原主體憑證。`event_id` 為宿主的 run 內冪等識別碼，可在取消、逾期或重啟後重送。草稿租約核發後即顯示 `pending_host`。宿主無法確認時回報 `unknown`，持久確認已寫入後回報 `applied`，確認未寫入且後續無法再寫入時回報 `not_applied`。兩種確認結果為終態。相同回報可重送，異內容重用 `event_id` 回 409 `idempotency_conflict`。回報更新對帳狀態，執行狀態與核准維持各自的生命週期。宿主記錄證據並負責對帳；HTTP 回報僅接受表列中繼資料。

[可重跑的合成範例](../examples/workflow-pilot/README.md)

B7b 使用獨立的 [I5 單線流程契約](linear-workflow-v1.md)，由專案下的 workflow-definitions 管理版本，宿主透過 `POST /v1/projects/{project}/linear-runs` 依版執行。以同一基底 GET `/{run_id}`，POST `/{run_id}/dispatch`、`/{run_id}/reports` 或 `/{run_id}/cancel`。

## 節點與租約

管理者先於 `POST /admin/nodes` 建立節點並交付專用 token。所有方法皆為 POST，路徑以 `/nodes/{node_id}` 開頭。

| 後綴 | JSON body | 成功回應 |
| --- | --- | --- |
| `/register` | 選用 `capabilities`、`ready_model_ids`（string[]，省略時清空）與 `draining`（bool，預設 `false`）。外部節點可帶 `worker_pools`。 | 200 NodeHeartbeat |
| `/claim` | `request_id` (穩定的冪等識別碼), optional `task_id` | 200 `{"assignment":Assignment}` 或 204 |
| `/attempts/{attempt_id}/tool-grants` | `lease_version`, `call_id`, `tool_id`, `arguments` (JSON) | 200 ToolGrant |
| `/attempts/{attempt_id}/model` | `lease_version`, `request_id`, `request` (OpenAI-compatible Chat Completions JSON；Gateway 決定 model 且只支援非串流) | 200 供應商的 JSON 回應 |
| `/attempts/{attempt_id}/finish` | `lease_version`, `status` (`succeeded`, `failed`, `waiting_input`, `cancelled`), `reclaimed` (須為 true), optional `result_ref` | 200 Task |

`register` 與 session 心跳的回應 NodeHeartbeat 為 `{"agent":NodeStatus,"assignments":[Assignment],"heartbeat_interval_seconds":10,"lease_ttl_seconds":30}`，間隔以伺服器實際回傳為準。執行中的 Assignment 包含 `task_id`, `attempt_id`, `lease_version`, `expires_at`, `project_id`, `workspace_id`, `user_id`, `capability`, `input`, `background`, `tools`, `policy_version` 與 `cancel_requested:false`，以及適用時的 `resume_input`, `prior_result_ref`, `model_id`, `model_requests`, `model_route`。公司 Agent 的工作另帶 `agent_id`，以及快照中的非空 `harness`、`domain_instructions` 和 `skills`。

外部節點在報到或 session 心跳宣告 `worker_pools` 時，指定模型的群組須同時提供 `provider_id`、`model`。Provider 必須是已啟用且授權給節點 Workspace 的 MCP AI Manager Provider。只填一欄或 Provider 未獲授權時，HTTP 回 400 `invalid_request`。Gateway 依任務快照的 Provider／Model 配對派工。NodeStatus 的群組帶 `provider_id` 與 `model`，Assignment 帶實際領件群組的 `worker_provider_id` 與 `worker_model`。群組未綁定時省略這些欄位。 [群組宣告與領件](node-sessions-v1.md#群組宣告)

節點以 attempt ID 保存本地執行與回收狀態並對帳。`register` 與 session 心跳會回傳未回收的 assignment。需續租時送回目前正在管理的 leases。取消、授權撤銷或逾時後，該筆 assignment 只包含 `task_id`, `attempt_id`, `lease_version`, `expires_at`, `cancel_requested:true` 與 `reason_code`。節點應停止工作及釋放程序後，以原 attempt/version 回 `cancelled`、`reclaimed:true`。

NodeStatus 包含 `node_id`, `name`, `kind`（`manager` 或 `worker`）, `mode`（`managed` 或 `self_managed`）, `pool_id`, `capabilities`, `ready_model_ids`, `status`（`online`, `busy`, `draining`, `offline`）, `available_slots`, `last_heartbeat_at`（未報到時為 null），以及適用時的 `model_route`。管理端另可查詢節點的設定與狀態。[執行節點擴充契約](agent-nodes-v1.md#gateway-配置與報到)

省略 `task_id` 時，Gateway 依入列順序挑選符合 Workspace、政策、能力、模型路由與就緒、模型請求額度及實體／Project 席位的任務。資源池須同時符合提交快照與現行政策。指定 `task_id` 時，候選限該任務，套用相同的授權、就緒與席位檢查。宿主後端驗證其呼叫者與 Workspace，依該身分可領的隊列選擇候選，再以自己的節點憑證接單。指定任務不可派、超出節點範圍或無法查到時都回 204。節點憑證由宿主後端保管，MCP token 由宿主驗證。

```json
{"request_id":"host-claim-1","task_id":"task-example"}
```

同一節點的 `request_id` 綁定首次有效請求所指定的 `task_id` 或省略模式。收到 204 後可用相同參數再次輪詢。換成其他 `task_id`、新增或移除 `task_id` 都回 409 `idempotency_conflict`。已成功接單的相同請求在租約有效期間回原 assignment，租約結束後回 409 `stale_lease`。


重連及心跳維持原 lease_version。過期結果拒絕，該席位只能以原已指派節點及租約確認回收。相同 finish 重送可拿原回應。節點只在停止工作及回收資源後回報終態，取消中的租約只接受取消確認。

ToolGrant 包含 `grant_id`, `project_id`, `workspace_id`, `user_id`, `task_id`, `attempt_id`, `tool_id`, `expires_at`。同一 attempt 及 call_id 配相同工具與參數時回原 grant，內容不同回 409。已撤權、已取消、租約過期或尚未授權的工具不簽發。節點依其部署設定選擇受信任的工具執行端，工作輸入不提供工具回呼網址。領域後端使用符合授權範圍的 Bearer 憑證，送相同 arguments 至 consume，並核對回傳的工具及領域權限後執行。Grant 單次消費，重用回 409 `invalid_state`。Gateway 只保存參數摘要，領域後端負責其寫入冪等。

```json
{"lease_version":1,"call_id":"read-1","tool_id":"records.read","arguments":{"record_id":"synthetic-1"}}
```

上述請求在該 attempt 快照及現行政策皆允許 `records.read` 時回 200。改為未授權的 `records.write` 回 403，使用新 attempt 的版本替舊 attempt 提交結果回 409。Gateway 使用核准的供應商憑證送出模型請求。同一 `request_id` 占用一個模型請求額度，重送控制請求只讀收據。達上限回 409 `model_budget_exhausted`。只有宣告模型就緒的 managed 節點可接需要 Gateway 計量的任務。

模型額度單位是一次供應商請求。每個 attempt 預留 `model_requests`，已放行的請求包含供應商失敗，皆在回收時結算一次並釋放未使用的預留。供應商失敗回 502 `model_provider_failed`，進行中相同請求回 409 `model_request_pending`。模型設定更新以新版本提供給後續 attempt，現有該模型 attempt 走取消與回收。模型請求支援單一非串流 completion 與 function tool 宣告，工具實際執行走授權流程。

受管呼叫的每次路由嘗試先預留本次最壞成本，取得送出許可才聯絡供應商。取消或租約過期會釋放尚未核發許可的預留。已可能送出且結果或用量未知時，維持該筆原預留週期待對帳。新版節點直連的 `/model/reserve`、`/model/start`、`/model/settle` 使用 `/v1/nodes/{node_id}/attempts/{attempt_id}` 路徑前綴。[節點直連與 E6 介面](agent-nodes-v1.md#受管模型帳務與路由嘗試) · [管理端成本與預算](#模型成本預算與對帳)

## 外部資源租約

消費端可為領域程序占用相同的實體席位。路徑以 `/v1/projects/{project}/resources/leases` 開頭。每筆回傳 `lease_id`, `project_id`, `workspace_id`, `user_id`, `node_id`, `lease_version`, `status` (`active`, `cancelling`, `released`), `expires_at`。

| 方法與後綴 | Body | 成功回應 |
| --- | --- | --- |
| POST 集合 | `node_id`, `idempotency_key` | 201 Lease |
| GET `/{id}` | | 200 Lease |
| POST `/{id}/renew` | `lease_version` | 200 Lease |
| POST `/{id}/release` | `lease_version`, `reclaimed:true` | 200 Lease |

節點資格依 Project 授權池、節點授權與健康狀態檢查，也計入 Project 併行額度。無席位回 409 `capacity_exhausted`。過期先標記 cancelling，宿主須確認領域程序回收後才釋出。

## 管理登入與設定

### 管理會話與瀏覽器登入

`GET /v1/admin/session` 適用於管理 cookie 與可信內嵌身分，回應具名 `actor`、當前有效的角色指派 `assignments`（每筆含 `actions`）與可選的 `workspaces`（`{id,project_ids}`）。選單與操作以同一份資料判斷，伺服器仍逐次驗證動作與範圍。

```json
{
  "actor": {"kind": "human", "id": "actor-ldap-example", "role": "audit"},
  "assignments": [
    {"id": "audit-notes", "role": "audit", "scope": {"workspace_id": "ws-notes"}, "permissions": ["audit.export"], "revision": 1, "actions": ["audit.read", "audit.export"]}
  ],
  "workspaces": [{"id": "ws-notes", "project_ids": ["prj_019b4a2e-7c12-7000-8000-123456789abc", "prj_019b4a2e-7c12-7000-8000-123456789abd"]}]
}
```

### LDAP 登入設定

管理台向 `POST /v1/admin/session/ldap` 送出 JSON `{"username":"operator","password":"<password>"}`。成功回 200、管理 cookie 與查詢 session 相同的內容，前台復原原本的站內深連結。格式錯誤回 400，帳密不符或搜尋結果不唯一回 401，來源不符或無有效指派回 403，未設定 LDAP 回 404，目錄連線或查詢失敗回 503。

獨立服務從 `GATEWAY_ADMIN_CONFIG` 讀取下列 JSON。以機密管理工具注入唯讀查詢帳號密碼。根路徑部署可省略 `base_path`。正式環境以 HTTPS 提供管理台，設定 `GATEWAY_ADMIN_ORIGIN` 為外部來源，並在反向代理限制登入頻率、停用請求本文記錄。

```json
{
  "base_path": "/corgi",
  "ldap": {
    "url": "ldaps://directory.example:636",
    "base_dn": "ou=people,dc=example",
    "bind_dn": "cn=reader,dc=example",
    "bind_password": "<secret>",
    "username_attribute": "uid",
    "subject_attribute": "entryUUID",
    "group_attribute": "memberOf"
  }
}
```

Gateway 驗證 LDAPS 伺服器憑證，預設使用系統信任庫，也可在 `ldap.ca_file` 指定 PEM CA 檔。先用查詢帳號在 base DN 下搜尋唯一帳號，再用該筆 DN 與使用者密碼驗證。三個屬性可省略，預設值如上。身分屬性必須是目錄中唯一、不可重用的單一文字值。首次以 bootstrap 建立 `superadmin` 指派，`subject` 填入該值，或以 `group_id` 精確比對目錄傳回的完整群組值（例如 `cn=admins,ou=groups,dc=example`）。不自行展開巢狀群組。

LDAP 會話有效期為 8 小時，目錄群組於登入時更新。移除群組後，使用者下次成功驗證會縮減舊會話權限。若需立即停權，請在 Gateway 撤銷指派或會話。目錄停用帳號不會主動中斷既有會話。

`POST /v1/admin/session` 以 `{"admin_token":"…"}` 驗證 bootstrap 憑證，建立 8 小時的 bootstrap 會話，僅供建立第一位 `superadmin` 與自動化。緊急登入使用同一路徑，帶入部署設定 `emergency_tokens` 中屬於該操作者的專用 token，並提供非空 `reason`。成功時建立 1 小時的具名會話，稽核記錄操作者、憑證 ID 與理由。`DELETE /v1/admin/session` 登出回 204 並清除管理 cookie。`DELETE /v1/admin/actors/{actor_id}/sessions` 由 `superadmin` 撤銷指定具名操作者的現有會話，回 204。

管理 cookie 使用 HttpOnly、SameSite=Strict，Path 為部署前綴加 `/v1/admin`。請求使用 TLS 或管理 origin 為 HTTPS 時加上 Secure。若帶 `Origin` 標頭，須與管理 origin 相符。`GATEWAY_ADMIN_ORIGIN` 使用 `scheme://host[:port]`。

新的宿主可呼叫 `gateway.OpenWithAdmin(ctx, cfg, gateway.AdminConfig{Identity: provider})`，由經驗證的 `AdminIdentityProvider` 在每次管理請求回傳 `AdminIdentity{Actor, Assignments}`。使用具名 `human` actor 與穩定 ID。

### 角色與動作

授權只有一套：角色指派的「動作 × 範圍」。範圍是 `{}`（全域）、`{"workspace_id":"ws-notes"}`（整個 Workspace）或 `{"workspace_id":"ws-notes","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc"}`（單一 Project）。角色指派的 `scope` 只能是 `{}` 或 `{"workspace_id":…}`，動作的目標範圍可精確到 Project。

| 角色 | 範圍 | 說明 |
| --- | --- | --- |
| `superadmin` | 全域 | 建立 Workspace，管理 Provider、角色指派、治理設定、事件出口與所有 Workspace 內的操作。 |
| `ai manager` | 全域 | Provider 檢視與 Workspace 授權。 |
| `workspace admin` | Workspace | 管理 Workspace 內所有 Project，含消費端 Key、治理、預算與政策。 |
| `workspace manager` | Workspace | Agent、Group、資源、發布與演練；Key 寫入拒絕。 |
| `business manager` | 全域唯讀 | 統計、成本與設定讀取，密鑰遮蔽。 |
| `audit` | 指派範圍 | 稽核讀取；匯出另需 `audit.export`，外洩通報另需 `key.leak.report`。 |

跨角色只聯集各指派涵蓋的動作與範圍。Key 沒有管理權限；不屬於上表的角色名稱一律回 400 `invalid_request`。角色 × 動作 × 範圍的允許與拒絕案例見[角色矩陣](fixtures/project-workbench/rbac/workbench.json)，由 `go test ./contracts/ -run TestRBAC` 驗證。動作缺少回 403 `forbidden`，動作允許但目標超出指派範圍回 404 `not_found`，尚未認證回 401。

角色指派路徑如下，由 `superadmin` 操作。

| 方法與路徑 | 參數與回應 |
| --- | --- |
| GET `/v1/admin/role-assignments` | 回 200 `{assignments:[…]}`，含作用範圍、來源、修訂與適用的 `revoked_at`。 |
| PUT `/v1/admin/role-assignments/{assignment_id}` | 傳 `role`、`scope`、`reason`，以及 `actor_id`、`subject`、`group_id` 三者之一。`audit` 可額外帶 `permissions:["audit.export"]`、`["key.leak.report"]` 或兩者。新建回 201，等值重送或恢復回 200。 |
| POST `/v1/admin/role-assignments/{assignment_id}/revoke` | 傳 `reason`，撤銷整筆指派，回 204。 |
| PUT `/v1/admin/actors/{actor_id}/role-assignments/{assignment_id}/revocation` | 傳 `revoked`、`reason`，只撤銷或恢復該 actor 從指定群組指派取得的權限，回 204。 |
| PUT `/v1/admin/actors/{actor_id}/grant-revocations` | 以動作為單位撤銷或恢復具名 actor 在某範圍的單一動作；傳 `permission`、`scope`、`revoked`、`reason`，回 204。撤銷後該動作在此範圍回 403，其餘動作不受影響；與角色指派撤銷並存。 |
| GET `/v1/admin/effective-permissions` | 傳 `action`，可加 `workspace_id`、`project_id`。回 200 `{action,scope,assignment_ids,reason_code}`，`reason_code` 為 `role_assignment`。指定 `project_id` 時必須一併指定 `workspace_id`。缺少動作回 403，目標查無或超出範圍回 404。 |

指派 ID 固定對應來源、角色、範圍與權限。變更其中一項時可建立新的指派 ID，再撤銷原指派。群組來源綁定目前設定的 LDAP 目錄 URL。尚未登入的個人可使用該目錄的已知 `subject` 預建具名 actor，之後以目錄驗證的 `(目錄 URL, subject)` 登入。同名帳號與電子郵件都無法取代此識別。撤權在下次請求生效。將可用 `superadmin` 人數降為零的同時操作回 409 `last_superadmin`。群組路徑以最近一次目錄驗證的成員紀錄為依據。較新的已驗證登入也可使舊會話失去群組權限；已發行的會話只採用該次登入核准的群組。

指派異動記錄在 `auth.assignment.put`、`auth.assignment.revoke` 與 `auth.assignment.actor`。可用 `resource_id` 關聯指派 ID，並查閱操作者、時間、範圍、修訂與動作代碼。`superadmin` 可由 `/v1/admin/audit` 查閱異動理由。企業目錄群組 ID、巢狀群組與移除同步時效待部署環境驗證。

## 管理路由

### 子專案清單與政策（SP1）

使用具名管理會話。W 為 `/v1/admin/workspaces/{workspace_id}`，A 為 `W/projects/{project_id}`。讀取需 `settings.read`，兩個 PATCH 限具 `project.write` 的工作區管理員。

| 操作 | 契約 |
| --- | --- |
| `GET A/subprojects` | 不分頁，200 回 `{revision,limit,activeCount,pendingCount,clients,subprojects}`。`activeCount` 計未封存案，`pendingCount` 計待配置案。可調整政策的工作區管理員另可見最近一次保留中的建立拒絕 `latestRejection`（UTC 時間 `at` 及錯誤碼 `code`），無紀錄時省略。`clients` 每列為 `{accessClient,name,createSubproject,rateLimit,revision}`。`subprojects` 每列為子案摘要加 `workspaceId,accessClient,createdAt,lastUsedAt`，時間使用 UTC，未使用時 `lastUsedAt` 為 null |
| `PATCH A/subproject-policy` | 必填母案 `revision`，可改 `limit` 或同時提供 `accessClient`、`createSubproject`，也可一起調整。未封存上限預設 100，含待配置、暫停及已移轉案 |
| `PATCH W/access-clients/{id}/subproject-policy` | `id` 為來源 Access Client。必填該 Client 的 `revision` 與 `rateLimit`。最近 60 秒成功新增筆數跨 Key、跨母案合計，預設 10 筆 |

`limit`、`rateLimit` 為正整數。母案及各 Client 修訂從 1 起算。兩個 PATCH 成功均回 200，包含新 `revision` 與字串 `auditId`。修訂過期回 409 `revision_conflict`，先重讀清單再確認變更。

### 子案治理（SP3）

使用當期所屬工作區的具名管理會話。下表 A 除 impact 外均指子案。讀取需 `settings.read`，異動需 `project.write`。本文所列欄位均必填。不可見或跨範圍回同形 404 `project_inaccessible`，修訂過期回 409 `revision_conflict`。

| 操作 | 本文及 200 回應 |
| --- | --- |
| `PATCH A/subproject` | `{name,revision}`，回最新子案摘要 |
| `POST A/subproject/archive` | `{reason,revision}`，回封存摘要。母案須待全部子案封存才可封存 |
| `GET A/subproject-access` | 回 `{grants:[Grant]}` |
| `POST A/subproject-access` | `{sourceWorkspaceId,accessClient,revision,independent,denied,rename,archive,reason}`。核對子案修訂，成功使子案修訂加一，回 Grant |
| `PATCH A/subproject-access/{grantId}` | `{revision,independent,denied,rename,archive,reason}`。核對授權修訂，成功只增加授權修訂，回 Grant。撤銷時關閉相應旗標 |
| `GET A/subproject-access/impact?accessClient=ac_audit` | A 指母案，必填來源 Access Client。預覽撤回母案存取的影響，回 `{results:[{projectId,derived,independent,denied}]}` |

Grant 為 `{grantId,sourceWorkspaceId,accessClient,projectId,derived,independent,denied,rename,archive,revision}`。伺服器產生唯一 UUID 字串 `grantId`，固定來源工作區、Access Client 與正式子案 ID。`derived` 唯讀，`independent` 授予獨立存取，`denied` 優先於兩種允許。`rename` 仍限建立者，`archive` 另行授予。關閉獨立授權不會關閉衍生存取。

### 跨 Workspace 移轉子案（SP4）

W 為 `/v1/admin/workspaces/{workspace_id}`，A 為 `W/projects/{project_id}`，此處 project_id 必須是當期子案正式 ID。六個操作都限具名 Workspace 管理員，含兩個 GET，逐端驗工作區範圍的 `project.write`。唯讀、單案權限與消費端 Key 均不足。下表所有本文欄位必填，禁止額外欄位。成功均回 200。

| 操作 | 呼叫端與內容 |
| --- | --- |
| `GET W/transfers` | 來源或目標管理員查本端紀錄，回 `{transfers:[Transfer]}` |
| `GET A/transfers` | 來源預覽，回 `{targets,epoch,revision,runningTasks,requirements,canAcceptImmediately}`。targets 是可選 workspaceId 字串陣列，canAcceptImmediately 是其中兼具管理權的 ID 陣列 |
| `POST A/transfers` | 來源提交 `{targetWorkspaceId,reason,epoch,revision,acceptImmediately}`，必帶 `Idempotency-Key`。布林 false 等待目標決定，true 由兼任管理員一次完成，仍分別驗兩端並記錄雙方同意，決定沿用申請理由 |
| `POST W/transfers/{transferId}/accept` | 目標接受，提交 `{revision,epoch,reason}` |
| `POST W/transfers/{transferId}/reject` | 目標拒絕，提交 `{revision,epoch,reason}` |
| `POST W/transfers/{transferId}/cancel` | 來源取消，提交 `{revision,epoch,reason}` |

POST 直接回 Transfer，包含 `{transferId,projectId,sourceWorkspaceId,targetWorkspaceId,status,epoch,revision,reason,decisionReason,requirements,runningTasks}`。ID 均為字串。epoch、revision 是申請當刻子案的正整數歸屬期與修訂，即使已接受也保留原值。requirements、runningTasks 分別為需求及執行中任務的非負整數筆數。申請及決定的 reason 均須含非空白字元，最多 500 字。reason 保留申請理由，decisionReason 在 pending 時為空字串，決定後記錄理由。每案至多一筆 pending，僅可轉為 accepted、rejected 或 cancelled。待決期間仍由來源管理。拒絕或取消保留配置，封存關閉未決申請。

申請鍵沿用建立規則，單一有效 UTF-8 值，不得全空白或含 NUL。逾時保留原鍵與原內容重送，同鍵異內容回 409 `idempotency_conflict`。決定重送須同一人、同一決定、理由及版本，驗權後回原結果。epoch 或 revision 過期回 409 `revision_conflict`，重讀後重新確認。非法轉換或重複待決回 409 `invalid_state`。格式錯誤回 400 `invalid_request`，未登入回 401 `unauthenticated`，可見但缺管理權回 403 `forbidden`。不存在、越界、錯端或舊投影均回 404 `project_inaccessible`，不得揭露歸屬。

接受交易依序鎖定按 ID 排序的兩端工作區、母案、子案、授權及當地資源，重驗雙方現權、申請、當期歸屬、版本、封存與 Slug 衝突。失敗整筆回滾。成功關閉舊區間，增加 epoch 與子案修訂。當期清單及直接管理查詢排除舊投影。目標從 `GET W/transfers` 找到 accepted 的 projectId，在目標工作區用既有單案或批次 API 重新預覽、配給及明確啟用。舊移轉紀錄不授予當期存取權。

- 保留原母案、外部 ID、來源 Workspace、Access Client、Key 與 lineage。衍生和獨立路徑各自重驗逐 Key 動作與目標限制，明拒優先。更名與封存權歸零，每筆 grant revision 加一。每期新建當地身分映射，禁止以同名身分重綁。A1 → B2 → A3 即使重用投影也不復活角色、發布、配給、訂閱、對話、檔案連結或工具租約。
- HTTP v1、握手 1.0 及消費端欄位不變。原 Key 可依現權查詢，重配啟用前不接新件。修訂單調增加，切換使舊 ETag 與快照失效，遲到回應不能覆寫新版，304 不延長健康證據。
- 送件與移轉依交易提交順序判定。先接受的任務按原快照完成，預留、費率、費用與收據固定於接受時的工作區，重送收據不重扣。移轉先提交則舊配給無效。任務、對話、附件及收據依原任務定位，另驗原主體與目前讀權，目標管理權不含舊資料。

### 單一子案配給

單案配給與批次各列可選填 `accessClient`，省略時選建立者。指定其他母案來源時須有有效獨立授權，僅可配置雙方核准需求的交集。每個來源使用自己的需求版本、當地身分及配給。套用須沿用預覽的來源，授權修訂變動後須重新預覽。

封存後僅允許以 PATCH 收緊既有授權，指定 `denied=true`，並將 `independent`、`rename`、`archive` 全設為 false。這會切斷該來源的歷史讀取，不改寫既有任務或收據。

以下兩個 POST 都限具 `binding.manage` 的現屬工作區具名管理員。單案本文如下，批次格式見下一節。

| 操作 | 契約 |
| --- | --- |
| `W/subproject-bindings/preview` | 傳正式子案 `projectId`、子案 `revision`、`bindings` 陣列。空陣列只查詢，最多 100 項。需求名不得重複。每項必填需求 `name`、當地 `publicationId`、`publicationRevision` 與布林 `enabled`。預覽不寫入 |
| `W/subproject-bindings/apply` | 原樣送回非空預覽請求並附 `previewHash`。重新驗權、版本與資源，成功回新修訂與 `auditId`。僅明確傳 true 才啟用，首次啟用使初建子案生效，之後不自動解除手動暫停 |

兩者成功均回 200，含 projectId、revision、previewHash、publications 與 bindings。publications 只列當地已啟用發布的 publicationId、publicationRevision、alias、agentId。受管 Agent 同時列出該發布固定的 providerId 與 modelId。SP2 不接受 Group 作為配給目標。bindings 列出全部需求的 name、requirementId、requirementRevision、skills、enabled、missing。已配置項另含 bindingId、bindingRevision、publicationId、publicationRevision。預覽指定列另含 proposed。詳見[單案預覽、確認與送件範例](../integration/testdata/subproject/sp2.json)。

格式錯誤回 400 `invalid_request`，未登入回 401 `unauthenticated`，缺權回 403 `forbidden`，不可見回 404 `project_inaccessible`。未知需求、同一發布同時啟用於多項需求或套用時資源不符回 409 `invalid_state`。修訂或預覽雜湊過期回 409 `revision_conflict`，重新預覽後再確認。錯誤物件只含 code、message。

### 批次子案配給（SP3）

沿用上述兩個 POST、具名會話與 `binding.manage`。以頂層 `items` 區分批次與單案，兩種本文互斥。同一工作區一次 1–100 案，依 `projectId` 去重檢查，重複即整批回 400 `invalid_request`。每列沿用對應單案本文並必填布林 `activate`。

1. 預覽送 `{items}`，不寫入。成功列 `result.revision` 為目前子案修訂。伺服器產生 `batchId`（`batch_` 加 43 個 base64url 字元），逐案以 `previewHash` 綁定操作者、批次 ID、子案、啟用選擇、配給與修訂。
2. 套用送 `{batchId,items}`，沿用預覽的批次 ID，各列附原 `previewHash`。`activate=false` 將選取配給存為停用，true 才依逐項 `enabled` 啟用。未選配給與手動暫停維持原狀。
3. 兩者均回 200 `{batchId,results}`。每列依序帶零起算 `index`、`projectId`，以及 `result` 或 `error` 兩者之一。成功的 `result` 為對應單案回應加布林 `activated`（目前儲存的啟用旗標）。套用成功修訂加一，含逐案 `auditId`。失敗只帶 `error:{code,message}`，失權同形 `project_inaccessible`。
4. 套用逐案獨立交易，依來源、母案、子案、授權、資源順序鎖定，同類依完整鍵排序，再驗權、修訂與資源。逐案全成或全敗，稽核 `reason` 含 `batchId`。重送已成功列遭 `revision_conflict` 拒絕。只對失敗列重新預覽、確認並提交。見[共用正反例](../integration/testdata/subproject/sp3.json)。

### 範圍資源

管理路徑皆以 `/v1/admin` 開頭，Project 層級資源一律使用 `/workspaces/{workspace_id}/projects/{project_id}` 前綴（下表以 `W` 表示 `/workspaces/{workspace_id}`，`P` 表示 `W/projects/{project_id}`）。清單先限制範圍，再排序和分頁。

| 方法與後綴 | Body／參數 | 成功回應 |
| --- | --- | --- |
| GET `/workspaces` | 選用 `view=menu` | 200 `{"workspaces":[Workspace 或 {id,name}]}` |
| POST `/workspaces` | `id`, `name`。僅 `superadmin` | 201 Workspace |
| GET／PATCH `W` | PATCH 選用 `name` | 200 Workspace |
| PUT `W/status` | `status`（`active`／`archived`）、`reason`。僅 `superadmin` | 200 Workspace |
| GET `W/projects` | 選用 `view=menu` | 200 `{"projects":[Project 或 {id,workspace_id,name,slug}]}` |
| POST `W/projects` | `name`，選填 `slug`、`background`、`limits`、`policy` | 201 Project |
| GET／PATCH `P` | PATCH 選用 `name`、`background`、`slug` | 200 Project |
| PUT `P/status` | `status:archived`、`reason` | 200 Project |
| GET／PUT `P/setup` | PUT 見下方啟用計畫 | 200 ProjectSetup |
| GET／PUT `P/availability` | PUT 送 `enabled`、`revision` | 200 專案開關 |
| GET／PUT `P/publications/{alias}/availability` | PUT 同上 | 200 Agent 或 Group 開關 |
| PUT `P/policy` | `expected_version`, `policy`, optional `limits`（僅 `superadmin`） | 200 Project |
| PUT `P/cost-budgets/{currency}` | `{expected_version,period,mode,warning_micros,limit_micros}` | 當前週期、門檻設定與 version |
| POST `P/cost-reconciliations` | `{attempt_id,request_id,route_attempt,route_key,status,usage?}` | `{status,ledger_state,reason_code}` |
| GET／PUT `P/release-governance` | PUT 送 `{"enabled":true}` 或 `{"enabled":false}` | 200 ReleaseGovernance |
| GET `W/access-clients` | 具名管理者、Workspace key.issue，僅回可管理全部 Project 的身分 | 200 `{items,revision}` |
| PUT `W/access-clients/{accessClient}` | 同上。傳 name、enabled、grants 與 Workspace revision。完整取代上限，省略的 Project 停權。失去部分管理範圍回 404，版本過期回 409 | 200 `{accessClient,name,enabled,grants,revision}` |
| GET／POST `W/api-keys` | 見[消費端治理管理路由](#消費端治理管理路由) | 200 `{items,revision}`／201 `{key,token}` |
| POST `/providers/{provider_id}/model-changes/preview`、`…/apply` | 具名 provider.read，套用另需 provider.settings.write | [模型批次啟停](workbench-providers-v1.md#模型批次啟停i2) |
| GET／PUT `/providers/…`、`/workspaces/{workspace_id}/provider-grants/…` | 見[Provider 契約](workbench-providers-v1.md) | |
| GET `/nodes` | | 200 `{"nodes":[Node]}` |
| POST `/nodes` | `id`, `name`, `kind`, `mode`, `pool_id`, `capacity`（正整數），選用 `projects`（`[{workspace_id,project_id}]`，預設空陣列）、`enabled`（預設 `true`）、`expires_at` | 201 `{"node":Node,"token":"…","credential":NodeCredential}` |
| PUT `/nodes/{node_id}` | `name`, `kind`, `mode`, `pool_id`, `capacity`，選用 `projects`（省略時沿用）、`enabled`（省略時維持原設定）與 `id`（非空時須與 `node_id` 相同） | 200 Node |
| GET／POST `/nodes/{node_id}/credentials` | POST 選用 `expires_at` | 200 `{"credentials":[NodeCredential]}`／201 `{"credential":NodeCredential,"token":"…"}` |
| POST `/nodes/{node_id}/credentials/{credential_id}/rotate` | 選用 `expires_at` | 201 `{"credential":NodeCredential,"token":"…"}` |
| DELETE `/nodes/{node_id}/credentials/{credential_id}` | | 204 |
| GET `/bootstrap-credentials`、DELETE `/bootstrap-credentials/{credential_id}` | | 200 `{"credentials":[BootstrapCredential]}`／204 |
| GET／PUT `/resource-pools/{pool_id}` | PUT `{"capacity":1}` | 200 ResourcePool |
| GET `/tasks` | 選用 `workspace_id`、`project_id`、`agent_id`、`from`、`before`、`view`、`status`、`reason_code`、`q`、`limit`、`cursor` | 200 `{"tasks":[AdminTask],"next_cursor":"…"}`，有下一頁時才回傳 `next_cursor` |
| GET `/tasks/{id}` | 選用 `workspace_id`、`project_id` | 200 AdminTask |
| GET `/audit` | 選用 `workspace_id`、`project_id`、`after_id`（前頁最後一筆 ID）、`limit`（預設 50、上限 200） | 200 `{"events":[AuditEvent]}` |

**專案啟用計畫**　GET `P/setup` 需 `settings.read`，尚未儲存回 `{"revision":0,"partial":false,"models":[],"agents":[],"resources":[]}`。PUT 需 `project.write`，以完整內容替換計畫，所有欄位必填。例如：

```json
{"expected_revision":0,"template_key":"document","template_version":1,"models":[{"provider_id":"provider-a","model_id":"model-a"}],"agents":[{"agent_id":"writer","revision":0}],"resources":[{"resource_id":"skill-a","revision":1}]}
```

- `template_key` 為 `chat`、`document`、`code`、`automation` 或 `blank`，版本為正整數。每類最多 64 筆，可為空。模型依 W/models 的來源與模型配對，Agent 依 P/agents 的分配 revision（未發布為 0），資源固定平台或同專案可讀的正版本。同一配對或同類 ID 不重複。
- 成功回傳選擇內容，以遞增的 `revision`、最後修改者 `updated_by` 與 `partial` 取代 `expected_revision`。GET 每次按來源權限與現況過濾，若有隱藏或失效參照則 `partial:true`，不提供其明細或數量。須重新核對再替換。PUT 無法選取的參照回 404，修訂不符回 409 `version_conflict`，重新 GET 比較後再送。
- 專案建立後若儲存失敗或結果未知，回原專案 GET 續作。計畫不變更授權、配置、測試或發布狀態，進度由各領域現況重算。

節點的 `projects` 列出允許使用節點的 Project，每一項同時含 `workspace_id` 與 `project_id`。查詢 `project_id` 時必須一併指定 `workspace_id`，否則回 400 `invalid_request`。

Project 為 `{workspace_id,id,name,background,policy_version,limits,policy,model_requests_used,model_requests_reserved,status,status_reason,status_changed_at,created_at}`。Policy 與 limits 的共用形狀如下。預設空陣列／零，`max_concurrency:0` 暫停派工。每個 allowlist 精確比對識別碼。`expected_version` 落後回 409 `version_conflict`。預算、限制、政策與 Project 狀態都在 Project 上，沒有跨 Workspace 共用的設定。

```json
{
  "capabilities": ["summarize"],
  "tools": ["records.read"],
  "resource_pools": ["shared"],
  "model_ids": ["summary-v1"],
  "max_concurrency": 1,
  "model_request_budget": 40
}
```

Workspace 為 `{id,name,status,created_at}`，`status` 為 `active` 或 `archived`。封存 Workspace 會封存其下所有 Project。Node 包含 NodeStatus 欄位，加上 `capacity`、`projects`、`enabled`。AuditEvent 可含 `actor`、`credential_id`、`target_actor_id` 與 `reason_code`。`superadmin` 可查閱緊急登入理由。

Project 的 `id` 由系統產生，格式為 `prj_` 加 UUID，永久不變。管理路徑只用正式 ID。選填的 `slug` 在 Workspace 內唯一，長度 3–63，符合 `^[a-z0-9]+(-[a-z0-9]+)*$`。具名管理者修改後舊值立即失效，PATCH 省略保留，`null` 清除。

開關限具名管理者。GET 需 `settings.read` 或 `release.publish`，PUT 專案需 `project.write`，PUT 目標需 `release.publish`。先讀 `projectId`、`status`、`enabled`、`affectedAliases` 及 Workspace 共用的 `revision`，目標另含 `alias`、`kind`、`targetId`。PUT 送 `{"enabled":false,"revision":42}`，回傳更新後的同型資料。版本過期回 409 `version_conflict`。Group 開關不改成員設定，停用 Agent 也會影響包含它的 Group 選員。

模型只由 Provider ID 加 Model ID 識別，價格版本掛在 Provider 模型上（見[模型成本、預算與對帳](#模型成本預算與對帳)），Project 沒有自己的模型登錄。

### 機器憑證期限與輪替

Workspace API Key 以 `id` 識別當前憑證，以 `lineageId` 管理譜系。另含 `workspaceId`、`name`、`createdAt`、`expiresAt`、`revokedAt`、`lastUsedAt`、`maskedKey`、`grants`、`revision`。NodeCredential 使用 `id`、`node_id`、固定用途 `node`、`issued_at`、`expires_at`、`revoked_at` 與 `last_used_at`。節點憑證預設期限為 365 天。

輪替核發同一範圍的新憑證，回應只提供一次 token。各自到期或撤銷前可並行使用。到期或撤銷後，下一次使用該憑證回 401。

部署設定的額外 bootstrap Bearer 可放在 `GATEWAY_ADMIN_CONFIG.bootstrap_tokens`，每筆為 `{"token":"…","expires_at":"…"}`。可和 `GATEWAY_BOOTSTRAP_TOKEN` 並行，並透過 BootstrapCredential 清單確認最後使用時間，再撤銷舊 token。此清單只回傳 ID、用途、期限、最後使用及適用時的緊急操作者 ID。依已失效憑證建立的 cookie 也會在該憑證失效後被拒絕。

### 管理清單的唯讀欄位

`GET W/projects` 需要 `project.write` 或 `settings.read`。選單回傳 `id,workspace_id,name,slug`，唯讀清單另含 `status`。只有在該 Workspace 有寫入權才提供完整設定。

`GET W/api-keys` 依當前 Workspace 判斷權限。僅具 `settings.read` 時，項目只包含本次清單用的 `id`（如 `row-1`）、`workspaceId,name,environment,status,createdAt,expiresAt,lastUsedAt,revokedAt,grants`。每筆授權只顯示 `projectId,enabled`，`actions,targets` 固定為空陣列。清單不含譜系、真實 Key ID、遮罩片段、負責人或限制設定。角色在其他 Workspace 的管理權不會擴大本次回應。同一譜系只要任一授權不在可見範圍，整筆排除。

### 消費端治理管理路由

以下路徑以 `/v1/admin` 開頭。角色不足回 403，角色允許但資源超出有效作用域回 404。`superadmin` 擁有各治理動作。`workspace admin` 在授予的範圍內取得 `key.approve`、`key.suspend`、`key.review`。`audit` 以 `audit.read` 讀取複核。資安人員可由角色指派的 `permissions` 獲得 `key.leak.report`。

| 方法與後綴 | Body／參數 | 成功回應 | 權限 |
| --- | --- | --- | --- |
| GET `W/api-keys` | 清單 | 200 `{items,revision}` | `key.issue` 或 `settings.read` |
| GET `W/api-keys/{lineage}` | 單筆 | 200 Key | `key.issue` |
| POST `W/api-keys` | 非正式核發，見下方 | 201 `{key,token}` | `key.issue` |
| PATCH `W/api-keys/{lineage}` | `revision`，選填 `name`、`owner`、`owningTeam`、`description`、`rateLimitRps`、`maxConcurrency`、`grants` | 200 Key | `key.issue` |
| POST `W/api-keys/{lineage}/rotate` | `revision`，選填 `expiresAt`、`overlapDays` | 201 `{key,token}` | `key.issue` |
| POST `W/api-keys/{lineage}/revoke` | `revision` | 200 Key | `key.issue` |
| POST `W/api-keys/{lineage}/suspend`、`W/api-keys/{lineage}/resume` | `revision`、`reason` | 200 Key | `key.suspend` |
| PUT `P/status` | `status:archived`、`reason` | 200 Project | `project.write` |
| POST `/actors/{actor_id}/offboard` | `reason` | 200 `{revoked_sessions,revoked_assignments,handover_keys}`，值為筆數 | `superadmin` |
| POST `W/api-keys/{lineage}/claim` | `revision`，選填 `owningTeam` | 200 Key | `key.issue` |
| GET `/key-reviews` | 選用 `workspace_id`、`status` | 200 `{reviews:[KeyReview]}` | `key.review` 或 `audit.read` |
| POST `W/key-reviews/{review_id}/attest` | `revision`、`outcome`（`keep`、`revoke`）、`note` | 200 KeyReview | `key.review` |
| POST `/security/leaked-tokens` | 待比對的憑證欄位 `token`、`source` | 200 `{matched:true,keyId,lineageId}` 或 `{matched:false}` | `key.leak.report` |
| GET `/governance-settings` | | 200 GovernanceSettings | `settings.read` |
| PUT `/governance-settings` | GovernanceSettingsUpdate | 200 GovernanceSettings | `governance.settings.write` |

事件訂閱、投遞與重送使用[消費端事件 v1](consumer-events-v1.md)。

#### Workspace API Key 欄位與輪替

Key 與申請單管理限具名身分，權限須涵蓋 Workspace。從清單或明細取當前 `revision`，寫入缺版本回 400，舊版本回 409 `revision_conflict`。同 Workspace 的專案與開關也可能推進版本，請重讀後人工核對差異。授權驗證與替換在同一交易完成。

- 清單每譜系只列目前版本，`lineageId` 與憑證 `id` 各自產生。`lastUsedAt` 取譜系最近使用時間。`status` 依 `revoked`、`expired`、`suspended`、`active` 判定，另含 `suspendedReason` 與 `handoverState`（`none`、`pending`、`suspended_pending`）。
- 輪替限有效且無待交接的譜系。`overlapDays` 須為正整數，治理預設 14 天、上限預設 90 天。新版本以 `supersedesKeyId` 指向前任，沿用授權、主體、環境、負責人及流量限制。舊版本排定 `revokeAfter`，到期或重疊期結束後不得再用。輪替完成事件為 `key.rotation_completed`。
- 核發及輪替只回傳一次 `token`，回應 `Cache-Control: no-store`。讀取僅有遮罩。暫停或撤銷整個譜系會阻擋所有版本在各專案的新請求，包含讀取成果。撤銷不可逆，已受理的工作依原流程處理。

#### 中繼資料與核發審核

`POST W/api-keys` 必填 `revision`、`name`、`environment`（`non_prod`）、`owner`、`owningTeam` 及 `grants`。選填 `description`、`expiresAt`、`rateLimitRps`、`maxConcurrency`。流量限制為非負整數，0 表示不設 Key 上限。非正式期限預設及上限為 `non_prod_max_days`（初值 30 天）。直接核發 `prod`、變更環境或 PATCH 擴大正式授權回 403 `approval_required`。

`grants` 每列包含正式 `projectId`、`enabled`、`actions`、`targets`，`createSubproject` 填 false。建立權由母案管理員對 Access Client 設定，不能用 Key 的授權列開權。核發至少啟用一個 active 專案。重複 ID 回 400，跨 Workspace 回 404，不能啟用封存專案。PATCH 省略保留，提供陣列則整份替換，`null` 無效。`"grants":[]` 撤回全部專案授權，保留譜系及原有任務歸屬。移除專案會撤回該列權限，其他專案須一併送回。[逐專案授權](agent-consumers.md) · [核發範例](../docs/guides/consumer-key-governance.md)

| 方法與後綴 | Body／參數 | 成功回應 | 權限 |
| --- | --- | --- | --- |
| POST `W/key-requests` | `revision`、`name`、`environment:prod`、`owner`、`owningTeam`、`description`、`grants`，選填 `expiresAt`、`replacesLineageId` | 201 KeyRequest | `key.issue` |
| GET `W/key-requests` | 選填 `status` | 200 `{items,revision}` | `key.issue` 或 `key.approve` |
| POST `W/key-requests/{request_id}/approve` | `revision`，選填 `note` | 200 KeyRequest | `key.approve`，且非申請人 |
| POST `W/key-requests/{request_id}/reject` | `revision`、`reason` | 200 KeyRequest | `key.approve`，且非申請人 |
| POST `W/key-requests/{request_id}/issue` | `revision` | 201 `{key,token}` | 具 `key.issue` 的原申請人 |

KeyRequest 除申請欄位外含 `id`、`workspaceId`、`status`、`requestedBy`、`decidedBy`、`decidedAt`、`reason`、`requestExpiresAt`、`keyId`。`expiresAt` 為 Key 期限，`requestExpiresAt` 為申請單期限。

申請建立為 `pending`，核准後為 `approved`，駁回為 `rejected`。等待審核與核准後等待領取各有 `request_ttl_days` 的時限，預設 7 天，逾時轉為 `expired`。領取成功轉為 `issued`。自行核准或駁回回 403 `self_approval_forbidden`，非申請人領取回 404，重複領取回 409 `invalid_state`。

申請人須以原送件的具名管理身分領取。其他身分（含同一 Workspace 的其他管理者）領取回 404 `not_found`。

同範圍輪替沿用原譜系且免審。由測試環境改為正式環境時，建立帶 `replacesLineageId` 的新申請，核發的新 Key 屬於新譜系，原譜系使用到管理者撤銷。

#### 暫停、Project 狀態、交接與複核

暫停與恢復需要原因並寫入稽核。恢復只適用暫停中的 Key，交接逾期所致的暫停須先接手，否則回 409 `invalid_state`。Project 具有 `status`、`status_reason`、`status_changed_at`。初始狀態為 `active`，未變更狀態時相應欄位為 `null`。Project 可在 `active` 與 `suspended` 之間切換，也可從兩者轉為 `archived`。暫停期間可讀既有任務，建立新任務或租約回 403 `project_suspended`。封存後 Project 唯讀，只停用此專案的授權，其他專案仍可使用同一譜系，再嘗試改變狀態回 409 `invalid_state`。

離職依序撤銷會話、撤銷角色指派，再將該負責人的有效 Key 置為 `pending` 並發出 `key.handover_pending`。重送取得相同結果。接手時將負責人改為呼叫者。待交接逾期先暫停，原因 `handover_overdue`，狀態改為 `suspended_pending`，再於撤銷寬限期結束時以 `handover_abandoned` 撤銷。

每個有效譜系有一筆待複核項目，`KeyReview` 包含 `id`、`workspace_id`、`lineage_id`、`due_at`、`status`（`due`、`overdue`、`done`）、`attested_by`、`attested_at`、`outcome`、`note`。確認前，確認資訊為 `null`。到期前 14 天發出 `review.due`，寬限期滿仍未確認則以 `review_overdue` 暫停並發出 `review.overdue`。確認 `keep` 重算下次到期，確認 `revoke` 以 `review_revoked` 撤銷該譜系所有有效 Key。稽核匯出增加 `key_review` 類別。

閒置按 `lastUsedAt` 計算，從未使用時採 `createdAt`。達通知門檻發出 `key.idle`，達暫停門檻時以 `idle` 暫停。每支 Key 的各門檻在再次使用後重置。期限前 30、7、1 天各發出一次 `key.expiring`。試跑只列出將受影響的 Key。

#### 外洩通報

通報命中時，撤銷該 Key 整個譜系，稽核原因為 `leaked`，發出 `key.leaked`。其他格式、未命中及節點憑證均回 `{matched:false}`。稽核只保存憑證雜湊前 8 碼、來源與結果。憑證只供當次比對，日誌、稽核或事件均省略原值。新格式見[檢查碼附錄](#workspace-api-key-檢查碼)。

#### 治理設定

PUT 本文 `{"expected": <GET 取得的完整 GovernanceSettings>, "settings": <完整新 GovernanceSettings>}`。兩份設定皆必填，天數為正整數，輪替重疊期預設不得超過上限，違反回 `400 invalid_request`。寫入時原子比對全部舊值，不符回 `409 version_conflict` 且不更新。衝突時重新 GET 比較後再確認。成功或回應遺失時先 GET 核對生效值，不自動重送。治理設定變更寫入稽核。完整設定的預設值如下。

| 欄位 | 預設值 |
| --- | --- |
| `non_prod_max_days` | 30 |
| `rotation_overlap_default_days`、`rotation_overlap_max_days` | 14、90 |
| `request_ttl_days` | 7 |
| `handover_suspend_days`、`handover_revoke_days` | 14、30 |
| `review_prod_days`、`review_non_prod_days`、`review_grace_days` | 90、180、14 |
| `idle_prod_notify_days`、`idle_prod_suspend_days` | 90、120 |
| `idle_non_prod_notify_days`、`idle_non_prod_suspend_days` | 30、45 |

### 公司 Agent 目錄與 Project Agent

以下路徑皆以 `/v1/admin` 開頭。`superadmin` 維護 `/company-agents` 目錄。Project 範圍的 Agent 配置位於 `/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}`，由 `workspace admin` 與 `workspace manager` 依動作管理。CompanyAgent 與 Project Agent 各自帶有遞增的 `revision`。

| 方法與路徑 | Body／參數 | 成功回應 |
| --- | --- | --- |
| `GET /company-agents` | | 200 `{"agents":[CompanyAgent]}` |
| `POST /company-agents` | CompanyAgent，`enabled` 必填 | 201 CompanyAgent |
| `GET /company-agents/{agent_id}` | | 200 CompanyAgent |
| `PATCH /company-agents/{agent_id}` | 欲更新的欄位，`id` 固定 | 200 CompanyAgent |
| `DELETE /company-agents/{agent_id}` | 移除 Project 配置並保留 ID | 204 |
| `GET P/agents` | | 200 `{"assignments":[Assignment]}` |
| `GET P/agents/{agent_id}` | | 200 Assignment |
| `PUT P/agents/{agent_id}` | 必填 `allow_project_customization`，可一併設定 `agent_resource_delegation` | 200 Assignment |
| `PATCH P/agents/{agent_id}` | 更新獲委派的 `domain_instructions`、`skills` 或 `agent_resources` | 200 Assignment |
| `DELETE P/agents/{agent_id}` | | 204 |

`P` 為 `/workspaces/{workspace_id}/projects/{project_id}`。

下例為 `POST /v1/admin/company-agents` 的主體。先建立 Workspace `ws-notes` 與 Project `prj_019b4a2e-7c12-7000-8000-123456789abc`，在 Project 政策允許能力 `notes.summarize`、工具 `notes.read`、模型 `assistant` 及預定資源池。在 Provider 登錄啟用的模型並授權給 Workspace，再讓支援同一路由的節點報到。[模型與節點設定](agent-nodes-v1.md#gateway-配置與報到)

```json
{
  "id": "notes-summary",
  "name": "筆記摘要",
  "enabled": true,
  "capability": "notes.summarize",
  "provider_id": "notes-provider",
  "model_id": "assistant",
  "model_route": "gateway",
  "model_requests": 2,
  "tools": ["notes.read"],
  "harness": "依核准的流程摘要筆記。",
  "skills": ["notes.format", "notes.review"],
  "pricing": {"kind": "fixed", "amount_minor": 125, "currency": "TWD"}
}
```

公司 Agent 必須指定一組 `provider_id` 與 `model_id`。`model_route` 可為 `gateway`、`node_direct` 或 `external`。前兩種使用 Provider 模型所設定的對應路由，並需要正整數 `model_requests`。`external` 指向 MCP AI Manager Provider 宣告的模型或能力，`model_requests` 為 `0`。`harness` 是平台指示文字，`tools` 和 `skills` 是核准的 ID 陣列。短暫停用使用 `PATCH /v1/admin/company-agents/notes-summary` 並送出 `{"enabled":false}`，原分配會保留。

以 `PUT /v1/admin/workspaces/ws-notes/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/agents/notes-summary` 送出 `{"allow_project_customization":false}` 即完成分配。管理端 Assignment 包含 `workspace_id`、`project_id`、`agent_id`、`provider_id`、`model_id`、`allow_project_customization`、`customization` 與 `agent`。Gateway 從公司目錄填入 Provider／Model 組合並確認 Workspace 授權。`agent` 為目錄項目，`customization` 的初始值為 `{"domain_instructions":"","skills":null}`。

`superadmin` 可將 `allow_project_customization` 設為 `true`，讓 Project 管理者對同一路徑送 `PATCH`。要寫入 `domain_instructions`，也須由 `superadmin` 開啟預設為 `false` 的 `agent_resource_delegation.write_domain_instructions`。總開關關閉時，PATCH 回 `403 forbidden`。總開關開啟但領域指示分項關閉時，帶有領域指示字串的 PATCH 回 `403 policy_denied`。

省略欄位沿用原值。領域指示獲委派時，可送 `{"domain_instructions":"採用專案詞彙。","skills":["notes.format"]}`，也可送空字串清除文字。`skills:null` 繼承平台清單，`skills:[]` 選擇零個 Skill，非空陣列須為平台核准的子集。關閉領域指示分項會清除目前分配的領域指示。關閉總開關會清除全部自訂並撤回所有分項委派。能力、模型、路由、工具、平台 Harness 與費率只由平台管理。 [分項委派設定](agent-resources-v1.md#配置擴充)

免費計價使用 `{"kind":"free","amount_minor":0,"currency":""}`。固定計價使用 `kind: "fixed"`、正整數最小貨幣單位 `amount_minor`、三個大寫英文字母的 `currency`。任務成功時依送件快照在同一交易結算一次。改價適用於後續新任務，失敗、取消及重送原任務或原完成請求均不會增加費用。受管模型請求額度按節點模型契約獨立計量。[模型呼叫與額度](agent-nodes-v1.md#受管模型呼叫)

#### 配置治理與版本

目錄的目標路徑為 `B=/company-agents/{agent_id}`，Project Agent 為 `B=/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}`。以下路徑沿用 `/v1/admin` 前綴。

| 方法與路徑 | 請求 | 成功回應 |
| --- | --- | --- |
| `GET /release-inbox` | 選用 `workspace_id`、`project_id`（須與 `workspace_id` 同時指定）、`limit`、`cursor`，或以 `view=counts` 省略分頁 | 200 ReleaseInbox |
| `GET B/drafts` | 選用 `limit`、`before_draft_id` | 200 `{drafts:[ReleaseDraft],next_before_draft_id?}` |
| `POST B/drafts` | `{base_revision,change_reason_code,settings}` | 201 ReleaseDraft |
| `GET B/drafts/{draft_id}` | | 200 ReleaseDraft |
| `PATCH B/drafts/{draft_id}` | `{expected_draft_version,base_revision?,change_reason_code?,settings?}` | 200 ReleaseDraft |
| `POST B/drafts/{draft_id}/preflight` | `{expected_draft_version}` | 200 ReleasePreflight |
| `POST B/drafts/{draft_id}/approve` | `{expected_draft_version}` | 200 ReleaseReview |
| `POST B/drafts/{draft_id}/reject` | `{expected_draft_version}` | 200 ReleaseReview |
| `POST B/drafts/{draft_id}/publish` | `{expected_draft_version}` | 200 ReleaseRevision |
| `GET B/revisions` | 選用 `limit`、`before_revision` | 200 `{revisions:[ReleaseRevision],governance_enabled,next_before_revision?}` |
| `GET B/revisions/{revision}` | | 200 ReleaseRevision |
| `POST B/revisions/{revision}/restore` | `{base_revision,change_reason_code}` | 201 ReleaseDraft |
| `GET B/agent-revisions`、`GET B/agent-revisions/{revision}` | Project Agent 專用，清單參數同版本歷史 | 200 相關目錄版本的清單或單筆 |
| `GET/PUT P/release-governance` | 同上 | 200 ReleaseGovernance |

- **ReleaseDraft** 包含 `target`、`draft_id`、`draft_version`、`base_revision`、`change_reason_code`、`author_id`、`updated_at`、`settings` 與 `state`（`draft`、`approved`、`rejected`、`published`），以及適用時的 `preflight`、`review`、`published_revision`、`restored_from_revision`。目錄目標的 `target` 為 `{agent_id}`，Project Agent 也包含 `workspace_id`、`project_id`。從未有過版本的目標用 `base_revision:0`。目錄 `settings` 使用 CompanyAgent 的設定欄位，識別碼取自路徑。分配 `settings` 使用 `{allow_project_customization,agent_resource_delegation,customization:{domain_instructions,skills,agent_resources}}`。草稿的 `settings:null` 表示移除。PATCH 的 `settings` 取代整份候選設定。更新至少一個欄位，傳入目前生效的 `base_revision` 可重設基準。編輯與重設基準均遞增草稿版本。
- **ReleasePreflight** 以 `preflight_id` 關聯 `draft_id`、`draft_version`、`base_revision`、`author_id`、`at`、`change_reason_code`。回應包含 `affected_workspaces`、`changes:[{field,before,after}]`、`workspace_checks`、`approval_required`、`blocked`。Workspace 檢查包含變更前後的原因代碼、適用的模型出口與版本、工具及費率。對啟用的 Workspace，候選配置的政策或模型未就緒會阻擋發布。首次預檢維持草稿版本。已預檢的依賴或審查授權改變時，重跑會產生新草稿版本並要求重新取得當版核准。後續操作使用預檢回傳的 `draft_version`。
- **ReleaseReview** 包含 `draft_id`、`draft_version`、`preflight_id`、`actor_id`、`actor_role`、`scope`（實際使用的指派範圍）、`at`、`reason_code`（`approved` 或 `rejected`）及 `change_reason_code`。審查需要具名管理者，草稿作者或編輯者無法審查自己的草稿。擴權與改價須核准。已駁回的版本須編輯成新版本才能再次預檢與送審。
- **ReleaseRevision** 包含 `target`、`revision`、`published_at`、`change_reason_code`、`deleted`，以及適用時的 `previous_revision`、`restored_from_revision`、`published_by`、`draft_id`、`draft_version`、`settings`、`preflight` 與 `review`。回復從指定歷史版取出內容建立草稿，經過同一套預檢與審查後發布為新版本。目錄移除會同時移除各 Project 的配置，回復目錄後可分別回復各項配置。兩種清單的 `limit` 預設 50、上限 200。草稿依更新時間及 ID 由新到舊排列，版本依 revision 由大到小排列。
- **ReleaseGovernance** 回傳 `{enabled,global_enabled,project_enabled,project_id?}`。預設允許直接寫入並保留每次設定異動的版本。`superadmin` 可先對測試 Project 設 `enabled:true`，使該 Project 的分配及已分配到該 Project 的目錄設定走草稿。啟用後，既有 POST、PUT、PATCH、DELETE 回 409 `invalid_state`。即使只持 Workspace 範圍指派，在自己的版本清單也能以 `governance_enabled` 確認該目標是否受治理。

草稿異動、預檢、審查與發布需要具名管理者，草稿作者與編輯者皆可追溯。目錄草稿由 `superadmin` 處理。Project Agent 的新增、移除或委派異動需要目標範圍的 `superadmin` 指派。具有效委派的 Project 管理者可處理已委派的領域指示與 Skill。稽核角色可依範圍查發布歷史及核准的結構化差異，完整設定與指示文字依配置治理權限投影。Project Agent 的目錄歷史只回在該 Project 生效過的關聯版本，影響範圍也限該 Project。發布稽核使用 `revision.approve`、`revision.reject`、`revision.publish` 或 `revision.rollback`，包含草稿、變更原因及適用的版本關聯。

**ReleaseInbox** 回傳 `{scope,observed_at,assignment_count,pending_review_count,drafts,next_cursor?}`。分配數以已生效的 `(project_id,workspace_id,agent_id)` 為單位，停用 Agent 時仍保留原分配。待審指已有當版、當基準的預檢，要求核准、沒有阻擋，且該預檢尚無核准或駁回紀錄的未發布草稿。草稿作者仍可看到自己的待審項目，審查時沿用具名、作者與編輯者檢查。審查及發布會重新檢查預檢依賴。

管理者可查詢有效角色指派範圍的聯集，或選用 Workspace 與 Project 篩選。公司草稿只供 `superadmin` 查看，其餘管理者只看可自訂且仍開放委派的 Project Agent 草稿。缺少管理角色回 403，指定範圍不存在或超出授權回 404。

分配數、待審總數及當頁清單取自同一資料庫快照。每筆清單回傳 `target`、`agent_name?`、`draft_id`、`draft_version`、`change_reason_code` 與 `updated_at`。清單依 `updated_at`、`draft_id` 由大到小排列。每頁預設 50 筆，範圍 1–200。下一頁沿用篩選條件並將 `next_cursor` 原樣帶入 `cursor`。每一頁會重新核對授權與目前集合。使用 `view=counts` 時 `drafts` 為空陣列，並省略 `next_cursor`。

草稿版本、基準版本或預檢依賴變動回 409 `version_conflict`。重讀目前設定與草稿後可重設基準或再次預檢。缺少目前預檢、有效核准，或遭駁回回 409 `invalid_state`。角色不足、自核或匿名審查回 403 `forbidden`，超出授權範圍回 404 `not_found`。

##### 公司 Agent 責任人與用途

- 公司草稿的 `settings.lifecycle` 接受 `owner_actor_id` 與 `purpose`。責任人使用 Gateway 以驗證過的 LDAP `(目錄 URL, subject)` 建立的穩定 actor ID。新指派須用登錄過的企業 actor ID。用途是非空白文字，上限 1,000 個 UTF-16 碼元。
- 寫入需要具名全域 `superadmin` 的 `agent.lifecycle.edit`。建立草稿時，省略的欄位繼承生效版本，無版本時使用 `null`。更新草稿時，省略的欄位繼承該草稿。個別欄位可傳 `null` 清除。設定沿用草稿版本檢查、預檢、發布及回復流程。回復舊版或重設基準若會改變責任人或用途，同樣須具編輯權限。目錄 PATCH 保留兩欄，移除含有這些資料的 Agent 須走草稿。
- 單筆公司 Agent 以 `lifecycle_supported: true` 回報支援。須具覆蓋公司範圍的 `superadmin` 或 `audit` 指派，且帶 `agent.lifecycle.read`，才可在有資源權限的讀取回應查到欄位。單筆目錄回傳 `lifecycle`，可讀完整設定的草稿與發布版本回傳 `settings.lifecycle`。只有欄位讀權的歷史查詢在版本物件加上 `lifecycle`。授權投影一律使用 `{owner_actor_id, purpose}`，單欄 `null` 代表未設定。讀權撤回後，回應省略欄位與預檢差異。
- 草稿、發布及回復的稽核事件包含 Agent、草稿版本、適用的生效版本、操作者、時間及變更原因。具 `agent.lifecycle.read` 的讀者可在稽核查詢或有權匯出的事件收到 `lifecycle_change`，其中包含基準版本、實際授權範圍，以及 `lifecycle.owner_actor_id` 和 `lifecycle.purpose` 的原值與新值。讀取與編輯權限可透過既有 grant 撤權入口獨立撤銷。

#### 執行與費率快照

公司版本、分配版本與執行快照都保存 `provider_id` 與 `model_id`。Gateway 將公司目錄的組合更新為新的分配版本，既有版本保留發布時的值。Project 分配草稿如附上識別值，必須同時指定兩欄並符合目前的公司目錄。還原分配以歷史版的自訂內容建立草稿，模型採目前的公司組合。

送件時一併保存 `agent_revision`、`assignment_revision`、`policy_version`、執行設定與費率快照。已接受任務沿用快照結算，仍符合送件授權的相同請求重送會取得原任務。政策、金鑰、Workspace 及節點撤權沿用現有檢查點。分配撤銷或目錄停用會在既有撤權檢查點生效，工具簽發與消費也會檢查目前目錄的工具授權。

#### Agent 版本試跑

試跑操作要求具名人員及目標 Project 的 `evaluation.run`。缺少動作回 403，目標超出指派範圍、未加入隔離範圍或查無資料回 404。Gateway 的 `AdminConfig.EvaluationScopes`（命令列設定 `GATEWAY_ADMIN_CONFIG.evaluation_scopes`）列出專供試跑使用的 `{workspace_id,project_id}`。空陣列停用入口。隔離 Project 應配置評測專用的模型帳戶及憑證。

所有路徑沿用 `/v1/admin` 前綴。表中的 `E` 代表 `/workspaces/{workspace_id}/projects/{project_id}/publication/agents/{agent_id}/evaluation`。

| 方法與路徑 | 請求 | 成功回應 |
| --- | --- | --- |
| `GET /company-agents/{agent_id}/evaluation` | | 200 `{enabled,scopes:[{project_id,workspace_id,project_name,workspace_name,can_run}]}` |
| `GET E/suite` | | 200 目前案例集。無案例集回 `{suite_revision:0,cases:[]}` |
| `PUT E/suite` | `{expected_suite_revision,cases}` | 200 新案例集，含 `suite_id`、`suite_revision`、`saved_by`、`saved_at`、`cases` |
| `POST E/quotes` | `{suite_revision,workbench_target,baseline,candidate}` | 200 執行定義、`quote_token` 與 `expires_at` |
| `POST E/runs` | `{quote_token}` | 202 試跑，含 `run_id`、`execution_kind:"evaluation"` 與目前狀態 |
| `GET E/runs` | 選用 `limit`（1–200，預設 50）及 `before_run_id` | 200 `{runs,next_before_run_id?}`，依送出時間由新到舊 |
| `GET E/runs/{run_id}` | | 200 試跑。完成或中斷時附 `cases`、`costs`、`estimated_impact` |

- 案例集寫入使用完整陣列與樂觀鎖，首次 `expected_suite_revision:0`。成功建立不可變的新版本。可保存 0–20 筆案例，試跑至少需要一筆。案例固定 `case_id`、名稱、`input_kind`（`synthetic` 或 `approved_deidentified`）、JSON 物件 `input`、`match`（`contains` 或 `equals`）及 `expected`。判定比對原始文字，保留大小寫及空白。工具替身包含既有工具 ID、函式名稱、說明、參數 schema 與固定 JSON 回覆。
- `workbench_target` 使用 `{type,id}`。兩個版本參照各使用 `{revision}` 或 `{draft_id,draft_version}`，指向同一 Project 的不同清冊版本或草稿，且都須包含指定目標與 Agent。草稿須為當前版且尚未發布。試跑採用各版本的 Harness、Skill、工具、`provider_id`、`model_id` 與請求上限。兩版都須使用 Gateway 代理，各有 1–8 次模型請求上限，並具現行政策授權、可計價的主路由與 token 上限。內建 Chat Worker 執行模型與工具回合，工具回合只取已保存的替身回覆。
- 預估固定 `target`、案例集版本與數量、政策版本、兩版模型與費率版本、工具識別碼及試跑費用。預估自發出起十分鐘內有效。首次送出會重驗版本、案例、模型、價格與政策，任何變動回 409 `evaluation_quote_stale`。確認權杖綁定送出者及目標，已接受的同一權杖可查回原試跑。每個隔離 Workspace 同時容納一筆排隊或執行中的試跑，忙碌回 409 `evaluation_scope_busy`。試跑狀態為 `queued`、`running`、`completed`、`interrupted`，分別有 15 分鐘排隊及 10 分鐘執行期限。中斷後保留已確認結果與可能已送出的費用紀錄。可能已送出的模型呼叫維持待對帳。
- 費用依送出者、Project、Workspace、Agent、版本、案例與幣別歸帳。首輪估計採每版每案例一次請求的保守輸入估算與輸出上限。上限採全部可用模型請求乘以核准的輸入、輸出 token 上限。費率金額提供精確字串 `amount_micros` 與向上取整的 `amount_minor`。供應商回報 token 乘以該次快照費率是模型費用估計。用量不明、超過核准上限或可能送出時，總費用保留 `null`，並列已知小計與待對帳上限。正式任務、節點領件、任務費、模型帳本、Project 配額與公司營運統計使用原有正式執行資料。
- 結果含逐案例兩版的 `passed`、`failed`、`skipped` 或 `error`、原因、模型用量與選用的輸出節錄。影響估計以兩版都有通過或未通過判定的案例為分母，附缺漏數與計算時間。試跑輸入與輸出節錄保存 30 天。案例集的使用中版本保留，舊版本被取代後保存 30 天。到期清理加密內容，保留執行狀態、判定、帳務與稽核中繼資料。稽核以 `request_id` 關聯案例集或試跑，涵蓋案例讀寫、試跑送出與結束、結果讀取、費用結算。

### 管理任務查詢

傳入 `limit`、`cursor`、`status`、`reason_code`、`q`、`agent_id`、`from`、`before` 或 `view=statistics` 即啟用分頁。分頁時 `limit` 預設 50，範圍 1–200。任務依 `created_at` 由新到舊排序，同一時間依 `task_id` 遞增。查詢下一頁時沿用篩選條件，並將 `next_cursor` 原樣帶入 `cursor`。

`status` 與 `reason_code` 分別精確比對任務狀態與原因。`q` 去除前後空白後，以不分大小寫的子字串比對 `task_id`、`capability`、`workspace_id`、`project_id`、`attempt.node_id` 或 `reason_code`（含即時計算的排隊原因）。無效的 `limit`、`cursor`、`status`、`reason_code` 或 `q` 回 400 `invalid_request`。

`from`（含）與 `before`（不含）為 RFC 3339 時間，依任務建立時間篩選。`agent_id` 比對送件時的公司 Agent ID，省略涵蓋所有任務，`agent_id=` 只取沒有公司 Agent ID 的任務。`view=statistics` 使用與統計相同的授權範圍，回傳 403 或 404 的條件與統計相同。[公司營運統計](#公司營運統計)

清單與明細皆依角色指派與範圍授權。明細依任務 ID 查單筆，查無或超出範圍回 404 `not_found`。AdminTask 包含任務與 attempt 的中繼資料。attempt 的 `worker_pool`、`worker_slot`、`worker_provider_id` 與 `worker_model` 記錄實際領件群組，未記錄的欄位回 `null`。值班投影省略 `user_id`。原主體可透過消費端 API 查詢結果參照。

`GET /v1/admin/tasks` 的清單項目包含 `execution_summary`。

- `provider_id`、`model_id` 取自與 `effective_agent_id` 對應的最近領件租約。備援尚在等待下一次領件時顯示前一次嘗試。任務可使用診斷所記錄的模型 ID，Provider 或模型無記錄時各自為 `null`。首次領件前兩者皆為 `null`。
- `duration_ms` 為各次租約持有時間的總毫秒數，捨去不足 1 毫秒的尾數。每次從 `claimed_at` 計至 `reclaimed_at`。仍在執行或取消中的未回收租約計至查詢時間與租約到期時間中較早的一點。領件前、各次嘗試之間的排隊或等待補充時間在租約之外；未領件或任一次缺少有效時間時回 `null`。
- `input_tokens`、`output_tokens` 是各自的已回報小計，使用十進位字串。彙總同一任務所有嘗試下未釋放的模型帳本列，每筆 `(attempt_id, request_id, route_attempt)` 只計一次。該方向沒有已回報數值時為 `null`，實測零為 `"0"`。歷史收據若缺少帳本用量，維持未知。

#### 目前配置與任務快照

`GET /v1/admin/tasks/{id}/agent-configuration` 開放具對應動作的管理角色。選用 `workspace_id` 與 `project_id`，指定 Project 時須同時指定 Workspace。依任務本身的 Workspace、Project 與當次有效角色指派限域。角色不符回 403 `forbidden`。超出授權範圍、查詢範圍與任務不符或任務不存在均回 404 `not_found`。

回應包含 `task_id`、`project_id`、`workspace_id`、已記錄的 `agent_id`、UTC `submitted_at` 與 `observed_at`。`snapshot` 取自送件時保存的配置，缺少時為 `null`。`current` 取同一 Workspace 內同一 Agent 的目前分配與公司設定，包含目前政策版本、Agent 啟用狀態、委派及 Skill 繼承狀態。無對應分配時為 `null`。現行版本有發布紀錄時附 `agent_published_at` 與 `assignment_published_at`。`submitted_policy_version` 為任務保存的政策版本。無可確認的 Agent 或分配 revision 時省略該版本。

配置欄位包含能力、模型路由與 ID、模型請求上限、工具、有效 Skill 與每筆成功任務的費率。費率沿用 `AgentPricing`，按各自幣別表示。Harness 與領域指示只提供是否已設定。任務內容依保留政策清理後標記 `snapshot_purged: true`，快照保留版本、模型中繼資料與費率。工具與 Skill 未保存時為 `null`，已知零項為空陣列。參考目前配置時，送件授權與派工就緒狀態仍依各自檢查點判定。

### 管理工作流檢視

`GET /v1/admin/workflow-runs` 回 200 `{"runs":[…]}`，`GET /v1/admin/workflow-runs/{run_id}` 回 200 WorkflowRun。各管理角色依當前角色指派範圍查詢。兩個入口都可選用 `workspace_id` 與 `project_id`，指定 Project 時須一起指定 Workspace。清單先限域再按 `created_at` 與 `run_id` 遞減排序。可使用 `limit` 取最近 1–200 筆，預設 50。明細跨域或不存在回 404，角色不符回 403。

WorkflowRun 含 `run_id`、`scope`、宿主的 `workflow_id` 與 `workflow_version`、`parent_task_id`、`policy_version`、`status`、適用的 `reason_code`、`created_at`、`updated_at` 和 `reconciliation`。 `approval` 提供 `status`、`deadline` 及適用的 `version` 與 `approved_at`。 `steps` 依序提供兩筆步驟編號、狀態、Agent ID 與 E2 版本，以及適用的 task 與 attempt ID。工作流狀態為 `ready`、`summarizing`、`waiting_input`、`waiting_approval`、`approved`、`drafting`、`succeeded`、`failed`、`cancelled` 或 `expired`。對帳狀態為 `not_dispatched`、`pending_host`、`unknown`、`applied` 或 `not_applied`。

清單、明細及宿主操作共用此中繼資料投影。使用者及核准人 ID、請求冪等鍵、輸入與結果參照均不在投影內。工作流稽核事件沿用 E3 scope，透過事件的 `request_id`（run ID）及 `task_id` 查詢。符合稽核權限的使用者可追溯核准者。

### 企業任務診斷與稽核

所有路徑以 `/v1/admin` 開頭。使用當次驗證的角色與授權範圍。`workspace_id` 可單獨指定，查詢該 Workspace 內全部 Project；Project 只在 Workspace 內唯一，要精確指定一個 Project 請同時提供 `workspace_id` 與 `project_id`（只給 `project_id` 時，會比對授權範圍內所有同名 Project）。清單按當前授權在資料庫篩選後才分頁。動作不允許回 403 `forbidden`，超出授權範圍或明細查無資料回 404 `not_found`。

| 方法與後綴 | 參數 | 成功回應 |
| --- | --- | --- |
| GET `/tasks/{id}/diagnostics` | 選用 `project_id`、`workspace_id`、`limit`、`cursor` | 200 `{task, config, queue?, attempts, events, next_cursor?}` |
| GET `/audit/events` | 選用 `project_id`、`workspace_id`、`q`、`action`、`outcome`、`reason_code`、`task_id`、`attempt_id`、`from`、`before`、`limit`、`cursor` | 200 `{events, next_cursor?}` |

值班人員與授權管理者可查任務診斷。待派工案件可用 `status=queued&reason_code=model_not_ready` 篩選，`reason_code` 比對最新的排程判定。明細的 `task` 採 AdminTask 中繼資料，`config` 提供送件時的 `policy_version`、可辨識的 `agent_revision` 與 `assignment_revision`，以及可取得的 `model_id`、`model_route`、`model_version`。排隊時另帶判定當下的 `decision_policy_version` 與目前配置的模型版本。已領件時使用對應 attempt 記錄的模型版本。

`queue` 在任務排隊時提供 `waiting_since`、`observed_at`、`duration_ms`、已知的 `reason_code` 及適用時的 `readiness`。Gateway 在送件、補件及週期性的租約掃描中保存觀測到的排隊原因變化。就緒診斷以 `reason_code` 說明所見情況，例如 `model_disabled`、`gateway_credential_missing` 或 `node_model_not_reported`。只有證據指向單一節點時，排隊就緒資訊才附 `node_id`、`node_status` 與 `last_heartbeat_at`。各 attempt 包含 `attempt_id`、`node_id`、`lease_version`、`expires_at`、已知的 `claimed_at`、`reclaimed_at`、`model_version`、`model_route`、實際領件群組的 `worker_pool`、`worker_slot`、`worker_provider_id`、`worker_model`，以及適用時的 `readiness` 和 `model_receipts`（每筆 `request_id`、`status`）。工具與政策事件可用 `attempt_id`、`tool_id` 及 `decision_policy_version` 關聯，模型事件透過 `attempt_id`、`request_id` 關聯。

稽核人員與授權管理者可查新版事件。事件格式依 E0 契約。稽核投影可含內部 `actor`、憑證 ID 和結構化事件欄位。任務時間線採遙測中繼資料投影。兩者均排除輸入、模型回應、工具參數與雜湊、結果參照、憑證密值及自由文字的登入或錯誤理由。[E0 事件契約](enterprise-e0.md#事件與匯出)

發布、回復及審查事件使用目標的 Project／Workspace scope。事件保留當次操作的 `draft_id`、`draft_version`、`change_reason_code` 及適用的發布版本。既有任務仍顯示送件時保存的配置版本。

稽核和任務時間線以 `at` 由新到舊排序，同一時間以 `event_id` 遞減。預設 50 筆，上限 200。下一頁沿用篩選並原樣回傳 `next_cursor` 為 `cursor`。稽核 `q` 在投影的識別碼與代碼中不分大小寫做字面部分比對，最多 256 UTF-8 位元組。`from`（含）與 `before`（不含）使用 RFC 3339 時間。`GET /audit` 以數字 `after_id` 遞增分頁。

### 稽核匯出與清理

匯出在所選範圍須同時擁有稽核讀取與 `audit.export`。`scope` 可指定單一 Workspace 或單一 Project（`{workspace_id,project_id}`），checkpoint 固定建檔當時的範圍。明確提供全域 `{}` 且具有全域匯出授權時可外送部署內所有範圍。每次取頁及 ACK 重驗授權。

| 方法與後綴 | Body 或參數 | 成功回應 |
| --- | --- | --- |
| POST `/audit/exports` | `{scope, query?, snapshot?}`。結構化 `query` 可填 `action`、`outcome`、`reason_code`、`task_id`、`attempt_id`、`from`、`before` | 201 `{checkpoint_id, scope, cursor, snapshot?}` |
| GET `/audit/exports/{checkpoint_id}` | 選用目前已確認的 `cursor` 與 `limit`（預設 50，上限 200） | 200 `{cursor, events, delivery_cursor?}` |
| POST `/audit/exports/{checkpoint_id}/ack` | `{cursor}`，填持久接收後取得的 `delivery_cursor` | 200 `{checkpoint_id, scope, cursor, snapshot?}` |
| POST `/retention/purge` | `{scope, task_payload_before?, task_replay_before?, audit_before?, export_before?, limit?}` | 200 `{batch_id, scope, results}` |

Checkpoint 固定建立時的作用範圍與結構化查詢，從仍在外送保存窗口的最早事件開始，依寫入順序送出。接收端可省略 `cursor` 以服務端最近確認的進度續傳。送出的頁面在 ACK 前會以同一批 `event_id` 與 `delivery_cursor` 重送，接收端以 `event_id` 去重。重送目前已確認的 ACK 會成功，空頁省略 `delivery_cursor`。不符該 checkpoint 的游標回 400 `invalid_request`。清理移除該查詢尚未確認的事件時，合法游標回 410 `cursor_expired`。接收端確認缺口後，可用原 scope 及 query 新建 checkpoint。

匯出檔案時，`POST /audit/exports` 的 body 帶 `snapshot: true`。Gateway 固定建立當下最後的事件寫入序號，並沿用 checkpoint 的 scope、query、`cursor` 與 `delivery_cursor`。接收整頁後 ACK 該筆 `delivery_cursor`，收到沒有 `delivery_cursor` 的空頁即為快照結束。省略 `snapshot` 為持續匯出。

清理需 `superadmin`。截止時間採 UTC RFC 3339，早於截止時間的資料才到期。任務內容和重送截止時間須成對提供，取較早者。稽核查詢和外送窗口可各自指定。每類每批預設上限 500 筆，可設定 1–1000。任務只清理已終態、租約已回收、已過重送窗口且無待對帳模型收據的內容，保留任務、費率、收據、冪等及結算中繼資料。進行中的工作流會保留摘要步驟內容。事件在兩個窗口都移除後才從主庫刪除。每批以 `retention.purge` 記錄執行者、scope、清理類別、截止時間、批次 ID 與筆數。保存期限需依部署核准後換算成每類截止時間。[企業資料保存表](../docs/requirements/enterprise-agent-gateway/retention.md)

### 受管模型備援

`superadmin` 在 `PUT /v1/admin/providers/{provider_id}/models/{model_id}` 的 body 送出 `fallback`。該次設定綁定模型版本，以及該模型已啟用的 `gateway` 或 `node_direct` 出口。每個出口最多配置兩個備援目標，按陣列順序選擇。每個邏輯請求最多三次路由嘗試，包含 `primary`。切換沿用租約、模型、工具授權和 Project，並在每次預留與送出放行時重查目前政策。

| 欄位 | 規則 |
| --- | --- |
| `data_region`、`profile` | 宣告 primary 綁定的資料區域和能力。每個目標須填相同值，管理者須核對實際供應商與資料落點。 `chat` 適用單一非串流文字 completion。 `chat_tools` 另允許目前契約的 function tool 宣告及訊息。備援只接受上述格式與選用的 token 上限。 |
| `total_timeout_ms`、`cooldown_ms` | 總時限為 100–60,000 毫秒，自第一次預留起算。冷卻為 1,000–300,000 毫秒。 |
| `targets` | 每筆含唯一的 `route_key`、`model_route`、`data_region` 與 `profile`。 `primary` 保留給主端點。 Gateway 目標另提供 `endpoint`、`model`、`credential`。主端點及備援端點需使用 HTTPS，loopback HTTP 可供測試。 |
| `node_direct_primary_binding_sha256` | 配置直連備援時必填。各直連目標提供自己的 `binding_sha256`。摘要為本機端點字串、換行及供應商模型名稱串接後的 SHA-256。端點、名稱與憑證由部署者配置於節點。 |

省略 `fallback` 會沿用適用於當前模型版本的設定。變更主端點、主模型、Gateway 憑證或受管出口時，須同時送出完整的重新核准設定，或用 `fallback: null` 清除。模型回應的 `fallback` 僅列政策和各目標的識別碼、出口、資料區域及能力。成本和稽核使用同一組請求識別碼。回應以主綁定為主，備援端點及憑證屬寫入欄位。

只有 DNS／TCP 建立失敗且傳輸可證明尚未取得可寫入的連線，或在送出放行前被冷卻閘門擋下時，才自動選後續目標。連線後發生錯誤、部分寫入、回應逾時或斷線一律停止切換，可能已送出的請求保留待對帳。HTTP 回應、TLS 錯誤及投遞狀態不明的請求均不觸發切換。受管模型 HTTP 呼叫拒絕重新導向。

冷卻依 Project、模型版本、模型出口與目標識別碼持久化，直連另依 node ID 隔離。冷卻到期後，一筆新請求取得探測權。探測確認收到 HTTP 回應即恢復正常放行，連線建立失敗重新冷卻。探測失聯時，下次探測須等該次總時限及冷卻期屆滿。帳本以 `provider_connect_failed` 或 `model_route_cooldown` 說明已釋放的 `not_sent`，以 `outcome_unknown` 辨識仍待對帳的嘗試。對帳可於總時限屆滿後完成。

`external` 由宿主持有模型與供應商行為。[直連協定](agent-nodes-v1.md#受管模型帳務與路由嘗試)

### 任務成功費預算與彙總

管理路徑為 `/v1/admin/workspaces/{workspace_id}/task-budgets`。GET 必填 `scope`、`subject_id`、`period`、`currency` 四個查詢參數。`subject_id` 必須符合 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`，使用正式主體 ID，不能用外部 ID 取代。選填 `at` 為 RFC 3339 時間，預設查當期。依任務接受時間歸入 UTC 日（day）或曆月（month），含起點、不含終點。歷史用量採現行門檻比較。金額為最小貨幣單位十進位字串，不換匯。模型費的 micros 預算仍獨立檢查。

| scope | subject_id | 用量與權限 |
| --- | --- | --- |
| workspace | 路徑的 Workspace ID | 本區接受的任務 |
| key | 來源 Key 的 lineage ID | 輪替前後及跨區沿用同一譜系 |
| parent | 母案正式 ID | 母案與所有子案各計一次，含移出後的用量。另需來源區 budget.write |
| child | 子案正式 ID | 只含路徑所在區持有期間接受的任務。移出後仍可查原區彙總 |

查詢與警示需 Workspace 級 `cost.read`。具名人員另有該區 `budget.write` 才能 PUT，子案僅限當期持有區且未封存。不得以母案彙總讀取其他區的任務明細。明細沿用 `/v1/admin/costs` 的時間基準與範圍檢查。

PUT 不帶查詢參數。首次設定傳版本 0，其後傳上次讀取的版本。上限為 0 到 9223372036854775807。異動原因需非空白，最多 256 字。409 `version_conflict` 時重讀設定再確認。範例中的識別碼需改成實際母案 ID。

```json
{"scope":"parent","subject_id":"prj_019b4a2e-7c12-7000-8000-123456789abc","period":"month","currency":"TWD","mode":"hard","limit_minor":"10000","expected_version":0,"reason":"核定本月共用額度"}
```

GET、PUT 成功均回 200。未設定時 mode 為 none、version 為 0、limit_minor 為 "0"，不設限。已設定的 hard 零額度會阻擋正費用。已結加預留達門檻時回 hard_limit_reached 或 shadow_limit_reached，未達為 normal。遇未知費率或無法比較的幣別回 unpriced，金額僅包含可比較部分。

```json
{"scope":"parent","subject_id":"prj_019b4a2e-7c12-7000-8000-123456789abc","period":"month","currency":"TWD","from":"2026-12-01T00:00:00Z","before":"2027-01-01T00:00:00Z","mode":"hard","limit_minor":"10000","version":1,"settled_minor":"8000","reserved_minor":"2000","state":"hard_limit_reached"}
```

送件時逐項檢查所有適用 hard 設定，已結算加未結預留再加本次費用不得超限。固定費與任一 hard 幣別不符或缺價會拒絕，明確免費為零。shadow 僅在報表與工作台警示。原生送件超額回 409 `task_budget_exhausted`，無法計價回 403 `task_price_unavailable`。A2A HTTP 兩者均為 403，保留對應 reason。拒絕不改變啟用狀態。已受理的重送沿用原收據。候補換價會重新驗算，超限的候選不派工。

### 模型成本、預算與對帳

以下路徑以 `/v1/admin` 開頭。成本讀取開放具 `cost.read` 的管理角色，清單、分頁與彙總套用同一組有效 Workspace／Project 授權。價目、預算設定與人工對帳需要對應 Project 的 `budget.write` 或 `cost.reconcile`。

| 方法與後綴 | 參數或用途 | 200 回應 |
| --- | --- | --- |
| GET `/costs` | 選用 `project_id`、`workspace_id`、`task_id`、`agent_id`、`currency`、`source`、`at_basis`、`from`（含）、`before`（不含）、`limit`（預設 50，上限 200）、`offset` | `{entries,totals,budgets,from,before,next_offset?}` |
| PUT `/providers/{provider_id}/models/{model_id}/prices` | 需要 `model.price.write`。登錄不可變的價目版本，相同版本與內容可重送。選用 `route_key` 指定核准的備援目標 | 已登錄的價目 |
| PUT `P/cost-budgets/{currency}` | `{expected_version,period,mode,warning_micros,limit_micros}` | 當前週期、門檻設定與 version |
| POST `P/cost-reconciliations` | `{attempt_id,request_id,route_attempt,route_key,status,usage?}` | `{status,ledger_state,reason_code}` |

價目含 `version`、RFC 3339 `effective_at`、`model_version`、`model_route`、三碼大寫 `currency`、`input_micros_per_token`、`output_micros_per_token`、`input_token_limit`、`output_token_limit`、`output_limit_field`。每個 rate 的單位為最小貨幣單位的百萬分之一／token，以十進位字串傳送。價目依模型版本、出口及 `route_key` 指向核准綁定，省略 `route_key` 時為 `primary`。直連價目另須提供 `binding_sha256`，為節點設定中端點字串、換行字元及供應商模型字串串接後的 UTF-8 SHA-256。每次路由嘗試在預留時選當下最新生效的該路由價目，保存該版本、幣別、費率、上界及原計費週期。同版本同內容重送成功，版本或生效時間遭其他內容占用回 409。

預算以 Project、幣別分開，`period` 為 UTC 日 `day` 或曆月 `month`。金額以十進位字串的 `*_micros` 表示。警示比較當前週期的已估成本與尚未對帳的預留。狀態為 `normal`、`warning`、`shadow_limit_reached` 或 `hard_limit_reached`。影子模式可觀測預算門檻並繼續放行。含硬上限的 Project 僅允許可以預留及結算的受管路由，每個啟用的幣別須配置 `hard` 或明確的 `shadow` 預算。預留以同一交易核對現有結算、保留額與新呼叫的最壞成本，跨實例共用資料庫額度。額度不足回 409 `model_cost_budget_exhausted`，路由、協定或請求無法證明成本上界時回 403 `model_cost_route_unavailable`。沒有模型的本機任務可照常派工。

人工對帳用相同路由嘗試的識別碼更新證據。 `succeeded`、`failed` 或 `unknown` 可提供已回報的 `usage.input_tokens` 和 `usage.output_tokens`，缺少的欄位保持未知。僅有可核實的未送出證據時，才能使用 `not_sent` 釋放可能送出的預留。已結算的事實、價目與原週期保留。相衝突的已知狀態或用量回 409 `idempotency_conflict`。供應商報告無效或超過核准上界時，保留原預留、已取得的測值與 `usage_invalid` 或 `usage_out_of_bounds` 原因碼，對該模型版本及路由停止硬上限放行。

`entries` 以 `source` 區分成功任務費 `task_fee`、受管模型 `managed_model`及 `external`。每筆提供範圍、任務、已知的模型／路由／價目版本及日期、狀態與原因碼。可對帳的模型列另有 `attempt_id`、`request_id`、`route_attempt`、`route_key`、`period_start` 與 `period_end`。成功費 `task_fee_minor` 以最小貨幣單位表示，每個成功任務依其快照最多一筆。 `estimated_cost_micros` 與 `held_micros` 分別為估算成本及目前預留。實測 token 和金額使用十進位字串或 `null`。未知及不適用欄位皆以 `null` 表示，依 `source` 與狀態判讀。

明細依 UTC `at` 遞減排序。同一時間依 task、來源、attempt、request 與路由序號排列。 `at_basis` 為成功費的 `charged`、帳本的 `reserved`、歷史或外部紀錄的 `attempt_claimed` 或 `task_created`。後兩者僅作參考時間。任一幣別篩選會保留可歸入該幣別的資料，省略以取得無幣別的歷史與外部紀錄。預設取 UTC 當月截至查詢時，換頁可沿用回傳的 `from` 和 `before`。 `totals` 按幣別彙總全部符合條件的紀錄，包含成功費、已回報 token、估計成本、預留、待對帳、缺失用量與外部 attempt 筆數。 `budgets` 提供目前週期的 Project、幣別、週期、估計成本、預留、門檻與警示狀態。成本投影只含帳務中繼資料。

`agent_id`、`source` 與 `at_basis` 精確篩選 `entries` 和 `totals`。`agent_id=` 只取無公司 Agent ID 的歷史任務。`currency=unknown` 只取 `currency:null` 的帳務資料。預算依範圍、幣別及當期週期查詢。省略 `currency` 涵蓋全部幣別及未知資料。

正式啟用硬上限前由宿主簽認價目、幣別、週期、門檻及每個 provider／model binding 的計費行為，確認供應商的計費上界涵蓋完整輸入（含工具宣告及訊息封裝），超界拒絕也符合該上界。核准的輸出欄位須限制所有會計價的輸出 token。硬上限計入帶價目快照的預留與結算，未定價及外部收據保持未知。宿主先比對影子帳本和供應商用量並核對當期未決，再切換硬上限。

#### Key 譜系成本與流量

`GET /v1/admin/costs` 的 `entries` 含 `key_id`、`key_lineage_id`，非 Key 來源的明細為 `null`。選用 `key_lineage_id` 精確篩選明細與彙總。指定 `group_by=key_lineage` 時，`totals` 按譜系與幣別分組，每組帶 `key_lineage_id`。無譜系明細以 `null` 分組。預設維持按幣別彙總，所有篩選、分組與分頁沿用成本讀取的作用域。

| 方法與後綴（`/v1/admin`） | Body | 成功回應 | 權限 |
| --- | --- | --- | --- |
| PUT `P/api-keys/{lineage}/cost-alerts/{currency}` | `period`（`day` 或 `month`）、`warning_micros`（十進位非負整數字串） | 200 `{period,warning_micros}` | `budget.write` |
| DELETE `P/api-keys/{lineage}/cost-alerts/{currency}` | | 204 | `budget.write` |

費用警示限該專案已授權的譜系，以專案、譜系、幣別及週期保存，使用 UTC 日或曆月。Key 輪替後沿用門檻與週期累計。超過門檻每週期發出一次 `key.cost_warning`，請求可繼續處理。模型費硬上限設於 Project，固定任務成功費另有四層預算。Project 預算進入警示或硬上限時，每個週期每種狀態各發出一次 `budget.warning` 或 `budget.exhausted`。

每秒請求數以各 Gateway 實例的權杖桶近似限制，容量為 `ceil(rate_limit_rps / GATEWAY_INSTANCE_COUNT)`，實例數預設 1。超出回 429 `rate_limited`，並帶整數秒的 `Retry-After`。並行嘗試數由共用資料庫按譜系精確計算，達上限時新任務維持排隊並顯示 `key_concurrency_exhausted`。Key 上限高於適用的 Project 上限時回 400 `invalid_request`。內嵌宿主身分不套用 Key 層級限制。

Project 的 `limits.rate_limit_rps` 是 Key 每秒請求數的設定上限。`superadmin` 可透過 `PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/policy` 寫入非負整數。新 Project 預設不限，`0` 表示不限。更新時省略此欄位或傳入 `null` 會沿用已儲存的值。Project 上限調低時，已設定的 Key 在認證時採兩者中較低的正值。Key 設為 `0` 時維持不限。

治理指標為 `gateway_rate_limited_total{project}`、`gateway_keys_suspended{project,reason}`、`gateway_event_outbox_pending`、`gateway_event_deliveries_total{result}`。429 次數在各實例累計。暫停 Key 數來自共用資料庫，`reason` 使用暫停原因碼。指標標籤省略 Key ID 與譜系 ID。

### 維運待辦

`GET /v1/admin/operations/inbox` 使用管理身分。選用 `workspace_id`、`project_id`（須附 Workspace）、`kind`、`from`、`before`、`limit`（1 至 200，預設 50）及 `cursor`。期間沿用公司統計的 UTC 半開區間，僅篩選正式任務建立時間，預設前七個完整 UTC 日，最長 90 日。未登入回 401，超出指派範圍或不存在回 404。

| kind | 動作及納入條件 | source_id／object_key | occurred_at |
| --- | --- | --- | --- |
| provider | 全域 `provider.read`，限未指定範圍。啟用但不可用 | Provider ID | 失效時間，缺值依序取同步嘗試、最後連線或觀測時間 |
| task | `settings.read`，期間內失敗的正式任務 | 任務 ID | 更新時間 |
| budget | `cost.read`，當期 `warning`、`shadow_limit_reached` 或 `hard_limit_reached` | 幣別 | 當期起點 |
| review | `release.publish`，沿用 release-inbox 的委派、預檢及決定條件 | 草稿 ID／`agent_id/draft_id` | 草稿更新時間 |
| key | `key.issue`，依 key.expiring 排除到期、已撤銷與重疊期結束的 Key，取最近已達的 30、7、1 天門檻 | 實際 Key ID | 門檻時間，最早為核發時間 |

回傳 `{as_of,sources[],items[],next_cursor?}`。各來源先驗權再查詢，無權來源完全省略。`sources` 每筆有 `kind,status,last_success_at`，成功為 `ok` 並附完整去重後的 `total`。查詢失敗或逾時為 `unknown`，最後成功時間未知時為 null，省略總數。全部失敗時無法判定。每次重新整理從首頁取得現況。

`items` 每筆有 `kind,scope,source_id,event_version,severity,occurred_at,reason_code,object_key`。依種類、完整範圍與物件鍵保留最新事件。依序為服務不可用與硬上限（critical）、待審（action）、警告（warning）、歷史失敗（history）。同級按時間遞減，再按種類、Workspace、Project、物件鍵遞增。續頁原樣保留條件和筆數，帶入上一頁的 `next_cursor`。游標綁定身分、有效指派、撤權、查詢及可見資料快照，有效五分鐘。參數錯誤、游標失效或快照改變回 400 `invalid_request`，請從首頁重查。

### 公司營運統計

`GET /v1/admin/statistics` 使用管理 cookie、bootstrap 憑證或可信內嵌管理身分。資料取有效角色指派範圍的聯集，再與 `workspace_id`、`project_id` 篩選交集。`project_id` 需同時指定 `workspace_id`。Workspace 範圍的管理者可指定其下的 Project。憑證無效回 401 `unauthenticated`，缺少動作回 403 `forbidden`，查無或逾越範圍回 404 `not_found`，不合法的查詢參數回 400 `invalid_request`。

| 查詢參數 | 語意 |
| --- | --- |
| `from`、`before` | 選填成對的 RFC 3339 起訖時間，含起點、不含終點，可帶時區偏移且精確至微秒。區間最長 90 日，終點須在 `observed_at` 以前或與其相同。省略時取最近七個完整 UTC 日。 |
| `project_id`、`workspace_id` | 選填的授權範圍篩選。 |
| `agent_id` | 選填的送件 Agent ID。帶 `agent_id=` 選取未記錄公司的歷史任務。 |
| `currency` | 選填三碼大寫幣別，只篩選兩期帳務及當期預算。 |
| `agent_limit`、`agent_offset` | 本期 Agent 排行頁長 1–200，預設 50。位移預設 0，最大 1000000000。後續頁沿用原篩選及回應的實際 `from`、`before`。 |

`current` 與 `previous` 各回 `from`、`before`、`tasks`、`costs` 與 `availability`。前期緊鄰且等長。`scope` 回傳請求的範圍篩選，`{}` 表示使用所有有效角色指派範圍。`time_zone` 固定為 `UTC`，`observed_at` 為資料庫快照的觀測時間。每期金額與狀態皆依當次快照，可反映跨日領取、結案或後續對帳。

- `tasks` 依 `created_at` 選取，每個 task ID 計一次。`success_rate` 為 `succeeded / (succeeded + failed)`，分母為零回 `null`。`active_workspaces` 去重後計算 `(project_id, workspace_id)`。
- `first_wait` 用任務的首個 attempt（`lease_version=1`）計算領取減建立的毫秒數，以最近秩 `ceil(0.95 × sample_count)` 取 `p95_ms`。已領取但時間缺失或無效時增加 `missing_sample_count`，無樣本時 P95 回 `null`。`queued` 與 `oldest_queued_ms` 描述目前排隊件數與自上次進入排隊狀態起最長的等待時間，無排隊時回 `null`。
- `costs` 按帳務 `at` 落入期間，並依 `currency`、`source`、`at_basis` 排序與分組。`entry_count` 與各金額、用量、待對帳件數採成本明細口徑。未知金額或用量回 `null`。`budgets` 依當期預算週期，在未選定 Project 且角色指派涵蓋整個 Workspace 時回傳。
- `availability.tasks` 為 `available` 或 `empty`。`availability.first_wait` 依有效樣本及缺樣本區分 `available`（僅有有效）、`partial`（兩者皆有）、`unavailable`（只有缺樣本）、`empty`（皆無）。`availability.costs` 為 `empty`、`partial`（有未知幣別、缺用量或待對帳列）或 `available`。資料從 Gateway 持久層即時讀取，任務內容清除後仍可被彙總。
- `available_groupings` 為 `day` 與 `agent`。`by_day` 依本期 UTC 日期遞增並填補零件數，起訖時間裁切至選取區間。`by_agent` 依本期件數遞減，再按 Agent ID 遞增，未記錄 Agent 的 `null` 同分時排在最後。僅有下一頁時回 `next_agent_offset`，分頁適用於 `by_agent`。

| 下鑽目標 | 傳遞條件 |
| --- | --- |
| `GET /v1/admin/tasks` | 帶 `view=statistics`、原範圍與調度篩選，以及點選期間或日期桶的 `from`／`before`。Agent 列使用該列 `agent_id`，`null` 使用空值。狀態圖可帶 `status`。 |
| `GET /v1/admin/costs` | 帶原範圍、期間和調度篩選。點選成本列時帶該列 `source`、`at_basis` 與 `currency`，`null` 幣別使用 `currency=unknown`。 |

下鑽會重新驗證當前角色指派。從明細回到統計時沿用原期間和篩選。 [回應 fixture](fixtures/admin-workbench/statistics.json) · [OpenAPI](openapi-v1.json)

### 營運讀取

下列路徑以 `/v1/admin` 開頭。查詢以 `workspace_id`、`project_id` 篩選，`project_id` 須與 `workspace_id` 一起指定，否則回 `400`。角色缺少動作權限回 `403`，範圍查無或未獲授權回 `404`。每次請求重新驗證授權。任務和成本明細帶 `workspace_id`、`project_id`。

| GET 路徑 | 頁面與下鑽 |
| --- | --- |
| `/tasks`、`/tasks/{id}` | `target` 為 `{type,id}`，`effective_agent_id` 為最近一次有記錄的實際 Agent，`publication_revision` 為送件時發布版。未知欄位用 `null`。清單可加 `target_type`、`target_id`、`effective_agent_id`、`provider_id` 和 `execution_kind`，以原條件帶入 `next_cursor` 作為 `cursor`。 |
| `/tasks/{id}/diagnostics` | `dispatch` 含候選順序、策略與略過原因，直呼送件為 `null`。`attempts` 按租約版本遞減。各筆提供 `effective_agent_id`、`provider_id`、`model_id`、`outcome`、`reason_code`、`pending_reconciliation` 與當次 `snapshot`。已知 Provider 時 `model_id` 是該 Provider 的 Model ID，舊資料沿用已保存的模型 ID。`snapshot.agent_resources.entries` 帶 `source` 與版本參照。診斷的 `next_cursor` 用於事件時間線。 |
| `/tasks/{id}/agent-configuration` | `snapshot` 與 `publication_revision` 來自送件時資料。`current` 是同一範圍內該送件 Agent 的現行設定。用診斷內各 attempt 的 `snapshot` 比對備援執行版本。 |
| `/workflow-runs`、`/workflow-runs/{run_id}` | 工作的 `workflow_run_id` 可開工作流，`workflow_step` 為第 1 或 2 步，父任務為 `null`。工作流的 `parent_task_id` 與各步的 `task_id` 可反查。清單支援 `task_id` 與 `cursor`，依建立時間及 run ID 遞減。 |
| `/nodes/availability` | 傳 `workspace_id` 與選用 `project_id`。回該範圍節點的狀態、心跳、容量及可用席位。在該 Project 有節點模型回報時提供 `ready_model_ids`。設備配置及憑證走節點管理路由。 |
| `/statistics`、`/costs` | 可帶 `agent_id`（送件 Agent）、`target_type`、`target_id`、`effective_agent_id`、`provider_id` 和 `execution_kind`。任務數依最近一次實際執行篩選，`by_agent` 依送件 Agent 分組。成本以帳務紀錄所屬的 attempt 作歸屬，因此一次工作可在兩個 Agent 的費用查詢出現。 |

任務有 Agent ID 時視為直呼目標，已有領件紀錄時可辨識實際 Agent。每筆模型收據可用診斷的 `attempt_id` 和 `model_receipts[].request_id` 查 `/costs`。受管模型另可帶 `route_attempt`、`route_key` 和 `price_version`。從診斷的 `task_fee` 或以 `source=task_fee&task_id=…` 查成功費，已知時連到成功的 attempt。無可確認 attempt 的費用仍可依 task 查到收費。收據及費用只投影識別、帳務與配置中繼資料。

`totals` 按幣別涵蓋整份查詢，`by_price_version` 另依來源 Project、模型、路由、原價格版本、幣別與帳期彙總已知版本的模型記錄。統計回 `by_price_version.current` 與 `by_price_version.previous`。費率是收據保存的 `input_micros_per_token`／`output_micros_per_token`，與金額、用量同用十進位字串。未知值為 `null`。成功費以最小貨幣單位呈現，模型費及預留以 micros 呈現。保留各幣別的原始單位。專案預算警示沿用成本讀取的授權。

`execution_kind` 於一般調度工作為 `production`。版本試跑走 evaluation API，回 `execution_kind: "evaluation"`，其用量在試跑明細中查看。調度演練回 `execution_kind: "rehearsal"`，逐次選路和模擬費用在專案的演練歷程查看。工作與成本的完整範圍篩選、日期和空值定義由 Gateway 回傳，

### 實體資源池上限

ResourcePool 為 `{pool_id,capacity,occupied_slots,available_slots}`。未設定上限的池回 `capacity:null` 和 `available_slots:null`，節點與 Project 各自的限制照常生效。PUT 接受非負整數，零代表暫停新保留，`{"capacity":null}` 恢復預設。容量調降可使 `occupied_slots` 高於上限，此時 `available_slots` 為零，既有保留繼續對帳。符合派工資格的節點或資源池席位已滿時，排隊原因為 `capacity_exhausted`。

共用一組實體資源的節點各自使用獨立的 node token，並配置相同的 `pool_id`。Gateway 在同一交易檢查與保留節點、Project、資源池席位。不同 Project 的任務與外部租約各占池內一席。開始取消、租約逾時或調整節點歸屬時，席位仍計入保留當時的池，直到原執行端確認回收。



## Workspace API Key 檢查碼

Key 格式由正式前綴 `corgi_live_` 或測試前綴 `corgi_test_`、43 字元的無填補 base64url 本體、一個底線、6 字元 base62 檢查碼組成，共 61 個 ASCII 字元。本體編碼 32 個隨機位元組。Gateway 的授權以既有雜湊查找與比對為準。

掃描器先用下列正規表示式取出本體與檢查碼，再驗證檢查碼。掃描較長文字時，先界定候選字串的邊界。

```text
^corgi_(?:live|test)_([A-Za-z0-9_-]{42}[AEIMQUYcgkosw048])_([0-9A-Za-z]{6})$
```

1. 對第 1 組的 43 個 ASCII 位元組計算 CRC-32/IEEE，將結果視為無號整數。
2. 用 `0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz` 轉為 base62，由左側補 `0` 至 6 字元。
3. 比對第 2 組。格式示意為 `corgi_test_<本體>_<檢查碼>`。

### Rudy 側欄操作（I4）

具名人員使用管理台 session 與 Origin。Workspace 沿用 [原確認流程](rudy-apply-v1.md)。POST `/v1/admin/rudy/actions/previews` 僅接受以下三種 JSON，成功回 201。建立專案可選填 Workspace 內唯一的 slug，不接受 project_id。重複的 slug 在預覽或套用時回 409。此操作僅建立空專案，後續設定另行授權。

```json
{"action":"project.create","workspace_id":"demo","slug":"alpha","name":"Alpha"}
```
```json
{"action":"budget.update","workspace_id":"demo","project_id":"prj_019b4a2e-7c12-7000-8000-123456789abc","currency":"TWD","expected_version":0,"period":"month","mode":"hard","warning_micros":"100","limit_micros":"200"}
```
```json
{"action":"rudy.chat.reorder","expected_version":2,"routes":[{"provider_id":"b","model_id":"beta","verification_work_id":"check-b","data_policy":"platform_only"},{"provider_id":"a","model_id":"alpha","verification_work_id":"check-a","data_policy":"workspace_grant"}]}
```

依序要求 Workspace 的 project.write、Project 的 budget.write 與 cost.read、平台客服設定管理權。排序必須是目前 routes 的完整排列，保留每筆資料政策與有效實測。GET /v1/admin/costs 的 budgets[].version 供預算 PUT 與預覽使用。兩者均須傳 expected_version，首次為 0，成功後加一。UTC day 或 month，shadow 只警示，hard 強制上限，金額為非負整數 micros 十進位字串，警示不得超過上限。

同一路徑加 `/{id}` 以 GET 查回，加 `/{id}/apply` 以 POST 送出 `{"confirmed":true,"request_id":"req-123"}`，均回 200。三個端點共用下列回傳格式。after 是完整預覽請求，before 為 null（新建）、含 version 的預算或 {version,routes}。三項現行領域操作均免覆核。取消即丟棄預覽，改值、切範圍或到期須重做。

```json
{"id":"action-123","status":"preview","target":"demo/alpha","before":null,"after":{"action":"project.create","workspace_id":"demo","slug":"alpha","name":"Alpha"},"impact":"建立空專案","approval_required":false,"expires_at":"2026-01-01T00:10:00Z"}
```

status 為 preview、expired 或 applied。套用後另含 result_version（整數）及 audit_ref（稽核 request_id，值為預覽 ID）。建立專案的 target 為 workspace/slug，省略 slug 時為 workspace。建立成功後，套用、重送與查回的收據頂層均含系統核發的 project_id，後續存取使用此 ID。預算與排序的 target 分別為 workspace/project/currency、rudy-chat。回應遺失先查回。相同人員、預覽及 request_id 重送回原收據，不重寫。其他組合重用同一人員的鍵或重複套用回 409 idempotency_conflict。版本不符、過期、證據失效回 409。每次重新授權，無權回 403，非本人或不存在回 404。
