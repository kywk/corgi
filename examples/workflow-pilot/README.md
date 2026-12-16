# 文件交接工作流試點

正式宿主待簽認。合成案例使用由 Flyway 建立的隔離 PostgreSQL 測試資料庫、本機 Gateway、模擬節點 HTTP 請求與本機模型回應。

## 宿主流程

宿主保留 `document-handoff` 第 7 版定義。宿主提供合成文件，摘要 Agent 產生摘要參照，指定主管 `manager` 核准後才派送交接草稿。Workspace `alpha` 的 API Key 已授權 Slug 為 `reports-qa` 的專案（下文以 `{project}` 代表其 ID 或 Slug），父任務與兩個子任務都在此 Project 執行。父 Agent 允許三筆模型請求，兩個子任務各預留一筆，剩餘一筆可供摘要補件使用。

請管理者為同一 Access Client、Project 下的父、摘要與草稿三個發布目標各自[指定唯一有效預設配給](../consumer-registration/README.md#標準協定與-worker)。啟動時 Gateway 固定三組配給版本，後續派工重新驗權。原版本失效回 409 時，先查原流程與配給狀態，勿改選最新版本重送。

1. 宿主以 Bearer 傳送 Workspace API Key 或 OAuth 存取權杖。所有操作限同一 Workspace、Project、消費端與主體，並檢查父、摘要、草稿三個 Agent ID 的權限。啟動、派工與對帳需要 invoke，查詢需要 read，補件需要 resume，取消需要 cancel。呼叫 `POST /v1/projects/{project}/workflow-runs`。可用下列指令產生一天後的 UTC 核准期限，將輸出填入請求的 `approval_deadline`。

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

2. 宿主呼叫 `POST /v1/projects/{project}/workflow-runs/{run_id}/steps/1/dispatch`，以固定鍵記錄這次派工。若摘要為 `waiting_input`，向 `POST /v1/projects/{project}/workflow-runs/{run_id}/steps/1/resume` 傳送 `{"idempotency_key":"supplement-1","input":"補充內容"}`，成功回 202 WorkflowRun。重試沿用同一鍵與內容，父任務及草稿不開放補件。

   ```json
   {"workflow_version":7,"idempotency_key":"summary-1","input":{"doc":"合成交接文件"}}
   ```

3. 主管用具名管理身分與 `workflow.approve` grant 核准。宿主以 `GET /v1/projects/{project}/workflow-runs/{run_id}` 等候 `waiting_approval`，將 `approval.version` 帶入 `POST /v1/admin/workflow-runs/{run_id}/approval`。以下版本假設摘要在第一次領件時完成。

   ```json
   {"workflow_version":7,"approval_version":1}
   ```

4. 宿主使用原使用者身分呼叫 `POST /v1/projects/{project}/workflow-runs/{run_id}/steps/2/dispatch`。Gateway 以核准摘要的 task ID 和結果參照組成草稿輸入。

   ```json
   {"workflow_version":7,"idempotency_key":"draft-1"}
   ```

5. 草稿由宿主保存。若草稿已領件後發生斷線或取消，宿主依領域紀錄對帳。`POST /v1/projects/{project}/workflow-runs/{run_id}/reports` 使用原使用者身分以及第二步實際的 task／attempt ID。確認寫入時傳 `applied`，能確認未寫入且已阻止後續寫入時傳 `not_applied`，證據不足時傳 `unknown`。回報鍵由宿主持久保存，重試沿用同一鍵。

   ```json
   {"workflow_version":7,"event_id":"draft-verified-1","task_id":"task-fixture","attempt_id":"attempt-fixture","outcome":"applied"}
   ```

宿主以 `GET /v1/projects/{project}/workflow-runs/{run_id}` 查詢父子狀態。步驟成功或等待補件時，可從 `steps` 取得通過存取檢查的 `result_ref`。取消整個流程時，向 `POST /v1/projects/{project}/workflow-runs/{run_id}/cancel` 傳送 `{}`，成功回 200 WorkflowRun。已領件的草稿仍須對帳。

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
