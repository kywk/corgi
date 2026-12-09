# 文件交接工作流試點

正式宿主待簽認。合成案例使用由 Flyway 建立的隔離 PostgreSQL 測試資料庫、本機 Gateway、模擬節點 HTTP 請求與本機模型回應。

## 宿主流程

宿主保留 `document-handoff` 第 7 版定義。原使用者 `alice` 提供合成文件，摘要 Agent 產生摘要參照，指定主管 `manager` 核准後才派送交接草稿。Project Key 屬於 Workspace `alpha` 的 Project `qa`，父任務與兩個子任務都在此 Project 執行。父 Agent 允許三筆模型請求，兩個子任務各預留一筆，剩餘一筆可供摘要補件使用。

1. 宿主帶 Project Key 與原使用者的 `X-Gateway-User-ID`，從 `GET /v1/targets` 核對發布的父 Agent、摘要 Agent 與草稿 Agent，再呼叫 `POST /v1/workflow-runs`。可用下列指令產生一天後的 UTC 核准期限，將輸出填入請求的 `approval_deadline`。

   ```sh
   python3 -c 'from datetime import datetime, timedelta, timezone; print((datetime.now(timezone.utc) + timedelta(days=1)).strftime("%Y-%m-%dT%H:%M:%SZ"))'
   ```

   ```json
   {
     "workflow_id": "document-handoff",
     "workflow_version": 7,
     "parent_agent_id": "workflow-parent",
     "summary_agent_id": "document-summary",
     "draft_agent_id": "handoff-draft",
     "approver_id": "manager",
     "approval_deadline": "<填入上一步的 UTC 時間>",
     "model_request_limit": 3,
     "idempotency_key": "handoff-start"
   }
   ```

2. 宿主呼叫 `POST /v1/workflow-runs/{run_id}/steps/1/dispatch`，以固定鍵記錄這次派工。原使用者可透過任務查詢取得摘要結果參照，並可針對 `waiting_input` 使用 v1 任務補件。

   ```json
   {"workflow_version":7,"idempotency_key":"summary-1","input":{"doc":"合成交接文件"}}
   ```

3. 主管用具名管理身分與 `workflow.approve` grant 核准。宿主以 `GET /v1/workflow-runs/{run_id}` 等候 `waiting_approval`，將 `approval.version` 帶入 `POST /v1/admin/workflow-runs/{run_id}/approval`。以下版本假設摘要在第一次領件時完成。

   ```json
   {"workflow_version":7,"approval_version":1}
   ```

4. 宿主使用原使用者身分呼叫 `POST /v1/workflow-runs/{run_id}/steps/2/dispatch`。Gateway 以核准摘要的 task ID 和結果參照組成草稿輸入。

   ```json
   {"workflow_version":7,"idempotency_key":"draft-1"}
   ```

5. 草稿由宿主保存。若草稿已領件後發生斷線或取消，宿主依領域紀錄對帳。`POST /v1/workflow-runs/{run_id}/reports` 使用原使用者身分以及第二步實際的 task／attempt ID。確認寫入時傳 `applied`，能確認未寫入且已阻止後續寫入時傳 `not_applied`，證據不足時傳 `unknown`。回報鍵由宿主持久保存，重試沿用同一鍵。

   ```json
   {"workflow_version":7,"event_id":"draft-verified-1","task_id":"task-fixture","attempt_id":"attempt-fixture","outcome":"applied"}
   ```

以原使用者和同一 Project Key 呼叫 `GET /v1/tasks/{id}` 查詢父任務或子任務。只有獨立的一般送件使用 `POST /v1/tasks`，例如 `{"target":{"type":"agent","id":"document-summary"},"input":{"doc":"合成交接文件"},"idempotency_key":"standalone-summary"}`。

## 本機驗證

設定 `GATEWAY_TEST_DATABASE_URL` 指向本機測試 PostgreSQL。測試 fixture 會從 Flyway 範本建立並清除獨立測試資料庫。HTTP 呼叫與完整序列可參考測試原始碼。[EA7 PostgreSQL fixture](../../internal/gateway/workflows_postgres_test.go)

```sh
go test -race ./internal/gateway -run '^TestPostgresEA7Workflow(Replay|Stops|Completes)' -count=1
```

瀏覽器驗證先在 `ui` 執行 `npm run build`，再設定 `GATEWAY_TEST_EA7_ADMIN_DIR` 為 `ui/admin/dist` 的絕對路徑、`GATEWAY_TEST_BROWSER_PYTHON` 為可執行 Playwright 的 Python。已有本機 Chromium 時可設定 `GATEWAY_TEST_BROWSER_EXECUTABLE`。

```sh
go test ./internal/gateway -run '^TestPostgresEA7WorkflowBrowser$' -count=1
```

正式宿主簽認需確認具名使用者對應、主管 scope、資料分類，以及草稿寫入與未寫入的可查證紀錄。
