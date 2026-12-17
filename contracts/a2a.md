# 發布別名與 A2A 1.0

送件遇到[任務成功費硬上限](http-v1.md#任務成功費預算與彙總)時，A2A HTTP 回 403。讀取 error.details 中的 reason，task_budget_exhausted 表示額度不足，task_price_unavailable 表示無法計價。請勿改派或自動重送。

Agent 與 Group 的發布別名在 Project 內唯一。Corgi 使用正式 Project ID 產生名片、介面及任務網址，保留公開部署前綴。管理者交付完整名片 URL、核准的業務輸入輸出 Schema、範例及認證方式。已知 URL 可直接查名片。持 Workspace API Key 需要動態探索時可使用 [分頁目錄](http-v1.md#消費端)。

| 路徑 | 用途 |
| --- | --- |
| `GET /v1/projects/{project}/agents/{alias}/.well-known/agent-card.json` | 取得 Agent Card，從 `supportedInterfaces` 選擇版本 1.0 的綁定，保留部署前綴 |
| `/v1/projects/{project}/agents/{alias}/http` | HTTP+JSON 基底，以下操作路徑均相對於此基底 |
| `POST /v1/projects/{project}/agents/{alias}/a2a` | JSON-RPC 2.0，使用 `Content-Type: application/json` |

名片和操作使用 `Authorization: Bearer <access_token>`。Workspace API Key、OAuth 服務及委派權杖的授權見[消費端身分](agent-consumers.md)。每次驗證 Workspace、Project、消費端、主體、動作及發布別名。查無與不可見的任務回相同錯誤。共用服務憑證時，產品後端須另行驗證登入者與對話、任務的歸屬。

Corgi SDK 以 Workspace API Key 分專案握手。獨立 A2A Client 可以 OAuth 直連，依該服務名片宣告操作，不需要 Corgi 握手。對 Corgi 的 OAuth 綁定仍限原專案。管理者使用具名管理會話設定綁定與開關。

## 送件與查詢

```http
POST /v1/projects/prj_019b4a2e-7c12-7000-8000-123456789abc/agents/summary/http/message:send HTTP/1.1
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

同一 Workspace、Project、消費端、主體與發布別名跨綁定共用任務及去重紀錄。回應遺失時沿用原 `messageId`、動作、對話、任務及業務輸入。重送先驗權，改變等待方式不另建任務。JSON-RPC 的 `id` 只配對回應，同一訊息識別碼改內容回 `-32602`，不可見任務回 `-32001`。

### 任務歸屬與下載

所有相對路徑沿用原專案、別名與綁定。串流、訂閱、推播、續行、取消及成果都要核對原任務歸屬。關閉 Project 或目標後拒絕新工作和補件，既有任務仍可依權限讀取或取消。撤權後不得以原網址取件。

Corgi 大檔使用 `GET /artifacts/download?project={正式ID}&task=…&artifact=…&part=…&expires=…&sig=…`。原主體須附 Bearer，驗證同源、同部署前綴及唯一的 `project`，保留全部簽章參數原樣下載。[下載契約](http-v1.md#探索與成果)

## 消費端 MCP

對 MCP 2026-07-28 的 `tools/call`，未知工具回 HTTP 400 與 JSON-RPC 錯誤碼 `-32602`。用戶端應讀取錯誤本文，避免將參數錯誤當成暫時性斷線重試。可用[三語用戶端](../integration/agent-gateway/interop/README.md)核對。

工具宿主連至專案的 `/v1/projects/{project}/mcp`（[Streamable HTTP](mcp.md#消費端工具入口)）。以 `tools/list` 取得當前 Project 可用的工具及核准的 `inputSchema`、`outputSchema`。以 `tools/call` 傳入工具名與業務參數，呼叫時重驗權限。直接讀取 `content` 或 `structuredContent`，檢查工具錯誤。只有協商支援 Tasks 擴充才使用非同步任務。消費端憑證不得轉送上游，也不能取代 Worker 憑證。

[協議範例與推播授權](../docs/requirements/agent-gateway/interfaces.md) · [調度與費用](workbench-dispatch-v1.md) · [A2A 1.0 規格](https://a2a-protocol.org/v1.0.0/specification/)
