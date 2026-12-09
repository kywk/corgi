# Worker 框架轉接

範例以 Go `runtime.Worker` 處理含 Workspace、Project、使用者及租約的 assignment。轉接器執行字數計算，依 attempt ID 保存結果，並在框架呼叫停止後才結束工作。實際接入時由 runtime 驗證租約並在呼叫 Worker 前載入適用的 v2 資源。 [接線指南](../../docs/guides/worker-adapter.md)

從儲存庫根目錄執行。預期輸出 `succeeded results/attempt-example 3 words`，測試核對結果參照及取消後的回收。

```sh
go run ./examples/worker-adapter
go test -count=1 ./examples/worker-adapter
```
