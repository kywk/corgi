# HTTP 與 SDK 契約設計

[規格](spec.md) · [多專案狀態](sdk.md) · [管理操作](admin.md) · [交易](data-model.md)

公開路徑見 [HTTP v1](../../../contracts/http-v1.md) 與 [OpenAPI](../../../contracts/openapi-v1.json)。子專案尚未開放。

## 消費端

以 Workspace API Key 驗證。SDK 對每個 Project 分別送出物件格式的 `POST /v1/handshake`，依輸入索引處理成功及拒絕。成功項含正式 ID、accessClient、權限及需求狀態。已有完整快照即可套用。以下 P 代表 `/v1/projects/{project}`，握手後使用正式 ID。

| 方法與路徑 | 結果與權限 |
| --- | --- |
| GET /v1/projects | 200 該 Key 有效授權的專案，包含暫停項目。僅供選擇，不自動加入 Client |
| GET P | 200 單一專案摘要，含 ID、Slug、名稱、母專案 ID |
| GET P/availability | 需 discover，可用 manifestHash 限定已保存的需求。條件請求回 304 時僅更新連線時間，沿用原證據期限 |
| POST P/availability/query | 無探索權或需求尚未保存時，以 name 與需求摘要或固定配給組精查。依權限及輸入順序回完整快照，未知與不可見項目同形。includeDiscovered 預設 false，開啟需 discover |
| POST P/messages:send、P/messages:stream | 送 name、bindingId、bindingRevision、messageId、input。Gateway 逐次重驗主體、專案、有效配給、開關與權限 |
| GET P/agents | 200 依 discover 與目標權限過濾的可探索清單。不可由空清單推斷停用 |
| GET P/agents/{alias}/.well-known/agent-card.json | 取得此專案內目標的名片。名片只公布該專案的 A2A 位置 |
| P/agents/{alias}/ 下的 A2A 操作 | 保留標準協定方法與訊息。送件、任務、串流、續行、取消及成果皆核對實際 scope，不能僅依 alias 反查 |
| P/mcp | 專案內的 [MCP 工具與任務](../../../contracts/mcp.md)，工具探索、呼叫及任務操作分開驗權 |

每個 Project 每輪心跳只選一種查詢，不觸發註冊或推論。頂層 `available` 表示專案狀態。`agents[]` 按需求回傳配給啟用與否（enabled）、在線證據（online）、可否送件（available）與能否立即執行（ready）。例如專案暫停時配給仍可保持 enabled，但 available 和 ready 均為 false。詳見[握手與精查](../consumer-registration/interfaces.md)、[心跳](../consumer-registration/heartbeat.md)。

標準 A2A 或 MCP 缺少配給欄位時，Gateway 依已驗證身分、Project 與發布別名解析管理者指定的唯一有效配給版本，零筆或多筆均拒絕。獨立外部 A2A 依外部服務授權。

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
| 400、409 參數或版本衝突 | 回報呼叫者，版本衝突先重讀確認，不自動換版重送 |
| 401 已確認共用 Key 無效 | 全 Client 停止業務請求，清除可用判斷。重新提供有效憑證後重新握手 |
| 404 project_inaccessible | 僅該專案失去授權。未知或不可見專案回相同結果 |
| 403 project_suspended、target_disabled | 新工作遭拒，立即失效對應層級並更新快照。狀態端點仍可供獲授權者查詢 |
| 403 action_denied、404 target_inaccessible | 限制對應操作或目標，不停用整個專案。一般任務 404 不代表 Agent 停用 |
| 429、暫時性網路錯誤、502–504 | 只重試安全操作。尊重 Retry-After，不因單一請求失敗切換目標 |
