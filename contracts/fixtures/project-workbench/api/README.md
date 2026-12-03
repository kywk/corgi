# PW01 API 合成 fixture

[dispatch.json](dispatch.json) 收錄既有 v1 HTTP 樣本與新版送件、調度情境。`workbench_v1` 對應 PW06 的 typed API。相同 Group 請求送到 `/v1/tasks` 的預期是 `400 invalid_request`。[HTTP v1](../../../http-v1.md) · [Workbench 調度 v1](../../../workbench-dispatch-v1.md)

## 離線驗證

從儲存庫根目錄用 Python 3.9 以上執行。驗證器讀取本機 JSON，比對 OpenAPI 操作、HTTP 狀態、必填與封閉物件欄位，以及契約有列出的錯誤碼。另比對同鍵重送、跨 Project、帳本金額、保留草稿與候選調度的預期。整個驗證在檔案層執行，無需啟動 Gateway、資料庫或上游。

```sh
python3 -I -B contracts/fixtures/project-workbench/api/verify.py
```

## 隔離 Gateway 重播順序

`v1.steps` 依檔案順序重播。`as` 是 `v1.principals` 的身分別名，消費端以隔離環境核發的 Project bearer 和 `X-Gateway-User-ID` 送出，節點使用對應的 node bearer，管理端使用受信任的具名管理身分或測試會話。請求有 `body` 時使用 `Content-Type: application/json`。比對 `expect.status` 與 `expect.body` 或 `error.code`。將樣本的 task、attempt、draft ID 及時間代換為隔離實例實際回傳的值。

1. 建立 `pw01-alpha`、`pw01-beta`，各有啟用的 `qa`；`pw01-alpha` 另有 `ops`。兩個消費端 Key 只含各自的 `qa`，使用相同 `user_id`。兩個 Project 各配置 `assistant`，讓政策允許 `notes.summarize`、該模型及測試節點資源池。設定正數的 `max_concurrency`、`model_request_budget`。建立 Agent `pw01-summary`，綁 `assistant`，使用 `model_route: gateway`、`model_requests: 1`，再分配到兩邊的 `qa`。`platform-alpha` 的平台管理 grant 限整個 `pw01-alpha`，`platform-author` 是具名全域管理者。
2. 由 `model-catalog` 重播到 `reject-typed-target`。`provider.invalid` 是離線比對用字串，實機重播時把模型端點及預期清單內的端點換成同一個 loopback 合成上游。第一次 Alpha 送件後可丟棄客戶端收到的回應再重送，核對同一 task ID。Beta 用同一鍵應建立自己的 task，仍不能讀 Alpha 的 task。
3. 以受管節點 `pw01-worker` 報到並宣告 `assistant` 就緒，領取 Alpha 的工作。為 `assistant` 的 `primary` 建立當期價格、輸出上界欄位 `max_completion_tokens` 及足以預留的 TWD 月預算。可在內嵌測試 Gateway 設 `Config.LeaseTTL` 為 120 秒並維持心跳，讓測試客戶端等待超過預設的 60 秒上游逾時。上游收到 `call-timeout` 後保持連線直到逾時。於同一租約有效期間重播 `replay-model-timeout`，再用原帳本識別對帳兩次並送出衝突的用量。透過 `GET /v1/admin/costs` 以 `project_id` 和 `task_id` 查詢該筆明細，核對 `timeout_ledger` 的一次發送、`70` micros 預留與原價結算 `14` micros。若將該工作以失敗完成，成功任務費筆數為 0。[節點設定](../../../agent-nodes-v1.md#gateway-配置與報到)
4. 以 `platform-author` 在公司 Agent revision 3 上建立草稿並編輯到 draft version 2。保留草稿中的合成設定，然後用 version 1 發布。比對 `409 version_conflict`，重讀同草稿仍為 version 2，當前公司版本仍為 3。

新版情境可依 `proposal.grants` 重播撤權前後的模型可用集合，再依 `proposal.submissions` 驗證直呼、Group 備援、未知結果與撤權後跳過成員。PW06 的雙 Gateway、租約、收據測試使用合成上游及相依介面的測試替身。有測試 PostgreSQL 時可執行下列命令。

```sh
go test ./internal/gateway -run 'TestPostgresPW06' -count=1 -v
```
