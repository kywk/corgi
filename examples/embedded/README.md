# Go 內嵌 Gateway

這個 CLI 在同一個行程內以 `gateway.OpenWithAdmin` 開啟 Gateway，把 A2A HTTP+JSON 請求交給 `app.Handler()`，結束時呼叫 `app.Close()`。它不監聽網路連接埠。公開網址供 Gateway 產生名片與成果連結，若有部署前綴，宿主在交給 Handler 前已移除該前綴。

## 執行條件

先用 Flyway 建好資料庫，完成 Project 發布並備妥可執行的上游。請管理者為執行 Key 所屬 Access Client、Project 與發布別名核准並啟用配給，再以 [set_default](../consumer-registration/README.md#標準協定與-worker) 明確指定唯一有效版本。標準 A2A 和 Project MCP 新件共用此規則。只有名片或 invoke 授權仍無法送件。以下以接受 `{"text":"…"}` 的受管別名為例。從宿主的機密設定注入下列環境變數。

| 變數 | 用途 |
| --- | --- |
| `GATEWAY_DATABASE_URL` | 含有該發布的 PostgreSQL 連線網址 |
| `GATEWAY_ENCRYPTION_KEY` | 與該資料庫配對的 32 位元組金鑰，以 Base64 編碼 |
| `GATEWAY_PUBLIC_BASE_URL` | 必須使用 HTTPS，例如 `https://gateway.example.invalid` |
| `GATEWAY_ARTIFACT_DIR` | 已存在、可讀寫且與該部署共用的本機成果目錄 |
| `GATEWAY_PROJECT` | 目標 Project ID 或 Slug，例如 `reports`。同一任務固定使用相同專案，建議使用永久 ID |
| `GATEWAY_AGENT_ALIAS` | 已發布的別名，例如 `notes-summary` |
| `GATEWAY_API_KEY` | 有權對該別名執行 `invoke` 與 `read` 的 Workspace API Key，填入原值，程式會加上 Bearer |

## 送件與查詢

在儲存庫根目錄執行，第二行以第一行回傳的 `id` 取代佔位值。

```sh
go run ./examples/embedded -input '會議決議由產品組整理需求。' run msg-01
go run ./examples/embedded status '<task-id>'
```

`run` 以等待模式送至 `POST /v1/projects/{project}/agents/{alias}/http/message:send`，讀取回應中的 `task`。逾時重試須沿用相同的 messageId 與輸入。新工作使用新的 messageId。`status` 以同一服務身分呼叫 `GET /v1/projects/{project}/agents/{alias}/http/tasks/{id}`，直接讀取 Task。兩者只印出任務 ID 與 `status.state`，HTTP 200 仍須檢查任務狀態。詳見[下游指南](../../docs/requirements/agent-gateway/downstream.md)。

管理身分只來自宿主驗證後放入私有 context 的管理員。CLI 的消費端請求不附加管理身分。執行 `go test -v ./examples/embedded` 可驗證送件與查詢格式。設定具 CREATEDB 權限的 `GATEWAY_TEST_DATABASE_URL` 後，同一指令也會以 Flyway 範本複製獨立測試庫，驗證啟停、拒絕自行宣告的管理角色及接受可信管理員。

## 治理驗收資料

整合測試另使用[核發](key-issue.json)、[正式環境申請](prod-key-request.json)、[輪替](key-rotation.json)、[交接](key-handover.json)、[複核](key-review.json)與[專案狀態](project-status.json)請求範例。CLI 不會自動執行這些管理操作。

以具名管理身分操作，以下 `W` 代表 `/v1/admin/workspaces/{workspace}`。建立 Project 時提供名稱與選填的 Slug，將回傳的兩個正式 ID 依序填入樣本的 `grants[].projectId`。同名的 `notes-summary` 在第一案具送件及查詢權限，仍須完成上述預設配給。第二案只能讀取原身分可見的任務。執行 CLI 時請選第一案。

若 CI 和正式服務需共用註冊身分，先讀 `GET W/access-clients` 的 revision，以[Access Client 範例](access-client.json)更新版本與 Project ID，送 `PUT W/access-clients/ac_reports`。該例只允許第一個 Project。核發樣本須移除第二個 Project，再加 `"accessClient":"ac_reports"`。CI 授予 requestAgent、registerSkill，targets 留空陣列。正式 Key 可用 discover、invoke、read，targets 只填 notes-summary。兩把 Key 保留各自的譜系。未指定身分時，每次新核發都建立獨立身分。

1. 讀取 `GET W/api-keys`，將最新的 `revision` 填入樣本，將 `expiresAt` 換成治理期限內的未來 UTC 時間。非正式環境可省略期限，沿用治理上限。用 `POST W/api-keys` 核發，將一次性 `token` 直接存入機密管理。清單與明細只使用 `maskedKey` 辨識憑證。
2. 正式環境改送 `POST W/key-requests`。由另一位覆核者送 `POST W/key-requests/{id}/approve`，申請人再送 `POST W/key-requests/{id}/issue` 領取一次。各步驟都要帶目前的 `revision`。
3. 使用回傳的 `key.lineageId` 操作 `W/api-keys/{lineage}`。PATCH 提供 `grants` 會整份替換，省略則保留。輪替以 POST 送到該路徑下的 `/rotate`，離職時將交接樣本的 `offboard` 送到 `POST /v1/admin/actors/{owner}/offboard`，接手者再將 `claim` 送到 `POST W/api-keys/{lineage}/claim`，複核用 `POST W/key-reviews/{review_id}/attest`。寫入前重讀版本，409 時核對差異再決定是否重送。
4. 專案與發布目標可各自用 `PUT W/projects/{id}/availability` 與 `PUT W/projects/{id}/publications/{alias}/availability` 切換，本文如 `{"enabled":false,"revision":3}`。恢復專案不會重啟已停用的目標。封存等生命週期操作見 `project-status.json`，送到 `PUT W/projects/{id}/status`。

同一專案的 MCP 入口是 `/v1/projects/{project}/mcp`，資源租約使用 `/v1/projects/{project}/resources/leases`。下載成果時保留 Gateway 提供的完整 `/artifacts/download` 網址和所有查詢參數，包含 `project`。請勿從別名推測專案或把憑證放入網址。
