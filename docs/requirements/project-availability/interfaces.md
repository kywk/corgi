# HTTP 與 SDK 契約設計

[規格](spec.md) · [狀態機](sdk.md) · [管理操作](admin.md) · [交易](data-model.md)

B0～B4 的實作已通過[驗收](verification.md)。欄位、錯誤與路由見 [HTTP](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json)、[A2A](../../../contracts/a2a.md) 與[消費端授權](../../../contracts/agent-consumers.md)。B5 路由另案處理。

## 消費端

以 HTTPS 和 `Authorization: Bearer <API Key>` 呼叫。Workspace 由 Key 決定，禁止用參數切換。路徑中的 P 代表 `/v1/projects/{project}`，可使用 ID 或 Slug。SDK 解析後一律傳正式 ID。私有回應使用 `Cache-Control: no-store`，不可經共享 HTTP 快取重用。SDK 在記憶體中維護個別狀態。

| 方法與路徑 | 結果與權限 |
| --- | --- |
| POST /v1/handshake | 200 指定專案的身分與授權。只驗證 Key 和專案存取資格，專案暫停時仍可查狀態 |
| GET /v1/projects | 200 該 Key 有效授權的專案，包含暫停項目。僅供選擇，不自動加入 Client |
| GET P | 200 單一專案摘要，含 ID、Slug、名稱、母專案 ID |
| GET P/availability | 200 依授權回傳專案快照，可用 `?alias=` 精查單一目標，含已授權但停用的目標。單次讀取不觸發推論 |
| GET P/agents | 200 依 discover 與目標權限過濾的可探索清單。不可由空清單推斷停用 |
| GET P/agents/{alias}/.well-known/agent-card.json | 取得此專案內目標的名片。名片只公布該專案的 A2A 位置 |
| P/agents/{alias}/ 下的 A2A 操作 | 保留標準協定方法與訊息。送件、任務、串流、續行、取消及成果皆核對實際 scope，不能僅依 alias 反查 |
| P/mcp | 專案內的 [MCP 工具與任務](../../../contracts/mcp.md)，工具探索、呼叫及任務操作分開驗權 |
| GET、POST P/subprojects（B5，未開放） | 只列可存取的子專案。建立需母專案存取權、建立權及 Idempotency-Key，送 name、選填 slug，成功 201，重送取回同一結果 |

一般清單沿用 `items`、`next_cursor`，游標綁 Workspace、Key 譜系及查詢範圍。狀態快照不分頁。未具 discover 時完整快照的 targets 為空，仍可取得專案狀態。具 discover 時僅回傳 Key 對此專案可見的發布目標，未授權的別名及 Group 成員資料不得外洩。具 invoke 但無 discover 時不列舉別名，以 `GET P/availability?alias={alias}` 查已知目標，精確回應只更新該目標。不得以部分結果清空其餘目標。

### 握手與初始狀態

SDK 對每一項各送一次 `POST /v1/handshake`，例如 `{"projects":["hr-service"]}`。保留已確認的陣列格式。HTTP 呼叫者可一次查多項，成功與失敗分別放在 projects 和 errors，依輸入索引對應，回應不含未請求專案。空陣列或格式錯誤回 400，全域憑證無效回 401。有效 Key 遇到個別拒絕仍回 200，SDK 必須檢查對應項目，不能把 HTTP 成功視為授權成功。

```json
{
  "workspace": {"id":"ws_demo","name":"Demo"},
  "apiKey": {"name":"Service","expiresAt":"2027-12-31T23:59:59Z"},
  "projects": [{
    "index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789abc",
    "slug":"hr-service","name":"HR","parentProjectId":null,
    "permissions":{"access":true,"createSubproject":false,"actions":["discover","invoke"]}
  }],
  "errors":[]
}
```

例如第二項不可見時，僅附 `{"index":1,"code":"project_inaccessible"}`，不區分不存在與無權限。B5 前 parentProjectId 為 null，createSubproject 為 false。握手後立即獨立讀取該專案快照。

```json
{
  "projectId":"prj_019b4a2e-7c12-7000-8000-123456789abc",
  "revision":42,
  "project":{"enabled":true,"available":true,"reason":null},
  "targets":[
    {"kind":"agent","alias":"recruitment","enabled":false,"available":false,"reason":"target_disabled"},
    {"kind":"group","alias":"helpdesk","enabled":true,"available":true,"reason":null}
  ]
}
```

enabled 為自身管理設定，available 為目前有效判斷。Project 只看 Key、專案授權與生命週期，不以底下目標數量決定。目標另看 Project、invoke、目標授權、開關、有效發布與合格執行者。原因依序採用 project_suspended、action_denied、target_disabled、unpublished、no_eligible_member。即時推論容量或單次業務成功不在保證內。完整清單移除的已知目標立即失效。無 discover 的快照不視為完整目標清單，只有精確查詢能延長指定目標有效期。每次回應均須重新核對身分與時間限制。

## 管理端

使用後臺具名身分及現行管理授權。前綴 `/v1/admin/workspaces/{workspace}`。清單回傳目前 revision。僅具 settings.read 的使用者只能取得[唯讀欄位](../../../contracts/http-v1.md#管理清單的唯讀欄位)，清單列號不能當作譜系 ID。下列管理寫入檢查 revision，所有識別參數須在同一 Workspace。管理面的 Project 使用正式 ID。

| 方法與相對路徑 | 動作 |
| --- | --- |
| GET、POST /api-keys | 查清單或非正式環境核發。建立送 name、description、expiresAt、environment、owner、owningTeam、grants、revision。正式環境經 /key-requests 申請、覆核與領取 |
| POST /key-requests/{request_id}/issue | 原申請人以申請單 ID 和最新 revision 領取一次，201 回傳 `{key,token}`，重複領取回 409 |
| POST /api-keys/{lineage}/claim | 接手人以譜系 ID 和 revision 接手，選填 owningTeam，200 回傳 Key，不發 token |
| GET、PATCH /api-keys/{lineage} | 查明細或更新基本資料與 grants。省略 grants 則不變，提供時以整份授權清單在單一交易替換，空陣列撤回全部專案授權，拒絕 null 或重複 Project |
| POST /api-keys/{lineage}/{action} | rotate、suspend、resume、revoke。依既有治理政策處理輪替重疊期與不可逆撤銷，稽核只記識別與遮罩 |
| GET、PUT /projects/{project}/availability | 查詢或切換專案狀態。封存後拒絕重新開啟 |
| GET、PUT /projects/{project}/publications/{alias}/availability | 查詢或切換別名指向的專案內 Agent 或 Group。回傳受影響的目標及新版本 |

授權列範例為 `{"projectId":"prj_019b4a2e-7c12-7000-8000-123456789abc","enabled":true,"actions":["discover","invoke"],"targets":["recruitment"],"createSubproject":false}`。開關送 `{"enabled":false,"revision":42}`，成功回 200 與新快照版本。同一版本競寫只允許一個不同變更成功。409 時後臺重讀差異，不能以舊畫面自動覆寫。

## 錯誤與隔離

Gateway 前置錯誤沿用 `{"error":{"code":"project_suspended","message":"專案已暫停"}}`。A2A 的數字錯誤碼表示協定狀態，三語 SDK 依 `error.details` 的第一個有效 `reason` 辨識拒絕原因。一般任務 404 不會使整個專案失效。SDK 僅依明確原因及請求範圍更新狀態。

| 回應 | SDK 行為 |
| --- | --- |
| 400、409 參數或版本衝突 | 回報呼叫者，不重送或改變可用性 |
| 401 已確認共用 Key 無效 | 全 Client 停止業務請求，清除可用判斷。重新提供有效憑證後重新握手 |
| 404 project_inaccessible | 僅該專案失去授權。未知或不可見專案回相同結果 |
| 403 project_suspended、target_disabled | 新工作遭拒，立即失效對應層級並更新快照。狀態端點仍可供獲授權者查詢 |
| 403 action_denied、404 target_inaccessible | 限制對應操作或目標，不停用整個專案。一般任務 404 不代表 Agent 停用 |
| 429、暫時性網路錯誤、502–504 | 只重試安全操作。尊重 Retry-After，不因單一請求失敗切換目標 |
