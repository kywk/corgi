# Rudy 私人歷程與診斷交接 v1

所有路徑以 `/v1/admin/workbench/workspaces/{workspace_id}/rudy` 為前綴。Workspace 使用工作台 ID。私人會話及交接確認需要具名管理者身分與當下的 `rudy.model.diagnose` 權限。接手者以自己的具名身分及原工作讀權開啟交接。Gateway 從登入身分取得擁有者，並以擁有者、Workspace 與會話 ID 核對私人讀寫。跨擁有者或跨範圍的會話 ID 回 `404`。回應帶 `Cache-Control: no-store`。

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
| `model` | `provider_id`、`model_id`，選填 `project_id` | 原模型診斷的作用範圍與讀權。 |
| `task` | `work_id`，選填 `attempt_id`、`project_id` | 任務所屬範圍的 `settings.read`。如有 Attempt，須屬於同一任務。 |
| `sandbox` | `work_id`、`project_id` | 原資源庫與試跑的讀權，並核對 Project 與舊 Workspace 的工作台對應。 |
| `gateway` | `work_id` | 平台的 Gateway 實測讀權，沿用 `provider.settings.write`。 |

摘要目標及工作識別取自 `summary.evidence`。`checked`、`results`、`pending` 分別提供已查項目、已知結果及待確認事項。Gateway 從原工作取出版本、狀態、原因與清理等結構化欄位。私人問答、工作輸入輸出與憑證留在各自的受管儲存與讀取入口。

確認交接時，Gateway 重新對照憑據綁定的具名身分、Workspace、會話及證據狀態。預覽過期或證據有更新時，回 `409 rudy_handoff_preview_required`，使用者需重新預覽。已確認的交接連結可交給有工作讀權的同事。每次開啟時以該次登入身分重讀，證據會反映目前狀態。

`044.sql` 建立私人會話、加密問答及確認交接時保存的引用。私人會話保留到擁有者刪除，刪除時連帶刪除問答。已確認的交接引用與 `rudy.handoff.share` 稽核事件獨立保留，可依權限追查交接者及原工作。原任務、Sandbox、Gateway 具名確認及收據沿各服務的留存政策。

## 客服問答接線

- 前端使用 [rudy-history-api.ts](../ui/admin/src/rudy-history-api.ts) 的 `rudyHistoryAPI(request, workspace)`。先取 `create()` 回傳的 `conversation_id`，或使用 `RudyHistory` 的 `onConversationChange` 選定既有會話。在 [RudyWorkspace](../ui/admin/src/rudy-model-diagnosis.tsx) 用會話 ID 作客服面板的 `key` 並傳入 `conversationId`。客服回傳新 ID 時同步目前選取。
- Gateway 在呼叫客服模型前，對已驗證的操作者呼叫 `requireRudyConversation(workspaceID, conversationID string) error`。取得正式回答後，於有當前身分的結算交易呼叫 `appendRudyExchange(workspaceID, conversationID, workID, question, answer string) (bool, error)`。同一會話的 `work_id` 冪等，保留最早成功寫入的問答。會話在途刪除或存取權已撤回時可回 `false, nil`，正式收據仍可結算。
- 客服重播可用 `readRudyExchange(workspaceID, conversationID, workID string) (question, answer string, err error)`。刪除會話時，Gateway 在同一交易中呼叫客服服務提供的 `deleteRudyChatContent(workspaceID, conversationID string) error`，清除綁定的重播密文。 [歷程服務](../internal/gateway/rudy_history.go)
