# Go 內嵌 Gateway

這個 CLI 在同一個行程內以 `gateway.OpenWithAdmin` 開啟 Gateway，把 A2A HTTP+JSON 請求交給 `app.Handler()`，結束時呼叫 `app.Close()`。它不監聽網路連接埠。公開網址供 Gateway 產生名片與成果連結，若有部署前綴，宿主在交給 Handler 前已移除該前綴。

## 執行條件

先用 Flyway 建好資料庫，完成 Project 發布並備妥可執行的上游。以下以接受 `{"text":"…"}` 的受管別名為例。從宿主的機密設定注入下列環境變數。

| 變數 | 用途 |
| --- | --- |
| `GATEWAY_DATABASE_URL` | 含有該發布的 PostgreSQL 連線網址 |
| `GATEWAY_ENCRYPTION_KEY` | 與該資料庫配對的 32 位元組金鑰，以 Base64 編碼 |
| `GATEWAY_PUBLIC_BASE_URL` | 必須使用 HTTPS，例如 `https://gateway.example.invalid` |
| `GATEWAY_ARTIFACT_DIR` | 已存在、可讀寫且與該部署共用的本機成果目錄 |
| `GATEWAY_AGENT_ALIAS` | 已發布的別名，例如 `notes-summary` |
| `GATEWAY_PROJECT_KEY` | 有權對該別名執行 `invoke` 與 `read` 的消費端 Key，填入原值，程式會加上 Bearer |

## 送件與查詢

在儲存庫根目錄執行，第二行以第一行回傳的 `id` 取代佔位值。

```sh
go run ./examples/embedded -input '會議決議由產品組整理需求。' run msg-01
go run ./examples/embedded status '<task-id>'
```

`run` 以等待模式送至 `POST /agents/{alias}/http/message:send`，讀取回應中的 `task`。逾時重試須沿用相同的 messageId 與輸入。新工作使用新的 messageId。`status` 以同一服務身分呼叫 `GET /agents/{alias}/http/tasks/{id}`，直接讀取 Task。兩者只印出任務 ID 與 `status.state`，HTTP 200 仍須檢查任務狀態。詳見[下游指南](../../docs/requirements/agent-gateway/downstream.md)。

管理身分只來自宿主驗證後放入私有 context 的管理員。CLI 的消費端請求不附加管理身分。執行 `go test -v ./examples/embedded` 可驗證送件與查詢格式。設定具 CREATEDB 權限的 `GATEWAY_TEST_DATABASE_URL` 後，同一指令也會以 Flyway 範本複製獨立測試庫，驗證啟停、拒絕自行宣告的管理角色及接受可信管理員。

## 治理驗收資料

整合測試另使用[核發](key-issue.json)、[正式環境申請](prod-key-request.json)、[輪替](key-rotation.json)、[交接](key-handover.json)、[複核](key-review.json)與[專案狀態](project-status.json)請求範例。CLI 不會自動執行這些管理操作。
