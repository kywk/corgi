# Corgi A2A 1.0

Corgi 可將一個已分配的公司 Agent 提供給 A2A 消費端。每個 Gateway 執行個體設定一組 Project、Workspace 與公司 Agent ID。A2A 新任務與 HTTP 送件共用 Agent 授權、執行快照、排程及計價。介面採用 JSON-RPC 2.0。[A2A 1.0.0 規格](https://a2a-protocol.org/v1.0.0/specification/) · [協定欄位定義](https://github.com/a2aproject/A2A/blob/v1.0.0/specification/a2a.proto)

受管 Project 的 A2A 送件與讀取使用共用資源政策和交付閘門。若結果由 Gateway 驗證，原使用者可透過 `GET /v1/tasks/{id}/result` 取用。A2A artifact 仍投影通過檢查的 `resultRef`。[runtime v2](agent-resource-runtime-v2.md#交付與對帳)

| 路徑 | 用途 |
| --- | --- |
| `GET /.well-known/agent-card.json` | 使用 Project key 與原使用者讀取 Agent Card，取得 Agent 名稱、ID、認證方式及 RPC 網址 |
| `POST /a2a` 或 `POST /a2a/` | `SendMessage`、`GetTask`、`ListTasks`、`CancelTask` |

## 設定

獨立服務以 `GATEWAY_A2A_CONFIG` 啟用。先讓 `superadmin` 建立公司 Agent，配置到目標 Project，設定 Project 政策與所需模型，並讓可用的節點報到。以下使用本機的 `notes-summary` 範例。[目錄與分配](http-v1.md#公司-agent-目錄與-project-agent)

```sh
export GATEWAY_A2A_CONFIG='{
  "public_url": "http://127.0.0.1:8080/a2a",
  "project_id": "notes-project",
  "workspace_id": "qa",
  "agent_id": "notes-summary",
  "description": "接收文字並產生摘要。"
}'
go run ./cmd/gateway
```

`public_url` 是客戶端從 Agent Card 取得的完整 RPC 網址。正式環境請填寫對外的 HTTPS 網址，並讓反向代理接受網址含尾斜線與省略尾斜線的 POST。Agent Card 使用公司 Agent 的 `name` 與 `id`，描述使用 `description`。執行與費率設定由公司 Agent 目錄及 Project Agent 配置提供。獨立服務可同時設定 `GATEWAY_ADMIN_DIR` 提供管理頁。A2A 預設關閉。

內嵌宿主在 `gateway.Open` 傳入 `Config.A2A`，將 `app.Handler()` 掛載於 Agent Card 與兩條 RPC 路徑。若宿主把整個內嵌 handler 掛在根路徑，該 handler 已包含所需的 A2A 路徑。

```go
app, err := gateway.Open(ctx, gateway.Config{
    DatabaseURL: dsn, EncryptionKey: key,
    A2A: &gateway.A2AConfig{
        PublicURL: "https://agent.example.com/a2a",
        WorkspaceID: "ws-notes", ProjectID: "pr-notes", AgentID: "notes-summary",
        Description: "接收文字並產生摘要。",
    },
})
if err != nil {
    return err
}
defer app.Close()
mux.Handle(gateway.A2APath, app.Handler())
mux.Handle(gateway.A2APath+"/{$}", app.Handler())
mux.Handle(gateway.A2AAgentCardPath, app.Handler())
```

## 認證與識別碼

RPC 使用 `Content-Type: application/json` 與 `A2A-Version: 1.0`。RPC 與 Agent Card 均使用 `Authorization: Bearer <project_key>`。持有 Project Key 的後端須先驗證使用者，再以 `X-Gateway-User-ID` 傳入其身分。Gateway 依 Key 確認 Workspace、Project 與譜系。Agent Card 只對獲配且符合執行政策的 Agent 回 200。

RPC `params` 接受 camelCase 與 protobuf 原始的 snake_case 欄位名稱。同一物件內重複提供同一欄位會回 `-32602`，例如同時送出 `contextId` 和 `context_id`。回應使用 camelCase。兩條 RPC 路徑在 `params`、`configuration` 或 `metadata` 遇到 Agent、Workspace、模型、工具、節點或費率等執行覆寫欄位時回 `-32602`。`parts[].data` 保留自訂鍵，作為 Agent 的業務輸入。[ProtoJSON 欄位名稱](https://protobuf.dev/programming-guides/json/#field-names-as-json-keys)

Agent Card 與 `SendMessage` 建立新任務時使用設定的 Agent。`GetTask`、`ListTasks`、`CancelTask` 與補件依 Key 所屬 Project、原使用者及 Key 譜系授權。相同所有者可用 A2A 讀取或取消 HTTP 建立的任務，也可用 `GET /v1/tasks/{id}` 讀取 A2A 建立的任務。HTTP 任務的 `contextId` 預設為任務 ID。查無任務、超出範圍或向已停用或撤銷的 Agent 提交新工作時，回 JSON-RPC `-32001`。缺少或撤銷憑證回 HTTP `401`，角色或政策拒絕操作回 HTTP `403`。

## 呼叫方式

```sh
export A2A_URL='http://127.0.0.1:8080/a2a'
# A2A_PROJECT_KEY 和 A2A_USER_ID 由呼叫端提供。
curl -fsS 'http://127.0.0.1:8080/.well-known/agent-card.json' \
  -H "Authorization: Bearer $A2A_PROJECT_KEY" \
  -H "X-Gateway-User-ID: $A2A_USER_ID"

rpc() {
  curl -sS "$A2A_URL" \
    -H 'Content-Type: application/json' \
    -H 'A2A-Version: 1.0' \
    -H "Authorization: Bearer $A2A_PROJECT_KEY" \
    -H "X-Gateway-User-ID: $A2A_USER_ID" \
    --data "$1"
}

rpc '{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{
  "message":{"messageId":"summary-1","role":"ROLE_USER","parts":[{"text":"請摘要這段內容。"}]},
  "configuration":{"returnImmediately":true}
}}'
```

`SendMessage` 的任務位於 `result.task`。`returnImmediately: true` 會立即回傳任務，供 `GetTask` 輪詢。預設會等到任務完成、失敗、取消或需要輸入。等待達 60 秒時回 HTTP `504`，已提交的任務會繼續執行。可用原 `messageId` 重送相同輸入，並指定立即回傳以取得任務。

支援 `text`（`text/plain`）與 `data`（`application/json`）part。執行器會在 `input` 收到 `{"parts":[{"text":"…"}]}` 形狀的 JSON，補件則使用 `resume_input`。同一 Project、使用者與 Key 譜系在授權有效時重送相同的建立訊息，可取得原任務。補件的冪等範圍是該任務。重用 `messageId` 且改變輸入時回 `-32602`。

取得 `result.task.id` 與 `result.task.contextId` 後，可替換下列範例的識別碼。

```sh
rpc '{"jsonrpc":"2.0","id":2,"method":"GetTask","params":{"id":"TASK_ID"}}'
rpc '{"jsonrpc":"2.0","id":3,"method":"ListTasks","params":{"contextId":"CONTEXT_ID","pageSize":10,"includeArtifacts":true}}'
rpc '{"jsonrpc":"2.0","id":4,"method":"SendMessage","params":{
  "message":{"messageId":"summary-2","taskId":"TASK_ID","contextId":"CONTEXT_ID",
             "role":"ROLE_USER","parts":[{"data":{"language":"zh-TW"}}]},
  "configuration":{"returnImmediately":true}
}}'
rpc '{"jsonrpc":"2.0","id":5,"method":"CancelTask","params":{"id":"TASK_ID"}}'
```

收到 `TASK_STATE_INPUT_REQUIRED` 時，用新的 `messageId` 和原 `taskId` 送出補件。`contextId` 可省略，若有填寫須與任務相符。補件沿用任務識別碼，以新的 attempt 排程。只帶已授權的 `contextId` 時，會在同一對話建立新任務。`referenceTaskIds` 必須屬於相同的 Project、使用者與 Key 譜系。

`ListTasks` 依狀態更新時間由新到舊排序，支援 `contextId`、`status`、`statusTimestampAfter` 篩選。`pageSize` 預設 50，可設定 1 至 100。下一頁沿用原篩選條件，將 `nextPageToken` 傳入 `pageToken`。空字串表示最後一頁。清單預設省略 `artifacts`，可用 `includeArtifacts: true` 取得。任務回應目前省略選用的 `history`。

| Corgi 狀態 | A2A `status.state` |
| --- | --- |
| `queued` | `TASK_STATE_SUBMITTED` |
| `running`、`cancelling` | `TASK_STATE_WORKING` |
| `waiting_input` | `TASK_STATE_INPUT_REQUIRED` |
| `succeeded` | `TASK_STATE_COMPLETED` |
| `failed` | `TASK_STATE_FAILED` |
| `cancelled` | `TASK_STATE_CANCELED` |

排隊或等待輸入的任務可立即取消。執行中的任務在收到取消請求後維持 `TASK_STATE_WORKING`，直到節點確認回收原租約才進入 `TASK_STATE_CANCELED`。已終止的任務回 `-32002`。若任務有結果參照，`artifacts` 包含 `artifactId: "result"`，其 `parts[0].data.resultRef` 為宿主管理的結果識別碼。結果內容仍由宿主依原授權提供。

A2A 取消與 HTTP 任務取消共用受管模型預留處理。取消時尚未核發送出許可的預留會釋放，可能已送出的呼叫保留待對帳。成功任務費沿用原送件快照並依任務 ID 只結算一筆。帳務資料由授權的管理端讀取。[成本與預算](http-v1.md#模型成本預算與對帳)

此介面使用單筆 JSON-RPC 請求，Agent Card 的串流、推播及延伸名片能力為 `false`。

## 驗證

以 `GATEWAY_TEST_DATABASE_URL` 指向 PostgreSQL 測試資料庫，執行下列指令。測試透過 Flyway 範本建立隔離資料庫，驗證服務探索、認證、HTTP 與 A2A 任務互查、範圍隔離、分頁、補件、結果參照與取消後的席位回收。

```sh
go test -race ./... -run '^TestPostgresA2A$' -count=1 -v
```
