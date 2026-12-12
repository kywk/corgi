# 單軌重建 Ticket

此處保留重建工作包對照。現行派工見[Agent Gateway 任務](../../agent-gateway/tasks.md)，驗收見[放行條件](../../agent-gateway/acceptance.md)。

每張 ticket 是一段可單獨驗證的切片：在自己的寫入範圍內完成刪除舊軌、改掛新範圍、管理台或測試的對應變更，合併後整合分支必須能建置且已合併範圍的測試通過。**Blocked by** 的 ticket 全部完成後才能開工。派工規則見[開工說明](../kickoff.md)，交接狀態見[交接文件](../../../handoff/single-track.md)。

| Ticket | 標題 | Blocked by | 對應需求 |
| --- | --- | --- | --- |
| [01](01-contract-freeze.md) | 單軌契約凍結 | 無 | ST-03、ST-04、ST-05（契約面） |
| [02](02-flyway-baseline.md) | 導入 Flyway 與基線 schema | 01 | ST-10、ST-12（遷移） |
| [03](03-authorization.md) | 授權單軌 | 02 | ST-05 |
| [03b](03b-scope-filter-project-revocation.md) | 共用範圍過濾統一套用 Project 層撤銷 | 03、04、12 | ST-05 |
| [04](04-workspace-project-scope.md) | Workspace／Project 範圍 | 02 | ST-01、ST-02 |
| [05](05-project-keys-governance.md) | Project 設定與 Key 治理改掛新範圍 | 03、04 | ST-09、ST-12（治理過渡） |
| [06](06-consumer-api.md) | 消費端呼叫面 | 03、04 | ST-04 |
| [06b](06b-dispatch-model-routes.md) | 消費端調度支援全部模型路由 | 06、07、10c | ST-04、ST-06 |
| [07](07-models-costs.md) | Provider 模型、價格與成本 | 04 | ST-06 |
| [08](08-agents-publication.md) | Agent 分配、發布與評估 | 03、04 | ST-02、ST-03 |
| [09](09-agent-resource-policy.md) | Agent 資源政策單軌 | 08 | ST-07 |
| [10](10-nodes-runtime.md) | 節點與 runtime 單軌 | 02 | ST-08 |
| [10b](10b-worker-mcp-session-heartbeat.md) | worker-mcp 心跳改走 session | 10 | ST-08 |
| [10c](10c-node-session-regressions.md) | 節點 session 回歸修正 | 10、10b、07、09 | ST-08 |
| [11](11-rudy.md) | Rudy 改掛新範圍 | 04、08 | ST-02 |
| [12](12-queries-audit-events.md) | 任務查詢、稽核、事件與成本報表 | 05、06、07 | ST-02、ST-09 |
| [13](13-admin-console.md) | 管理台收斂 | 01（開工）；05–12（收尾） | ST-11 |
| [14](14-examples.md) | examples 改寫 | 05、06、07、08、10、11 | ST-13 |
| [15](15-integration.md) | integration 重整 | 05、06、07、08、09、10、10b、11、12 | ST-12、ST-13 |
| [16](16-docs-acceptance.md) | 文件、規則與完整驗收 | 01–15、03b、06b、10b、10c | ST-12、ST-13 |
| [17](17-browser-subcases.md) | 瀏覽器子案例對齊單軌管理台 | 16（ST-A8 驗收後發現） | ST-11、ST-12 |
| [18](18-rudy-console-regressions.md) | Rudy 管理台回歸修正 | 17（判定時發現） | ST-11 |

## 派工前沿

| 時點 | 可並行開工 |
| --- | --- |
| 立即 | 01 |
| 01 完成 | 02、13（以契約 fixture 開發） |
| 02 完成 | 03、04、10 |
| 03、04 完成 | 05、06、08；只需 04：07 |
| 08 完成 | 09、11 |
| 10 完成 | 10b |
| 05、06、07 完成 | 12 |
| 05–12 完成 | 13 收尾、14、15 |
| 05–12 完成（已達成） | 03b、10c、13 第二階段、14、15 可並行 |
| 13、14 回報調度缺口 | 06b |
| 01–15、03b、06b、10c 完成 | 16 |

## 狀態

ticket 檔案的 **Status** 欄位與勾選框是唯一的進度來源。開工時改為 `in-progress（<分支>）`，合併後改為 `done（<提交>）`，並勾選已驗證的條件。
