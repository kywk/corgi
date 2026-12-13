# Rudy 私人歷程與診斷交接 v1

所有路徑以 `/v1/admin/workspaces/{workspace_id}/rudy` 為前綴。以查詢參數 `project_id` 指定 Project。省略時作用於 Workspace 層。私人會話及交接確認需要具名管理者身分與當下的 `rudy.model.diagnose` 權限。接手者以自己的具名身分及原工作讀權開啟交接。Gateway 以登入身分、完整範圍與會話 ID 核對私人讀寫。讀取、刪除、交接與分頁沿用建立會話時的範圍。跨擁有者、Workspace 或 Project 的識別碼回 `404`。回應帶 `Cache-Control: no-store`。

| 方法與路徑 | 用途與結果 |
| --- | --- |
| `GET /conversations` | 依建立時間由新到舊列出自己的會話，每頁 30 筆。下一頁以 `?before={next_before}` 讀取。 |
| `POST /conversations` | 傳入 `{}` 建立私人對話，或用 `evidence` 附上一個有權查閱的工作引用。回 `201` 與 `conversation_id`。 |
| `GET /conversations/{conversation_id}` | 讀取私人對話及 `exchanges`，每筆包含 `work_id`、`question`、`answer` 與 `created_at`。 |
| `DELETE /conversations/{conversation_id}` | 永久刪除這筆會話與問答，回 `204`。 |
| `GET /conversations/{conversation_id}/evidence` | 由會話擁有者依當下的工作讀權查閱最新證據摘要。 |
| `POST /conversations/{conversation_id}/handoff-preview` | 產生交接摘要及 `preview_token`，憑據有效 10 分鐘。 |
| `POST /conversations/{conversation_id}/handoffs` | 傳入 `preview_token`，確認後回 `201` 與 `handoff_id`。同一憑據重送回 `200` 與同一識別。 |
| `GET /handoffs/{handoff_id}` | 依開啟者自己的 Workspace 與工作讀權重新查證。底層紀錄不可見時回 `404`。 |

## 工作證據與交接

| `evidence.kind` | 引用欄位 | Gateway 查閱權限 |
| --- | --- | --- |
| `model` | `provider_id`、`model_id` | 原模型診斷的作用範圍與讀權。 |
| `task` | `work_id`，選填 `attempt_id` | 必須在同一 Project，並具備該範圍的 `settings.read`。如有 Attempt，須屬於同一任務。 |
| `sandbox` | `work_id` | 必須在同一 Project，並具備資源庫管理權限。`sandbox_source` 會帶回 `workspace_id`、`project_id` 與 `resource_id`。 |
| `gateway` | `work_id` | 可從 Workspace 層引用。平台的 Gateway 實測讀權沿用 `provider.settings.write`。 |

摘要目標及工作識別取自 `summary.evidence`。`checked`、`results`、`pending` 分別提供已查項目、已知結果及待確認事項。Gateway 從原工作取出版本、狀態、原因與清理等結構化欄位。私人問答、工作輸入輸出與憑證留在各自的受管儲存與讀取入口。

確認交接時，Gateway 重新對照憑據綁定的具名身分、Workspace、Project、會話及證據狀態。預覽過期或證據有更新時，回 `409 rudy_handoff_preview_required`，使用者需重新預覽。已確認的交接連結可交給有工作讀權的同事。每次開啟時以該次登入身分重讀，證據會反映目前狀態。

Flyway 基線的 `rudy` 分區保存私人會話、加密問答及確認交接時的引用。私人會話保留到擁有者刪除，刪除時連帶刪除問答。已確認的交接引用與 `rudy.handoff.share` 稽核事件獨立保留，可依權限追查交接者及原工作。原任務、Sandbox、Gateway 具名確認及收據沿各服務的留存政策。

## 客服問答接線

- 前端以 `rudyHistoryAPI(request, workspace).create()` 為初次 Workspace 提問建立會話，並帶入可查證的頁面引用。Project 頁面建立與讀取會話時傳入 `project_id`，提問時也在 `scope` 帶入同一組識別。使用者也可透過 `RudyHistory.onConversationChange` 選定既有會話。`RudyWorkspace` 以選定 ID 作客服面板的 `key` 並傳入 `conversationId`，客服回傳新的 ID 後同步選取。 [歷程 API](../ui/admin/src/rudy/rudy-history-api.ts) · [Rudy 面板](../ui/admin/src/rudy/rudy-model-diagnosis.tsx)
- Gateway 在呼叫客服模型前，對已驗證的操作者呼叫 `requireRudyConversation(scope Scope, conversationID string) error`。取得正式回答後，於有當前身分的結算交易呼叫 `appendRudyExchange(scope Scope, conversationID, workID, question, answer string) (bool, error)`。同一會話的 `work_id` 冪等，保留最早成功寫入的問答。會話在途刪除或存取權已撤回時可回 `false, nil`，正式收據仍可結算。
- 客服重播可用 `readRudyExchange(workspaceID, conversationID, workID string) (question, answer string, err error)`。刪除會話時，Gateway 在同一交易中呼叫客服服務提供的 `deleteRudyChatContent(workspaceID, conversationID string) error`，清除綁定的重播密文。 [歷程服務](../internal/gateway/rudy_history.go)
