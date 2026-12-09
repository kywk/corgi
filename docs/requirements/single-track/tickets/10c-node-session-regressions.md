# 10c: 節點 session 回歸修正

**對應需求：** ST-08

**What to build:** 修正 W4 完整測試剩餘的三項節點 session 回歸（詳見[驗收紀錄](../acceptance.md)「整合分支失敗清單」W4 列）。

**Blocked by:** 無（10、10b、07、09 已合併）

**Status:** done（c5da566）

- [x] `TestPostgresEA6NodeDirectFallback`：建立 session、升級 WebSocket 及長輪詢都帶入直連帳務協商，Gateway 保留節點帳務就緒，任務可走直連備援並取得收據。
- [x] `TestPostgresManagedMCPTool`：Runtime Manager 以領件後的心跳確認租約是否消失。持有有效租約的 Worker 能完成 v2 資源載入與 MCP 呼叫。
- [x] `TestLiveGatewayNodeSessions`：stdio Worker 宣告既有單席 `worker_pools` 設定中的模型，並領取 Agent 快照固定模型相符的任務。
- [x] 三項回歸與 `internal/gateway`、`cmd/worker-mcp`、`runtime`、`cmd/node` 套件通過。
