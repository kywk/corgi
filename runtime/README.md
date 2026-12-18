# Corgi Runtime

`runtime.Manager` 使用節點憑證註冊能力與模型 ID，依 Gateway 回傳的間隔發送心跳。Manager 可執行管理端建立的 `manager` 或 `worker` 節點。每個節點使用自己的 ID、token 與設定檔主動連 Gateway，可獨立啟停。每組節點憑證由單一程序使用，`capacity` 對應本機可同時執行的 Worker 數量。Gateway 另外核對實體與 Project 席位。[執行節點契約](../contracts/agent-nodes-v1.md)

註冊時先回收前一個程序遺留的 attempt，再開始領件。執行中的租約由心跳續期，租約逾時或 Gateway 要求取消時會取消 Worker context。Worker 回傳後才送出回收確認。Manager 使用原 `request_id` 重送結果未知的 claim，並重送未確認的 finish。

內建 Chat Worker 有兩種受管模型路由。兩種路由都只向模型宣告任務快照所列且本機已註冊的工具，逐次取得 Gateway grant 後交給配置的領域 adapter。

- `gateway` 使用 `NewChatWorker` 或 `NewMCPChatWorker`。供應商端點、模型名稱與憑證由 Gateway 配置，節點以 `ready_model_ids` 回報可用模型。
- `node_direct` 使用 `NewDirectModels` 載入 Project 的端點、供應商模型名稱與本機憑證，並用同一物件產生 `ManagerConfig.ReadyModels` 及設定 `NewDirectChatWorker`。Gateway 先按租約與額度放行，節點才呼叫綁定的供應商。節點以同一 `request_id` 對帳及重送結算，在 finish 前處理待確認收據。新版 Gateway 支援分階段帳務。節點先取得預留，再以套用上限的請求摘要取得一次送出許可，並帶回供應商已回報的 token。程序中斷時，未核發許可的預留會釋放，可能已送出的呼叫保留待對帳。連線至舊版 Gateway 時沿用 v1 一次放行。[直連模型契約](../contracts/agent-nodes-v1.md#受管模型帳務與路由嘗試)

直連備援使用 `NewConfiguredDirectModels`。獨立節點在 `projects.<project_id>.models.<model_id>` 加上 `fallbacks`，以管理者核准的 `route_key` 索引各自的本機綁定。

```json
{
  "endpoint": "https://primary.example/v1/chat/completions",
  "model": "assistant-primary",
  "credential_env": "ASSISTANT_PRIMARY_TOKEN",
  "fallbacks": {
    "tw-backup": {
      "endpoint": "https://backup.example/v1/chat/completions",
      "model": "assistant-backup",
      "credential_env": "ASSISTANT_BACKUP_TOKEN"
    }
  }
}
```

主綁定決定 `ready_models`。Gateway 核准目標鍵及綁定摘要，每次嘗試仍須取得一次性許可。節點按核准順序使用已部署的備援，憑證由各自的環境變數讀入，僅用於對應本機綁定。只有已確認未送出且收到釋放收據時才能繼續。控制請求以同一組路由嘗試識別碼重送，供應商呼叫拒絕重新導向。對帳使用該次識別碼，與 finish 前的原有確認流程共用。[受管模型備援](../contracts/http-v1.md#受管模型備援)

## 獨立節點

按角色選擇啟動入口。兩者共用 `corgi-node` 執行檔，分別載入各自的設定與 `GATEWAY_NODE_TOKEN`。

- Manager 由 Gateway 呼叫模型。[快速指南](../deploy/nodes/manager.md) · [設定樣板](../deploy/nodes/manager.example.json)
- Worker 從本機直連模型。[快速指南](../deploy/nodes/worker.md) · [設定樣板](../deploy/nodes/worker.example.json)

從專案根目錄執行 `go run ./cmd/node -config /path/to/node.json`。使用原有 Gateway 路由設定時，省略 `kind` 與 `model_route` 即送出原註冊格式。遠端 `gateway_url` 使用 HTTPS，可包含部署子路徑。Loopback HTTP 可供測試。

各 Project 的 `result_url` 與 `tool_urls` 由部署者設定。`token_env` 是領域 callback 的選用 Bearer 環境變數名稱。靜態工具須在 `tools` 宣告 `id`、`name`、`description` 及 `parameters` 的 JSON schema，並將工具 ID 對應至各 Project 的 `tool_urls`。

`notes.read` 的工具設定可加入任一角色的設定檔。

```json
{
  "tools": [
    {
      "id": "notes.read",
      "name": "read_note",
      "description": "Read one note by ID",
      "parameters": {
        "type": "object",
        "properties": {"note_id": {"type": "string"}},
        "required": ["note_id"],
        "additionalProperties": false
      }
    }
  ],
  "projects": {
    "notes-project": {
      "tool_urls": {"notes.read": "https://notes.example.internal/tools/read"}
    }
  }
}
```

- 工具 callback 接收 `POST` JSON `{"grant":{...},"arguments":{...}}`。領域後端以授權該專案的 Workspace API Key 和已驗證的使用者身分消費 grant，核對工具及當前領域權限後才執行，並回傳 JSON 結果。
- 結果 callback 接收 `POST` JSON，包含 `project_id`、`workspace_id`、`user_id`、`task_id`、`attempt_id` 與 `output`。宿主保存輸出並回 `{"result_ref":"…"}`，依 Gateway 任務與原使用者授權提供結果。以 attempt ID 作為領域結果寫入的冪等依據。
- Context 取消會停止本機 HTTP 呼叫。領域後端另負責其外部程序和資源租約的回收確認。

若工具由 MCP 伺服器提供，可在 `projects` 的對應 Project 下加入 `mcp` 設定。Worker 從伺服器探索工具 schema，使用授權該 Project 的 Workspace API Key 消費 grant，再透過 Streamable HTTP 呼叫工具。[MCP 設定範例與契約](../contracts/mcp.md)

自治宿主可直接注入 `ToolExecutor`、`ResultStore`，用 `NewMCPChatWorker` 加入 MCP，或提供自訂 `Worker` 處理其他能力及 `waiting_input`。Worker 必須等待本機資源回收才回傳。[自治宿主範例](../examples/embedded/README.md)

### 子案消費端工具

自訂 Worker 可從 `Assignment.ConsumerTools`（線上欄位 `consumer_tools`）讀取這次任務的宣告，回傳下列結果讓 Manager 送出 `tool_call`。

```go
return runtime.Outcome{
    Status: runtime.WaitingInput,
    ToolCall: &runtime.ConsumerToolCall{
        ToolCallID: "lookup-1", Name: "lookup",
        Arguments: map[string]any{"id": "item"},
    },
}, nil
```

同一任務的每次呼叫使用不同 ID。下一次領件的 `ResumeInput` 會包含 `{"toolResult":{"toolCallId":"lookup-1","messageId":"reply","status":"completed","output":{"value":"example"}}}`，也可能收到 `failed`。回填僅代表消費端陳述，不能當成執行證明。請勿在參數或結果放入機密。

宣告隨母案繼承需求與子案核准配給固定在任務，名稱由消費端提供。消費端自行核對允許清單、授權、去重、執行與稽核。宣告不會加入 Corgi 的 `requiredTools`、節點工具清單或授予核銷、租約權限。內建 Worker 不會自動執行這些工具。
