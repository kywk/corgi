# 受管 Worker 的 MCP 工具契約

Corgi runtime 透過 Streamable HTTP 連線到部署者為各 Project 指定的 MCP 伺服器。每個工具綁定包含 Gateway 工具 ID、MCP 工具名稱及模型的 function 名稱。模型只能看見任務快照內有本機綁定的工具。任務輸入、模型參數與探索回應都無法變更連線端點或新增綁定。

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
  "projects": {
    "notes-project": {
      "result_url": "https://notes.example.internal/results",
      "token_env": "NOTES_RESULT_TOKEN",
      "mcp": {
        "endpoint": "https://notes.example.internal/mcp",
        "project_key_env": "NOTES_GATEWAY_PROJECT_KEY",
        "token_env": "NOTES_MCP_TOKEN",
        "tools": {
          "notes.read": {"name": "notes.read", "function_name": "read_note"}
        }
      }
    }
  }
}
```

- `endpoint` 是可直接連線的 HTTP 或 HTTPS URL，格式為 scheme、主機與選填路徑。遠端部署使用 HTTPS。轉接器會拒絕重新導向。
- `project_key_env` 指定 Gateway Project key 的環境變數名稱。請發給轉接器需要的 Workspace 範圍，並使用 `project` 角色。這組 key 只送到 `gateway_url` 的 grant 消費端點。
- `mcp.token_env` 選填，指定送到 MCP 端點的 Bearer token。伺服器依賴下方的身分中繼資料時，須驗證轉接器身分，例如使用專用 Bearer token。結果 callback 使用 Project 上層的 `token_env`。
- `mcp.tools` 以 Gateway 工具 ID 為鍵。`name` 精確比對伺服器工具名稱，最長 128 個字元。`function_name` 只接受 1–64 個英數、底線或連字號。省略時沿用符合這個格式的 `name`。同一任務內的 function 名稱需唯一。
- Project 的 `tool_urls` 可指定其他工具的 callback。這些工具仍使用節點頂層的 `tools` 定義。同一 Project 的工具 ID 只能配置一種執行方式。結果 callback 沿用既有格式。

自治宿主可使用 `runtime.NewMCPChatWorker`，按 Project ID 傳入 `runtime.MCPConfig`，並沿用 `ToolExecutor` 與 `ResultStore`。程式級 MCP 綁定優先於該 Project 採用的同 ID 靜態工具。平台在公司 Agent 設定核准的工具 ID，Gateway 以任務快照及目前授權簽發 grant。消費端以已分配的公司 Agent ID 送件。[HTTP v1 契約](http-v1.md#節點與租約) · [獨立節點設定](../runtime/README.md)

## 探索與呼叫

1. 有 MCP 工具的 attempt 先以 `2026-07-28` 送出 `server/discover`，確認伺服器支援該版本及工具功能，再送 `tools/list`。伺服器回傳舊版相容性訊號時，轉接器改用 `initialize` 與 `notifications/initialized`。若舊版伺服器提供 `MCP-Session-Id`，後續請求帶上該標頭，任務結束時嘗試以 HTTP `DELETE` 關閉工作階段。
2. 轉接器依 `nextCursor` 讀取工具清單，將選定工具的 `inputSchema` 和 `description` 用於模型的 function 宣告。指定工具缺少、重複或未提供 `type: object` 的 schema 時，任務在 Model 呼叫之前失敗。領域伺服器依自己的 schema 驗證實際輸入。
3. 模型呼叫工具時，Worker 用該 attempt 的租約與原始 JSON 物件參數向 Gateway 取得 grant，核對 task、attempt、Project、Workspace、使用者、工具與期限。轉接器以 Project key 及已核對的 `user_id` 呼叫 `POST /v1/tool-grants/{id}/consume`。它與 Gateway 採用相同的 JSON 物件正規化，保留數字精度，並以同一份參數消費 grant 與呼叫工具。
4. Gateway 確認參數摘要、目前租約及授權，並原子地標記 grant 已使用。轉接器核對消費回應的全部 grant 欄位及期限，成功後才送出一次 `tools/call`。範圍不符、參數不符、過期、撤權或重放都會終止本次呼叫。
5. `tools/call` 的 `name` 取自部署綁定，`arguments` 是 Gateway 核對過的物件。成功回應中的 `content` 和 `structuredContent` 會進入模型的 tool 訊息。HTTP 失敗、JSON-RPC 錯誤、回應 ID 不符或 `isError: true` 會使任務失敗。遇到逾時或結果不明時，轉接器保留 grant 的已消費狀態，避免重送 `tools/call`。領域伺服器可用 `grant_id` 作為有副作用操作的冪等鍵。

`tools/call` 在 `params._meta["com.github.whippet.corgi/grant"]` 攜帶 Gateway 回傳的 grant，包括 `grant_id`、`task_id`、`attempt_id`、`project_id`、`workspace_id`、`user_id`、`tool_id` 與 `expires_at`。領域伺服器先驗證轉接器的身分，再用這份中繼資料核對領域權限及資源。Gateway Project key 與 node token 都保留在 Gateway 連線。`grant_id` 用來關聯與去重，持有該 ID 本身無法證明呼叫端身分。

模型發起工具呼叫前，Gateway 或直連 runtime 已依受管模型契約處理該次送出。計價可包含供應商實測的工具宣告與工具回覆 token。MCP 工具授權與執行回執各自沿用原識別碼。模型呼叫逾時、取消或用量未回報時，以原模型收據對帳。[受管模型帳務](agent-nodes-v1.md#受管模型帳務與路由嘗試)

## `2026-07-28` Streamable HTTP

每筆 POST 的 `params._meta` 皆攜帶 `io.modelcontextprotocol/protocolVersion`、`io.modelcontextprotocol/clientInfo` 及 `io.modelcontextprotocol/clientCapabilities`。HTTP `MCP-Protocol-Version` 與 `_meta` 版本相符，`Mcp-Method` 與 JSON-RPC `method` 相符。`tools/call` 也以 `Mcp-Name` 傳送 `params.name`。每筆請求獨立處理，取消時由 context 關閉當次回應串流。[MCP 伺服器探索](https://modelcontextprotocol.io/specification/2026-07-28/server/discover) · [Streamable HTTP 標頭與取消](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http)

工具 schema 可用 `x-mcp-header` 將欄位映射為 `Mcp-Param-{名稱}`。轉接器沿 `properties` 路徑取出已核對的字串、布林值或 JavaScript 安全範圍內的整數。缺少或為 `null` 的值會省略對應標頭。需要編碼的值使用 `=?base64?...?=`。無效或重複的標頭註記會在探索時拒絕該工具。欄位值不符合註記型別時，工具呼叫在消費 grant 前終止。伺服器若回傳標頭不符，任務以失敗結束，Gateway 保留已消費狀態以攔截重放。[MCP 工具與參數標頭](https://modelcontextprotocol.io/specification/2026-07-28/server/tools)

轉接器接受 `resultType: "complete"` 的同步回應。收到 `input_required` 時，本次任務以失敗結束。`structuredContent` 可包含任意 JSON 值。

## 舊版相容性與傳輸限制

伺服器若以舊版錯誤回應探索，轉接器會嘗試舊版初始化。伺服器若明確回傳 `UnsupportedProtocolVersion`，轉接器只會採用回應中雙方支援的舊版。支援的舊版為 `2025-11-25`、`2025-06-18` 與 `2025-03-26`。新版標頭不符與缺少用戶端功能的錯誤會直接結束探索。[版本相容性](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning)

POST 回應可為 JSON 或 SSE。探索最多 32 頁及 10 秒，每次回應讀取上限為 1 MiB，工具呼叫上限為 30 秒，也會受任務 context 取消。舊版工具呼叫取消時，轉接器會嘗試送出 `notifications/cancelled`。領域伺服器負責停止遠端工作及回收資源。[舊版 Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)

## 可執行範例

自治宿主的 `-mcp` 參數會啟動只監聽 loopback 的 `2026-07-28` 筆記 MCP 伺服器。伺服器提供既有 `notes.read` 的 schema，驗證專用 token、MCP 標頭、Project、Workspace、使用者及筆記 ID，讀取宿主的 `welcome` 筆記。搭配 `-demo` 可用本機模型 fixture 跑完整流程。[筆記示範](../examples/embedded/README.md)
