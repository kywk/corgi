# 受管節點與外部 Worker

先在 Gateway 配置節點身分、Project 授權、模型及能力。將範本複製至部署私有目錄，替換 gateway_url、node_id、workspace_id、project_id、result_url。每個程序分別注入自己的 GATEWAY_NODE_TOKEN 與回呼用 NOTES_CALLBACK_TOKEN。兩份範本是獨立節點，容量各為一。

從儲存庫根目錄建置，將執行檔放進 PATH。設定 NODE_CONFIG 或 WORKER_CONFIG 指向私有設定檔。

```sh
go install ./cmd/corgi-node ./cmd/corgi-worker-mcp
```

## Gateway 代理模型呼叫

使用 [node.json](node.json)。內建 Worker 主動連回 Gateway，模型走 gateway 路由。確認節點註冊、能力與專案相符，再送測試任務。

```sh
corgi-node -kind worker -config "$NODE_CONFIG"
```

## 由外部宿主執行

使用 [worker-mcp.json](worker-mcp.json)。將 state_dir、working_dir 改成專用可寫的絕對路徑，command 改為實際 Agent 宿主的啟動參數。宿主須支援 MCP stdio，將其 MCP server 命令設定為 `corgi-worker-mcp attach`（必要時填執行檔絕對路徑）。

```sh
corgi-worker-mcp serve -config "$WORKER_CONFIG"
```

serve 保管節點憑證並啟動宿主。宿主需將 CORGI_WORKER_ATTACH 傳給 attach 子程序，透過該席位的 socket 處理任務。勿直接把節點憑證傳給宿主。這個 MCP 介面用於領件，消費端另走[專案 MCP](../consumer-mcp/README.md)。

以上命令展示程序設定。[內建用戶端](../../runtime/client.go)領件時未指定 `leaseSeconds`，使用預設 180 秒。驗證 Gateway 請直接使用下列 HTTP 流程。離線驗證可執行 `go test ./cmd/corgi-node ./runtime/workermcp`。

## 領取任務

以節點 Bearer 呼叫 `POST /v1/nodes/{nodeId}/claim`。省略本文或送出 `{}` 時，執行租約為 180 秒。可用 `Content-Type: application/json` 送出 `{"leaseSeconds":300}`，範圍為 1 到 600 的整數，超出範圍回傳 400。節點心跳的存活期限另行計算。

沒有任務時回傳 204。領件成功時回傳 200，`assignment.input` 是最新一筆使用者訊息的輸入值。以下範例的輸入來自 A2A 的 data 物件。

```json
{
  "assignment": {
    "workspaceId": "workspace-1",
    "projectId": "project-1",
    "nodeId": "worker-1",
    "taskId": "task-1",
    "attemptId": "attempt-1",
    "targetAlias": "notes",
    "version": 2,
    "leaseExpiresAt": "2026-12-19T12:03:00Z",
    "input": {"text": "請摘要本次會議"}
  }
}
```

## 完成受管節點執行

以節點 Bearer 和 `Content-Type: application/json` 呼叫 `POST /v1/nodes/{nodeId}/attempts/{attemptId}/finish`，沿用 claim 的 `assignment.attemptId` 和 `assignment.version`。例如領到版本 2 時送出以下本文。

```json
{"version":2,"status":"completed","output":{"summary":"ok","count":2}}
```

完成時回 200，只有 `completed` 回傳簽章回條。409 表示版本或租約已失效，停止以該租約送件。詳見[節點契約](../../contracts/agent-nodes-v1.md#完成執行)。
