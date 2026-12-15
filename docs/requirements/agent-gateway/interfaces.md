# Enterprise Agent Gateway 介面設計

現行入口見[公開路由](../../../internal/gateway/protocol_routes.go)及[消費端契約](../../../contracts/a2a.md)。能力要求以[規格](spec.md)及[驗收矩陣](acceptance.md)為準。路徑皆相對於部署公開基底，保留反向代理前綴。管理 REST 由專案維護 [OpenAPI](../../../contracts/openapi-v1.json)，執行面沿用官方協議的欄位、錯誤碼及能力協商。範例識別碼與憑證皆為佔位值。

## 介面責任

| 入口 | 呼叫者與權限 | 契約來源 |
| --- | --- | --- |
| `/v1/admin/…` | 具名管理者，逐次核對動作與範圍 | Corgi 登錄、授權、發布、費率、任務追查與稽核 |
| `GET /v1/projects/{project}/agents` | 具 discover 的 Workspace API Key，選用的動態目錄 | Corgi 僅回傳可讀的 `items[{alias,card_url}]` 與選用的 `next_cursor`。下一頁用 `cursor`，游標綁定呼叫者與發布版 |
| `GET /v1/projects/{project}/agents/{alias}/.well-known/agent-card.json` | 已授權消費端，可直接指定此網址 | 路徑由 Corgi 配置，內容為標準 Agent Card。用戶端應取得完整 Card URL，不能假設只查網域根目錄就能探索多個目標 |
| `/v1/projects/{project}/agents/{alias}/http` | Web 後端首選的基底，支援一般 HTTP 客戶端 | [A2A HTTP+JSON](https://a2a-protocol.org/latest/specification/) 第 11 節，操作路徑及回應見[下游指南](downstream.md) |
| `POST /v1/projects/{project}/agents/{alias}/a2a` | 同一目標下的委派、互動與查詢 | [A2A 1.0](https://a2a-protocol.org/latest/specification/) 的 JSON-RPC 2.0 綁定，包含 SSE |
| `/v1/projects/{project}/mcp` | 同一服務按消費端身分分隔工具與任務 | [MCP 2026-07-28 Streamable HTTP](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http) |

`{project}` 可用正式 ID 或 Slug。Corgi SDK 依[握手與快照契約](../../../contracts/http-v1.md#消費端)綁定正式 ID。OAuth 只使用已授權的協定入口與成果網址。上述路徑由獨立及內嵌 Gateway 共用。公開目錄、別名及 MCP 需設定 `GATEWAY_PUBLIC_BASE_URL` 或 `Config.PublicBaseURL`。A2A 送件目前只接受一個使用者訊息內的單一 data part，續行須同時帶 taskId 與 contextId。下游只需 Card URL 或 MCP URL 與認證設定。上游使用不同的連線設定與憑證，A2A Client 依已核准的 Card 介面送件，MCP Client 依工具綁定呼叫外部服務。模型 API 和節點領件各自維持其用途。

## 從登錄到發布

下表以 `A=/v1/admin`、`W=A/workspaces/{workspace_id}`、`P=W/projects/{project_id}` 縮寫。沿用[管理認證與範圍](../../../contracts/http-v1.md)及[發布審查](../../../contracts/project-workbench-publication.md)。遠端操作見[登錄](../../../internal/gateway/remote_agents.go)及[同步與覆核](../../../internal/gateway/remote_sync.go)。

| 操作 | 輸入與效果 |
| --- | --- |
| `POST A/company-agents` | 公司目錄管理者建立 `kind=managed` 或 `remote`，回 201、識別碼與修訂版。受管型指定模型及執行資源，遠端型僅接受遠端設定。混填拒絕 |
| `POST A/company-agents/{agent_id}/sync` | 送 `{}` 探索名片。202 仍須讀 `sync_status` 判斷 succeeded 或 failed。以 `GET A/company-agents/{agent_id}` 取候選摘要與差異。 |
| `POST A/company-agents/{agent_id}/approve` | 送 `expected_revision`（發現版）、`digest`、`reason`、`contract`。覆核人不得是建立者或同步提交者。核准後取得 `approved_revision`，另行啟用及分配。 |
| `PUT W/agent-grants/{agent_id}` | 具上游授權權限者設定 `enabled`、`expected_revision` 與理由。撤權後阻斷新派工並重新檢查進行中操作 |
| `PUT P/agents/{agent_id}` | 遠端傳入 `remote_revision` 固定已授權核准版。遠端不得套用本機執行器專用設定 |
| `PUT P/consumers/{consumer_id}` | 專案身分管理者登錄單一 Project 的服務主體、認證來源、允許的動作、目標及啟停狀態。多 Project 使用分開的綁定，禁止靠請求參數切換 |
| `POST P/publication/drafts` | 草稿固定目標、成員版本、業務契約、別名、工具名及治理政策。以 `base_revision` 防止覆寫 |
| `POST P/publication/drafts/{draft_id}/{preflight,approve,reject,publish}` | 各送 `expected_draft_version`。核准人須有權且非提案或編輯者。發布交易重驗所有相依版本，原子更新 Card 與工具目錄。由 `GET P/publication` 取得正式網址 |
| `GET A/tasks/{id}` | 授權管理者依範圍追查選路、實際成員、嘗試、費用與對帳。無權取得執行內容者只看允許的中繼資料 |

遠端登錄請求示意如下。憑證以參照設定，管理讀取只顯示是否已設定。connection_mode 為 `direct` 或 `connector`。隔離網段由受管 Connector 透過既有主動連線承接探索與派送，不能自動切回 Gateway 直連。

```json
{
  "id": "summary-remote",
  "name": "摘要服務",
  "kind": "remote",
  "capability": "summary",
  "enabled": false,
  "remote": {
    "card_url": "https://upstream.example.invalid/.well-known/agent-card.json",
    "credential_ref": "SUMMARY_SERVICE",
    "connection_mode": "direct",
    "timeout_seconds": 60,
    "cost_policy_id": "per-task"
  }
}
```

上例的 `capability` 須與覆核契約的 `semantics.capability` 一致。登錄欄位須對應部署允許的來源、連線模式、憑證參照與成本政策。

管理端回應沿用 `error.code`。格式錯誤回 400，未認證回 401，動作不足或自核回 403，越界回 404，版本衝突回 409 `version_conflict`，預檢或核准未完成回 409 `invalid_state`。拒絕後不得推進生效版。操作紀錄含 actor、範圍、理由與修訂版，不含權杖或業務內容。

## 發布與身分約束

[消費端身分](../../../contracts/agent-consumers.md)目前以部署提供的單一 issuer、audience、RS256 JWKS 驗證。啟用 OAuth 才掛載 `/.well-known/oauth-protected-resource/v1/projects/{project}/mcp`。推播另須 read 權限及有效的 HTTPS 目的地，若配置 Connector 還須路由就緒。

- 正規化後的別名在 Project 內唯一，跨專案允許同名，請求不得跨專案解析。工具名在 Project 內唯一。已核准的業務契約包含版本、輸入與輸出 JSON Schema、能力及副作用聲明。Group 預檢逐一檢查成員版本與相容性，依交集宣告能力。破壞性改變取得新業務契約識別並重新發布，不以隱式轉換維持舊格式。
- Agent Card 的 `supportedInterfaces` 列出該別名的 HTTP+JSON 基底及 JSONRPC URL，協議版本均為 1.0。兩者共用任務、授權及去重範圍。僅揭露已發布的 skills、輸入輸出媒體型別、認證方案與實際能力。Card 不保證含完整業務 Schema，將版本化 Schema 與範例隨接入文件交付。MCP 將同一份核准結構投影為 `inputSchema` 與 `outputSchema`。
- Bearer API Key 代表服務，輪替後沿用原消費端及核發譜系。企業 IdP 簽發的服務權杖識別機器身分，委派權杖另外綁定可信發行者與使用者主體。依發行者設定驗證簽章、受眾、期限、用戶端與授權範圍，拒絕 ID Token、未綁定或歧義身分。有效權限取憑證、消費端、Project 發布與當前政策交集。
- 遵循 [MCP 授權與資源探索](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization)，受保護資源透過 `WWW-Authenticate` 指示資源中繼資料，使用對應資源的存取權杖。API Key 為另行配置的服務認證選項。禁止把下游權杖透傳給上游。
- 任務、Context、分頁、訂閱、補件、推播和檔案均驗證 Workspace、Project、消費端、委派主體或服務身分及目標。查詢不可見物件與查無物件回相同錯誤。快取依授權範圍隔離，實際呼叫再驗權。未認證回 HTTP 401，缺動作權限回 403。不得從自訂標頭、metadata 或工具參數取得身分、模型、費率或路由覆寫。

## A2A JSON-RPC 互動範例

以下請求送至 Card 指示的 URL。傳送 `Authorization: Bearer <access_token>`、`Content-Type: application/json` 與 `A2A-Version: 1.0`。範例的 `text` 與 `summary` 是業務欄位。

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "SendMessage",
  "params": {
    "message": {
      "messageId": "msg-01",
      "role": "ROLE_USER",
      "parts": [{"data": {"text": "請整理會議紀錄"}}]
    },
    "configuration": {"returnImmediately": true}
  }
}
```

```json
{"jsonrpc":"2.0","id":1,"result":{"task":{"id":"task-01","contextId":"ctx-01","status":{"state":"TASK_STATE_SUBMITTED"}}}}
```

| 操作 | Corgi 行為 |
| --- | --- |
| `SendMessage` | 預設等到中斷或終態。立即回傳可取得 `result.task.id`。等待逾時沿用原 messageId 與相同輸入查回受理結果 |
| `GetTask`、`ListTasks` | 依目標及所有者過濾。完成後直接讀 Task 的 `artifacts`，例如 `[{"artifactId":"answer","parts":[{"data":{"summary":"會議摘要"}}]}]` |
| `SendStreamingMessage`、`SubscribeToTask` | 以 SSE 傳送官方事件。斷線先查狀態，未終止時可重新訂閱，不能以重新送件代替續訂 |
| `SendMessage` 續行 | 中斷狀態以原 taskId、contextId 及新 messageId 送件。補授權需另完成可信授權檢查。終態後只沿用 contextId 建立新任務 |
| `CancelTask` | 取消請求與完成取消分開。未確認前保留執行狀態，不能取消回 `TaskNotCancelableError` |
| 推播管理 | 實作 `CreateTaskPushNotificationConfig`、`GetTaskPushNotificationConfig`、`ListTaskPushNotificationConfigs`、`DeleteTaskPushNotificationConfig`。註冊與投遞時均核對目標、授權、允許目的地及有效期限 |

JSON-RPC 的 `id` 用於配對回應。Corgi 在同一消費端、主體與發布目標內，以 messageId 去重。依[資料模型](data-model.md)比對建立或續行動作、指定的對話、任務及正規化業務輸入摘要，排除等待模式。重送時先驗權，同鍵異內容回 `-32602`，不可見任務回 `-32001`。發往遠端的 taskId、contextId 與訊息關聯保存在原嘗試，不覆寫下游識別。遠端直接回 Message 時，驗證內容後轉為本地任務成果。

## MCP 互動範例

以標準 SDK 選用 `server/discover`、透過 `tools/list` 探索並以 `tools/call` 呼叫。以下為 HTTP 請求範例，傳輸程式負責 HTTP 長度或分塊資訊。

```http
POST /mcp HTTP/1.1
Host: gateway.example.invalid
Authorization: Bearer <access_token>
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2026-07-28
Mcp-Method: tools/call
Mcp-Name: notes_summary

{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"notes_summary","arguments":{"text":"請整理會議紀錄"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"example","version":"1.0.0"},"io.modelcontextprotocol/clientCapabilities":{}}}}
```

```json
{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"會議摘要"}],"structuredContent":{"summary":"會議摘要"}}}
```

- 每次請求檢查版本、方法與工具名稱的一致性。工具執行失敗按 [MCP Tools](https://modelcontextprotocol.io/specification/2026-07-28/server/tools) 回傳工具錯誤，協議錯誤使用 JSON-RPC error。隱藏未授權工具，不洩露其他 Project 的存在。
- 雙方支援且該請求宣告 [Tasks 擴充](https://tasks.extensions.modelcontextprotocol.io/specification/2026-07-28/tasks) 時，伺服器可回 `resultType:"task"`。使用 `tasks/get` 查詢狀態與完成結果，`tasks/update` 提交補件，`tasks/cancel` 取消。不支援者只取得可循標準工具流程完成的能力，不能收到私有任務代碼或被要求改呼叫 Corgi REST。
- JSON-RPC id 不能保證業務冪等。具副作用的工具若承諾可重送，須在業務契約明定請求識別欄位與去重範圍。缺乏此承諾時，結果不明禁止自動重試。

### 重送與不可逆操作

MCP 的 JSON-RPC 請求 id 只用來配對回應。不得把它、進度權杖或輸入文字雜湊當作跨連線的業務去重鍵。工具如會產生外部副作用且需要支援安全重送，須在核准的業務輸入中定義穩定的操作識別碼及唯一範圍。執行端也須能依該識別碼查證或去重；缺少此保證時禁止在送達結果不明時自動重試。已取得任務識別碼的用戶端應續查原任務。

## 事件與成果出口

| 來源 | 對外投影 | 必測行為 |
| --- | --- | --- |
| 同交易寫入的狀態與進度 | A2A 狀態事件、具進度權杖的 MCP 進度通知、管理追查 | 依 task 與序號排序，重複投遞不重複計價。喚醒訊號遺失時可從持久紀錄補取 |
| 核准的成果 | A2A Artifact 或 MCP 工具內容，結構資料依 Schema 驗證 | 分段內容尚未符合交付政策時只送進度。大檔使用授權且限時的下載位置，清除後封鎖所有副本 |
| 推播投遞 | A2A 標準通知，與管理面治理 Webhook 分開 | 可重試並記錄最終失敗，重試前再驗權。不得因通知失敗重跑任務 |
| 追蹤與計量 | OpenTelemetry OTLP 選配，稽核獨立保存 | 停用 Collector 仍可執行。不得記錄權杖、完整輸入、檔案網址或未遮蔽的結果 |

## 單軌切換清單

1. 公開操作只使用已發布的別名或共用 MCP。核對[清冊](inventory.md)的程式、範例、部署及封裝，不提供舊契約轉址或欄位轉換。
2. 保留 `/v1/admin/tasks` 追查、共用取消與補件檢查、節點租約、工具授權及資源政策。工作流與單線流程的啟動、派工、核准、報告、父子關聯及對帳屬獨立業務。宿主操作改用相同身分解析，流程取消及補件直接接共用生命週期，不得依賴已移除的任務路徑。公開作為 Agent 的流程仍須經正式發布。
3. 以相同 Go、Python、TypeScript 標準用戶端分別跑 Corgi 與獨立參考服務。僅變更連線及認證，檢查名片直連、工具探索、結果結構、重送、錯誤與支援的選配能力。每種 SDK 記錄版本、通過、略過原因及尚待環境驗證項目。
