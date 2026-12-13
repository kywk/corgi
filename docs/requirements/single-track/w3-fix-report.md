# W3-fix 驗收紀錄

修正分支已同步單軌基準 `b61b52b`，包含 09、11、12 的合併。變更範圍為 Go 測試、測試資料與瀏覽器驗收 fixture。

## 已修正

| 範圍 | 修正與驗證案例 |
| --- | --- |
| Workspace、Project 與角色 | 共用 helper 使用完整範圍建立 Key、分配 Agent、設定政策與核發節點。跨 Workspace 的同名 Project、跨譜系及跨使用者拒絕案例由 `TestPostgresProjectBoundary`、`TestPostgresClaimByTask`、`TestPostgresEnterpriseEmbeddedScope` 驗證。 |
| Provider 與模型 | 透過 Provider 清冊、明確的 Provider／Model 配對及 Workspace 授權建立 fixture。節點與模型帳本測試從任務入庫邊界起跑，保留實際領件、放行、結算與撤權流程。`TestPostgresWorkbenchProviderLifecycle` 驗證同名模型的精確配對，`TestPostgresNodeDirectModelAccounting` 驗證雙欄位就緒通報與兩階段放行。 |
| Key 與譜系 | 移除 `stSeedKey` 的直接寫入，改由管理 API 核發具期限與譜系的 Key。測試任務與成本歷史使用實際核發的譜系。`TestPostgresEA5ScopedCosts` 通過，GA14 涵蓋輪替前後 Key 的費用合併。 |
| v2 資源 | 測試快照由 Gateway 的資源解析器產生。節點採 v2 宣告、完整範圍核准及載入收據。Manager 五個席位使用各自固定的模型，驗證滿載、排隊與指定模型的席位釋出。 |
| Rudy | 共用註冊改用 v2，普通節點另宣告已就緒模型。排空訊號走節點 session，價目跟隨清冊中的模型版本，清理稽核依完整範圍查核。指定九項定向測試全數通過。 |

### Rudy 定向驗收

- `TestPostgresRudyApplyResourceEvidence`、`TestPostgresRudyApplyTicketEvidence`、`TestPostgresRudyHistorySandbox`
- `TestPostgresRudySandbox`、`TestPostgresRudySandboxRouting`、`TestPostgresRudySandboxTimeout`
- `TestPostgresRudySandboxManagerTransport`、`TestPostgresRudySandboxTestSite`、`TestPostgresRudySandboxTestSiteToolPolicy`

## 疑似產品回歸

| 測試 | 重現結果與線索 | 疑似負責票 |
| --- | --- | --- |
| `TestPostgresEA6NodeDirectFallback` | 使用實際 Runtime Manager 開啟常駐 session 後，任務停在 `queued`，原因為 `model_cost_route_unavailable`。Runtime 的 session 開啟與 WebSocket 升級未帶入直連帳務協商，Gateway 依 session 狀態重設節點的帳務就緒。以相同模型走具帳務協商的節點測試可領件及結算。 | 10b、07 |
| `TestPostgresManagedMCPTool` | 實際 Runtime Manager 領取 v2 任務後，任務在交給 Worker 或呼叫 MCP 前進入 `cancelled`。目前線索指向 session 狀態與 v2 租約／載入對帳，九個子案例皆可重現。 | 10b、09 |
| `TestLiveGatewayNodeSessions` | stdio Worker 完成 v2 報到，WebSocket、長輪詢與 session 取代三個案例都在領取固定模型任務時收到 `empty`。stdio 報到缺少可比對的模型群組，而 Gateway 以群組模型比對任務快照；宣告固定模型群組的 Manager 可正常領件。 | 10、10b |

09、11、12 皆已合併。完整重跑的剩餘失敗由上表追蹤。

## 完整驗證

`go build ./...`、`go vet ./...` 和 `git diff --check` 通過。已使用指定的 PostgreSQL 執行 `go test -json -count=1 -p 1 ./internal/gateway ./cmd/worker-mcp ./integration`。

| 套件 | 通過 | 失敗 | 略過 |
| --- | ---: | ---: | ---: |
| `internal/gateway` | 223 | 2 | 10 |
| `cmd/worker-mcp` | 36 | 1 | 4 |
| `integration` | 13 | 0 | 14 |
| 合計 | 272 | 3 | 28 |

以頂層測試計數。對照 W3 的 114 個失敗，108 個同名測試通過，4 個原測試已移除或替換，2 個同名測試仍失敗。`TestPostgresManagedMCPTool` 是這次在 v2 資源流程下另外重現的失敗。

### 略過與待環境驗證

- Gateway 的 10 項頂層略過為瀏覽器案例。Integration 的 14 項頂層略過涉及瀏覽器及隔離部署環境。
- Integration 另有 `TestA4` 的 5 個部署子案例，以及 GA12、GA14、GA15 的 3 個瀏覽器子案例略過。
- Worker MCP 的 4 項包含 2 個待真實宿主的案例與 2 個由測試啟動的子程序入口。
