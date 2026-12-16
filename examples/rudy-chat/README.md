# 範例：Rudy 線上客服與模型備援

以具名平台管理者登入工作台。從「Rudy」頁接入首個 OpenAI 相容 Gateway，或在「客服模型與備援」輸入已接入的 Provider ID 與模型 ID 來實測。將通過實測的模型依序加入客服選路，選擇允許的資料範圍後具名儲存。Workspace 要使用受核准的客服模型，還須設定當前 Provider grant。 [首個 Gateway 接入](../rudy-gateway/README.md) · [Provider 契約](../../contracts/workbench-providers-v1.md)

使用 `mcp_manager` 時，inbound Provider 設定 MCP URL 與專用憑證後同步清冊。outbound Provider 先核發憑證，待推論供應服務開啟 session 並回報清冊，再到客服設定實測。清冊 revision 更新後，從同一客服設定重新實測並套用新證據。 [MCP Manager 與 outbound session](../../contracts/workbench-providers-v1.md#mcp-manager-協定)

1. 在試跑結果、模型或任務頁開啟 Rudy，確認來源頁及作用範圍。
2. 核對平台客服配額、預估用量與硬上限，輸入問題後送出。
3. 查看原工作結果、客服解說及用量。在「Gateway 引用與客服選路」核對設定版本與實際客服模型。模型皆不可用時，依固定導引前往設定或請管理者協助。
4. Workspace 的首次提問會建立私人對話。重新開啟 Rudy 後選「開啟私人歷程」，可重讀或續問原對話。附有工作證據的對話可先預覽再分享交接。 [診斷交接範例](../rudy-history/README.md)

以下在 Workspace `example-team` 的 Project `prj_00000000-0000-4000-8000-000000000001` 詢問已授權的任務。先由私人歷程 API 取得 `conversation_id` 並取代示意值。範例中的硬上限為兩個已設定的客服模型，實際送出時以 `GET /v1/admin/rudy/chat?workspace_id=example-team&project_id=prj_00000000-0000-4000-8000-000000000001` 回傳的 `plan.hard_limit_tokens` 為準。 [建立會話範例](../rudy-history/README.md#http-範例)

```http
POST /v1/admin/rudy/chat/turns
Content-Type: application/json
Idempotency-Key: example-support-question

{
  "scope": {"workspace_id": "example-team", "project_id": "prj_00000000-0000-4000-8000-000000000001"},
  "context": {"page": "tasks", "task_id": "example-task"},
  "question": "這筆任務在哪個階段被阻擋？",
  "conversation_id": "example-conversation",
  "hard_limit_tokens": 8704
}
```

依 `work_id` 查詢 `GET /v1/admin/rudy/chat/turns/{work_id}`。若使用 Workspace 私人歷程，帶入目前對話的 `conversation_id`。瀏覽器和真實 HTTP 合成上游的重跑方式見整合驗收。[HTTP 契約](../../contracts/rudy-chat-v1.md) · [整合驗收](../../integration/README.md#rudy-線上客服與備援)

## 從草稿就地提問

在已儲存的 Gateway 草稿或資源的「版本與管理」選「用 Rudy 詢問草稿」。送出後展開「Gateway 引用與客服選路」，核對本次使用的資源 ID 與草稿版本。首次接入尚無客服模型時，固定導引也會列出引用。

呼叫問答 API 時可帶 `"scope": {}` 與 `"context": {"page": "rudy", "gateway_draft_id": "rudy-first-gateway", "draft_version": 1}`。Harness 或 Skill 草稿改帶 `"context": {"page": "agent-resources", "resource_id": "example-resource", "draft_version": 1}`。Project 自有資源的 `scope` 填其已確認的 Workspace 與 Project。ID 與版本取自已儲存的草稿，Token 硬上限取自客服 `plan.hard_limit_tokens`。 [草稿引用契約](../../contracts/rudy-chat-v1.md#草稿頁面引用)

在允許測試 fixture 複製 Flyway 資料庫的隔離環境，執行 `go test -count=1 ./internal/gateway -run '^TestPostgresRudyChat(DraftContexts|HistoryIntegration)?$'`。
