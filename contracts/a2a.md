# 發布別名與 A2A 1.0

每個已發布的 Agent 或 Group 有自己的別名。管理者交付完整名片 URL、核准的業務輸入輸出 Schema、範例及認證方式。已知 URL 可直接查名片。需要動態探索時才使用 [分頁目錄](http-v1.md#消費端)。

| 路徑 | 用途 |
| --- | --- |
| `GET /agents/{alias}/.well-known/agent-card.json` | 取得 Agent Card，從 `supportedInterfaces` 選擇版本 1.0 的綁定，保留部署前綴 |
| `/agents/{alias}/http` | HTTP+JSON 基底，以下操作路徑均相對於此基底 |
| `POST /agents/{alias}/a2a` | JSON-RPC 2.0，使用 `Content-Type: application/json` |

名片和操作使用 `Authorization: Bearer <access_token>`。服務 Key、OAuth 服務及委派權杖的授權見[消費端身分](agent-consumers.md)。每次驗證 Workspace、Project、消費端、主體、動作及發布別名。查無與不可見的任務回相同錯誤。共用服務憑證時，產品後端須另行驗證登入者與對話、任務的歸屬。

## 送件與查詢

```http
POST /agents/summary/http/message:send HTTP/1.1
Host: gateway.example.invalid
Authorization: Bearer <access_token>
A2A-Version: 1.0
Content-Type: application/a2a+json
Accept: application/a2a+json

{"message":{"messageId":"notes-first","role":"ROLE_USER","parts":[{"data":{"text":"合成筆記"}}]},"configuration":{"returnImmediately":true}}
```

取回 `task.id` 後，可用同一別名的 `GET /tasks/{id}` 直接讀取 Task，或帶相同的 Bearer 與 `A2A-Version: 1.0` 向名片的 JSONRPC URL 送出下列請求並讀取 `result`。

```json
{"jsonrpc":"2.0","id":2,"method":"GetTask","params":{"id":"task-notes-1"}}
```

| 操作 | 行為 |
| --- | --- |
| `SendMessage` | JSON-RPC 的 `params` 使用上例送件本文，讀取 `result.task`。預設等到中斷或終態，立即回傳時以任務 ID 追蹤。 |
| `GetTask`、`ListTasks` | 只回傳授權範圍內的任務。HTTP 200 仍須檢查 `status.state`。完成後直接讀取並驗證 `artifacts[].parts[]`，結構化成果取 `data`。 |
| 補件 | `TASK_STATE_INPUT_REQUIRED` 時以原 `taskId`、`contextId` 及新 `messageId` 再送訊息。終態後追問只沿用對話 ID。 |
| 串流與訂閱 | 依名片能力使用 `POST /message:stream` 或 `POST /tasks/{id}:subscribe`。斷線先查狀態，未終止才重新訂閱。 |
| `CancelTask` | `POST /tasks/{id}:cancel`。取消受理後追蹤至終態，斷線不會自動取消。 |

同一消費端、主體與發布別名跨綁定共用任務及去重紀錄。回應遺失時沿用原 `messageId`、動作、對話、任務及業務輸入。重送先驗權，改變等待方式不另建任務。JSON-RPC 的 `id` 只配對回應，同一訊息識別碼改內容回 `-32602`，不可見任務回 `-32001`。

## 消費端 MCP

對 MCP 2026-07-28 的 `tools/call`，未知工具回 HTTP 400 與 JSON-RPC 錯誤碼 `-32602`。用戶端應讀取錯誤本文，避免將參數錯誤當成暫時性斷線重試。可用[三語用戶端](../integration/agent-gateway/interop/README.md)核對。

工具宿主連至共用的 `/mcp`（Streamable HTTP）。以 `tools/list` 取得當前 Project 可用的工具及核准的 `inputSchema`、`outputSchema`。以 `tools/call` 傳入工具名與業務參數，呼叫時重驗權限。直接讀取 `content` 或 `structuredContent`，檢查工具錯誤。只有協商支援 Tasks 擴充才使用非同步任務。消費端憑證不得轉送上游，也不能取代 Worker 憑證。

[協議範例與推播授權](../docs/requirements/agent-gateway/interfaces.md) · [調度與費用](workbench-dispatch-v1.md) · [A2A 1.0 規格](https://a2a-protocol.org/v1.0.0/specification/)
