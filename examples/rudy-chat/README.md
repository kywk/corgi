# 範例：Rudy 線上客服與模型備援

以具名平台管理者登入工作台。從「Rudy」頁接入首個 Gateway，或在「客服模型與備援」實測已同步的 OpenAI 相容 Provider 與模型。將通過實測的模型依序加入客服選路，選擇允許的資料範圍後具名儲存。Workspace 要使用受核准的客服模型，還須設定當前 Provider grant。[首個 Gateway 接入](../rudy-gateway/README.md) · [Provider 契約](../../contracts/workbench-providers-v1.md)

1. 在試跑結果、模型或任務頁開啟 Rudy，確認來源頁及作用範圍。
2. 核對平台客服配額、預估用量與硬上限，輸入問題後送出。
3. 查看原工作結果、客服解說及用量。在「Gateway 引用與客服選路」核對設定版本與實際客服模型。模型皆不可用時，依固定導引前往設定或請管理者協助。
4. 重新開啟 Rudy 會取回最新工作。API 客戶端保留原冪等鍵與請求，或依 `work_id` 查詢結果。

以下在 Workspace `example-team` 的 Project `example-project` 詢問已授權的任務。範例中的硬上限為兩個已設定的客服模型，實際送出時以 `GET /v1/admin/workbench/rudy/chat?workspace_id=example-team&project_id=example-project` 回傳的 `plan.hard_limit_tokens` 為準。

```http
POST /v1/admin/workbench/rudy/chat/turns
Content-Type: application/json
Idempotency-Key: example-support-question

{
  "scope": {"workspace_id": "example-team", "project_id": "example-project"},
  "context": {"page": "tasks", "task_id": "example-task"},
  "question": "這筆任務在哪個階段被阻擋？",
  "hard_limit_tokens": 8704
}
```

依 `work_id` 查詢 `GET /v1/admin/workbench/rudy/chat/turns/{work_id}`。若使用 Workspace 私人歷程，帶入目前對話的 `conversation_id`。瀏覽器和真實 HTTP 合成上游的重跑方式見整合驗收。[HTTP 契約](../../contracts/rudy-chat-v1.md) · [整合驗收](../../integration/README.md#rudy-線上客服與備援)
