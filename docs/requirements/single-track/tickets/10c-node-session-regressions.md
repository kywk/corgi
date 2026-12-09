# 10c: 節點 session 回歸修正

**對應需求：** ST-08

**What to build:** 修正 W4 完整測試剩餘的三項節點 session 回歸（詳見[驗收紀錄](../acceptance.md)「整合分支失敗清單」W4 列）。

**Blocked by:** 無（10、10b、07、09 已合併）

**Status:** todo

- [ ] `TestPostgresEA6NodeDirectFallback`：Runtime Manager 開啟常駐 session 後任務停在 `queued`（`model_cost_route_unavailable`）。session 開啟與 WebSocket 升級需帶入直連帳務協商，Gateway 不得因 session 狀態重設節點的帳務就緒。
- [ ] `TestPostgresManagedMCPTool`：Manager 領取 v2 任務後在交給 Worker 或呼叫 MCP 前被標為 `cancelled`；查 session 狀態與 v2 租約／載入對帳。
- [ ] `TestLiveGatewayNodeSessions`：stdio Worker 報到缺可比對的模型群組，領件回 `empty`。依「Agent 固定 Provider／Model」定案，讓 stdio Worker 宣告固定模型，或 Gateway 以節點 `ready_models` 比對任務快照的 Provider／Model。
- [ ] 三項測試與 `cmd/worker-mcp`、`internal/gateway` 全套件通過。
