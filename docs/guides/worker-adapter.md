# 自訂 Worker Adapter 指南

自治宿主可以把自訂 `runtime.Worker` 傳給 `runtime.NewManager`。Runtime 管理領件、租約與回收，Worker 接收 `context.Context` 與 `runtime.Assignment`，在工作及資源停止後回傳 `runtime.Outcome`。互動式 Codex、Pi、Claude Code 適用另一個入口。 [Runtime](../../runtime/README.md) · [外部 Worker MCP](worker-mcp.md)

## 跑最小範例

```sh
go run ./examples/worker-adapter
go test ./examples/worker-adapter
```

預期輸出為 `succeeded results/attempt-example 3 words`。範例用固定的字數計算函式代替框架呼叫，將結果存在記憶體。測試驗證原 assignment 的結果引用與取消後等待清理。 [Worker 範例](../../examples/worker-adapter/main.go) · [合約測試](../../examples/worker-adapter/main_test.go)

## 使用者自行接入

提供模型時，依[推論供應服務 Skill（corgi-manager）](../../plugins/manager/skills/corgi-manager/SKILL.md) 確認端點、模型清單與容量。讓 Pi 等 AI 宿主接任務時，由使用者安裝並啟動宿主，載入 [Worker Skill](../../plugins/worker/skills/corgi-worker/SKILL.md)，將 stdio MCP 指向隨附的啟動器。[宿主設定範例](worker-mcp.md)
