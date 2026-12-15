# MCP 工具契約

## 消費端工具入口

以 Streamable HTTP 連到 `/v1/projects/{project}/mcp`，保留部署前綴。使用 Workspace API Key 或符合原專案綁定的 OAuth Bearer。`tools/list` 依 `discover` 和授權目標過濾，`tools/call` 依同一專案的工具名重新驗證 `invoke`、目標與啟停。Tasks 擴充的 `tasks/get`、`tasks/update`、`tasks/cancel` 沿用原專案與主體，分別核對 `read`、`resume`、`cancel`。停用後阻擋新工作及續行，不跨專案尋找同名工具。

啟用 OAuth 時，401 的 `WWW-Authenticate` 可帶 `resource_metadata`，指向 `GET /.well-known/oauth-protected-resource/v1/projects/{project}/mcp`。核對 `resource` 為同一專案的完整 MCP URL、`authorization_servers` 為受信任的發行者，使用 `header` 傳遞 Bearer。[呼叫範例](../docs/guides/consumer-integration.md#ai-agent-用-a2a-或-mcp)

## 受管 Worker 的工具連線

Corgi runtime 透過 Streamable HTTP 連線到部署者為各 Project 指定的 MCP 伺服器。每個工具綁定包含 Gateway 工具 ID、MCP 工具名稱、模型的 function 名稱及核准摘要。模型只能看見任務快照內有本機綁定的工具。任務輸入、模型參數與探索回應都無法變更連線端點或新增綁定。

外部 Agent 向 Corgi 領件見[外部 Worker MCP v1](worker-mcp-v1.md)。Harness 與 Skill 的能力宣告、manifest 和載入回報見 [Agent 資源 runtime v2](agent-resource-runtime-v2.md#節點能力與強制載入)。

受管 Project 的工具簽發及消費另外採用資源政策的有效交集與租約檢查。[runtime v2 工具與必要步驟](agent-resource-runtime-v2.md#gateway-工具與必要步驟)

## 部署設定

在 `cmd/node` 的 `node.json` 中，將 `mcp` 加到需要使用 MCP 的 Project。以下範例將 Gateway 的 `notes.read` 導向 MCP 伺服器的 `notes.read`，模型以 `read_note` 呼叫。

```json
{
  "gateway_url": "https://gateway.example.internal",
  "node_id": "notes-node",
  "capacity": 1,
  "capabilities": ["notes.summarize"],
  "ready_model_ids": ["assistant"],
  "kind": "worker",
  "model_route": "gateway",
  "projects": [
    {
      "workspace_id": "notes-team",
      "project_id": "prj_019b4a2e-7c12-7000-8000-123456789abc",
      "result_url": "https://notes.example.internal/results",
      "token_env": "NOTES_RESULT_TOKEN",
      "mcp": {
        "endpoint": "https://notes.example.internal/mcp",
        "project_key_env": "NOTES_GATEWAY_API_KEY",
        "token_env": "NOTES_MCP_TOKEN",
        "tools": {
          "notes.read": {
            "name": "notes.read",
            "function_name": "read_note",
            "binding_sha256": "<核准的 64 位小寫十六進位摘要>"
          }
        }
      }
    }
  ]
}
```

- `endpoint` 是可直接連線的 HTTP 或 HTTPS URL，格式為 scheme、主機與選填路徑。遠端部署使用 HTTPS。轉接器會拒絕重新導向。
- `project_key_env` 指定 Workspace API Key 的環境變數名稱。必須與送件 Key 屬於同一輪替系譜，並符合原 Workspace、Project 和使用者。這組 key 只送到 `gateway_url` 的 grant 消費端點。
- `mcp.token_env` 選填，指定送到 MCP 端點的 Bearer token。伺服器依賴下方的身分中繼資料時，須驗證轉接器身分，例如使用專用 Bearer token。結果 callback 使用 Project 上層的 `token_env`。
- `mcp.tools` 以 Gateway 工具 ID 為鍵。`name` 精確比對伺服器工具名稱，最長 128 個字元。`function_name` 只接受 1–64 個英數、底線或連字號。省略時沿用符合這個格式的 `name`。同一任務內的 function 名稱需唯一。
- Project 的 `tool_urls` 可指定其他工具的 callback。這些工具仍使用節點頂層的 `tools` 定義。同一 Project 的工具 ID 只能配置一種執行方式。結果 callback 沿用既有格式。

自治宿主可使用 `runtime.NewMCPChatWorker`，按 `runtime.ProjectKey{WorkspaceID, ProjectID}` 傳入 `runtime.MCPConfig`，並沿用 `ToolExecutor` 與 `ResultStore`。程式級 MCP 綁定優先於該 Project 採用的同 ID 靜態工具。平台在公司 Agent 設定核准的工具 ID，Gateway 以任務快照及目前授權簽發 grant。外部消費端以專案內的發布別名或工具名送件。[HTTP v1 契約](http-v1.md#節點與租約) · [獨立節點設定](../runtime/README.md)

## 綁定審核與撤銷

1. 部署者以 `runtime.ReviewMCPTools(ctx, project, cfg)` 探索候選。傳入 `runtime.ProjectKey` 及 `runtime.MCPConfig`，候選的 `SHA256` 留空，無須 Gateway Key。函式只傳回以工具 ID 為鍵的定義並關閉連線。
2. 審核者檢閱每個定義的 `Review` 原始 JSON，確認 Workspace、Project、工具 ID、端點、模型別名、上游名稱、說明、輸入與輸出 Schema 及 annotations。定義的 `SHA256` 是該 JSON 原始位元組的摘要，不含權杖。不得在每次執行時自動信任探索結果。
3. 具 `platform.policy.write` 權限的管理者依下表核准。Agent 必須已分配給該 Project，屬於受管類型、已啟用、具有效 Workspace 授權，且工具在公司 Agent 的清單內。部署者將相同摘要填入 `binding_sha256`（Go 欄位 `SHA256`）。端點或定義有變動時須重新審核。

管理路徑為 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}/agents/{agent_id}/mcp-tools/{tool_id}`。

| 方法 | 請求 | 成功結果 |
| --- | --- | --- |
| PUT | `{"binding_sha256":"<64 位小寫十六進位摘要>"}` | 204。建立、取代或重新核准該綁定，記錄目前管理者與時間。 |
| DELETE | 無本文 | 204。保留撤銷紀錄，重複撤銷仍成功。找不到綁定時回 404。 |

撤銷會阻止後續消費，包含已簽發但尚未消費的 grant。省略摘要也無法改走 callback。已消費的 grant 保留原核准人及摘要，撤銷無法中止已送出的外部動作。管理稽核動作為 `mcp_tool.approve`、`mcp_tool.revoke`。

## 探索與呼叫

1. runtime 與 worker-mcp 共用 [MCP SDK 轉接器](../internal/connector/mcp/client.go)，以 `2026-07-28` Streamable HTTP 探索，依任務快照選取本機綁定。SDK 處理協議協商、JSON／SSE、標頭與工作階段。探索最多 32 頁、10 秒，每次 HTTP 回應上限 1 MiB。
2. 執行設定缺少有效摘要時，Worker 拒絕啟動。探索時若工具缺少、重複、定義摘要不符或輸入 Schema 並非物件，探索失敗。成功後只揭露選定的工具。轉接器依 Schema 驗證呼叫參數，無效時不消費 grant。
3. Worker 用租約、call ID、工具 ID 和參數申請 grant。轉接器以與任務主體及 Key 譜系相符的 Workspace API Key 作為 Bearer 憑證呼叫 `POST /v1/projects/{project}/tool-grants/{id}/consume`，本文為 `{"arguments":{...},"binding_sha256":"<核准摘要>"}`。參數正規化保留數字精度。只有未登錄 MCP 綁定的 callback 工具可省略摘要。
4. Gateway 重驗範圍、Key 系譜、租約、政策、工具與參數摘要，鎖定綁定與 Workspace 授權並原子地消費一次。未核准、摘要不符或撤銷回 403，跨 Project 回 404，重放已消費的有效 grant 回 409。成功回 200 ToolGrant，回執可經 attempt 關聯任務。
5. 轉接器核對全部 grant 欄位及期限後才以相同參數送出一次 `tools/call`，上限 30 秒。僅接受成功完成的結果，有輸出 Schema 時驗證 `structuredContent`。需要補件、工具錯誤、傳輸失敗或結果不明皆不自動重送。領域伺服器可用 `grant_id` 作為副作用操作的冪等鍵。

`tools/call` 在 `params._meta["com.github.whippet.corgi/grant"]` 攜帶 Gateway 回傳的 grant，包括 `grant_id`、`task_id`、`attempt_id`、`project_id`、`workspace_id`、`user_id`、`tool_id` 與 `expires_at`。領域伺服器先驗證轉接器的身分，再用這份中繼資料核對領域權限及資源。Workspace API Key 與 node token 都保留在 Gateway 連線。`grant_id` 用來關聯與去重，持有該 ID 本身無法證明呼叫端身分。

模型發起工具呼叫前，Gateway 或直連 runtime 已依受管模型契約處理該次送出。計價可包含供應商實測的工具宣告與工具回覆 token。MCP 工具授權與執行回執各自沿用原識別碼。模型呼叫逾時、取消或用量未回報時，以原模型收據對帳。[受管模型帳務](agent-nodes-v1.md#受管模型帳務與路由嘗試)
