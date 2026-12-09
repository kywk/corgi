# Worker 框架轉接

範例以 Go `runtime.Worker` 處理含 Workspace、Project、使用者及租約的 assignment。轉接器執行字數計算，依 attempt ID 保存結果，並在框架呼叫停止後才結束工作。實際接入時由 runtime 驗證租約並在呼叫 Worker 前載入適用的 v2 資源。 [接線指南](../../docs/guides/worker-adapter.md)

外部宿主使用 `worker-mcp` 報到時，在 `worker_pools` 每個指定模型的群組填入 `provider_id` 和 `model`，與公司 Agent 的 `provider_id` 和 `model_id` 相符。節點所屬 Workspace 須取得該 MCP AI Manager Provider 的授權。 [外部 Worker 節點設定](../worker-mcp/node.json)

從儲存庫根目錄執行。預期輸出 `succeeded results/attempt-example 3 words`，測試核對結果參照及取消後的回收。

```sh
go run ./examples/worker-adapter
go test -count=1 ./examples/worker-adapter
```
