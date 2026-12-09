# 功能對接矩陣

唯一範圍模型是 Workspace ⊃ Project（[單軌重建規格](../single-track/spec.md)）。本文件列出工作台各項能力對應的 API 與程式入口，供規劃、分工與驗收查找；欄位、權限與錯誤碼以 [HTTP v1](../../../contracts/http-v1.md) 與 [OpenAPI](../../../contracts/openapi-v1.json) 為準，專題契約見[模型來源](../../../contracts/workbench-providers-v1.md)、[目標調度](../../../contracts/workbench-dispatch-v1.md)、[資源與發布](../../../contracts/project-workbench-publication.md)、[隔離演練](../../../contracts/workbench-rehearsal-v1.md)。驗收編號對應[產品規格](SPEC.md)；驗收結果見[單軌驗收紀錄](../single-track/acceptance.md)。

表中管理端路徑省略 `/v1/admin`；`W` 代表 `/workspaces/{workspace_id}`，`P` 代表 `W/projects/{project_id}`。

| 工作台能力 | API 與程式入口 | 行為重點與驗收 |
| --- | --- | --- |
| 登入與會話 | `/session`、`/session/oidc`、`/session/oidc/callback`、`/actors/{actor_id}/sessions`、`/actors/{actor_id}/offboard`、`/actors/{actor_id}/grant-revocations`；[OIDC](../../../internal/gateway/oidc.go) | 伺服器會話、以 `(iss, sub)` 識別的具名 actor、逐請求重算角色指派與撤權。PW-08/09 |
| 角色與有效權限 | `/role-assignments`、`/role-assignments/{assignment_id}`、`.../revoke`、`/effective-permissions`；[授權](../../../internal/gateway/admin_authorization.go) | 授權只有一套「動作 × 範圍」。動作缺少回 403，目標超出範圍回 404；最後一位 `superadmin` 受保護。PW-08 |
| Workspace 與 Project | `/workspaces`、`W`、`W/status`、`W/projects`、`P`、`P/status`、`P/policy`；[範圍路由](../../../internal/gateway/scopes.go) | Project 隸屬單一 Workspace，是消費端認證與發布邊界。同 Workspace 兩個 Project 的 Key、發布與工作互相隔離；跨 Workspace 一律 404。PW-01 |
| 消費端 Key | `P/keys`、`P/keys/{key_id}`（`rotate`、`suspend`、`resume`、`claim`、`cost-alerts/{currency}`）、`P/key-requests`、`P/key-reviews`、`/security/leaked-tokens`；[治理規格](../consumer-governance/spec.md) | Key 只有消費端用途；一次性顯示、輪替重疊期、暫停、離職交接、複核與外洩通報。PW-01/08 |
| Provider 與模型 | `/providers`、`/providers/{provider_id}`（`credentials`、`models`、`models/{model_id}/prices`、`sync`）、`W/provider-grants`、`W/models`；[模型管理](../../../ui/admin/src/models.tsx) | Provider ID＋模型 ID 識別模型；價格與備援掛在 Provider 模型。Workspace 需取得 Provider 授權，撤銷後新調度略過該來源。PW-02/03 |
| 節點與外部 AI Manager | `/nodes`、`/nodes/availability`、`/nodes/{node_id}/credentials`、`/resource-pools/{pool_id}`；節點端 `/v1/nodes/{node_id}/sessions`（WebSocket 或長輪詢）、`claim`、attempt 路徑；[節點](../../../contracts/agent-nodes-v1.md) · [session](../../../contracts/node-sessions-v1.md) · [MCP](../../../contracts/mcp.md) | 節點由出站 session 連線，Manager 宣告模型清單 revision。模型可選與節點可服務分別顯示。PW-02/05 |
| Agent、Group、送件 | `/company-agents`、`P/agents`、`P/publication`；消費端 `GET /v1/targets`、`POST /v1/tasks`、`GET /v1/tasks/{id}`、`cancel`、`resume`、`result`；[調度](../../../contracts/workbench-dispatch-v1.md) | 以 `target.type` 區分 Agent 與 Group；成員順序與分流、failover attempts、冪等鍵。工具權限與已驗證原使用者隨請求傳遞。PW-01/03/05 |
| Harness、Skill 與治理 | `/agent-resources`、`P/agent-resources`、`P/effective-agent-resources`、資源 policy 與 emergency-disable；[資源契約](../../../contracts/agent-resources-v1.md) · [政策](../../../contracts/agent-resource-policy.md) | 不可變版本、多附件、引用影響與緊急封鎖；經 Group 呼叫才套用 Group 配置。PW-04/07 |
| 發布與版本試跑 | `/release-inbox`、`P/publication/drafts`、`P/publication/revisions`、`P/publication/agents/{agent_id}/evaluation/*`、`P/agents/{agent_id}/drafts`；[發布](../../../internal/gateway/release_publish.go) · [試跑](../../../internal/gateway/evaluation_worker.go) | 公司版本、Project 分配、對外目標分別版本化；雙人覆核、預檢、樂觀鎖（衝突回 409 `version_conflict`）。PW-03/07 |
| 工作、演練、工作流程 | `/tasks`、`/tasks/{id}`（`diagnostics`、`agent-configuration`）、`/workflow-runs`、`P/rehearsals/*`；[診斷 UI](../../../ui/admin/src/enterprise/diagnostics.tsx) | 分頁、狀態與原因；每次選路的結果、有效 Provider／模型與覆寫來源；演練有獨立執行類型。PW-04/05 |
| 成本統計與對帳 | `/statistics`、`/costs`、`P/cost-budgets/{currency}`、`P/cost-reconciliations`、attempt 的 reserve／start／settle；[帳本](../../../internal/gateway/costs.go) | 以帳本與收據統計，不按現行牌價重算歷史；分幣別核對預留、已結算與未知狀態。PW-05/06 |
| 稽核查詢與匯出 | `/audit`、`/audit/events`、`/audit/exports`、checkpoint 與 ack；[稽核路由](../../../internal/gateway/enterprise_diagnostics_routes.go) | 伺服端範圍裁切；匯出另驗 `audit.export`，撤權後下一次請求重判。PW-09 |
| 事件出口 | `/event-subscriptions/{id}`、`.../deliveries`、`.../rotate-secret`、`/event-deliveries/{id}/redeliver`；[事件契約](../../../contracts/consumer-events-v1.md) | 事件帶 `workspace_id`、`project_id`；webhook secret 輪替期間雙簽章。 |
| Rudy 助手 | `/rudy/chat`、`/rudy/gateway`、`W/rudy/*`、`/rudy/workspaces/preflights`；[Rudy 契約](../../../contracts/rudy-gateway-v1.md) | 建立 Workspace 的套用走與 Workspace API 相同的授權與稽核。 |
| 外框、品牌、導覽 | [管理台路由](../../../ui/admin/src/routes.ts)、[設計系統](../../../ui/packages/design-system)、[選定原型](../../design/agent-platform/project.html) | 實作於 `ui/admin` 與共用元件；每頁處理載入、空資料、錯誤與過期授權，正式資料來自 API。PW-10 |

## 下游宿主接入

宿主以 Project Key 呼叫 `/v1/targets` 與 `/v1/tasks`，並轉送可信的使用者身分。接入說明與驗收：[消費端交接](../../handoff/project-workbench-consumers.md) · [產品租戶驗收](../../guides/product-tenant-acceptance.md) · [A2A](../../../contracts/a2a.md) · [Go 內嵌範例](../../../examples/embedded/README.md) · [A2／A4 與跨元件 runner](../../../integration/README.md)。

## 已知限制

- 外部 Worker Pool 只宣告模型名稱，同一 Project 兩個外部 Provider 宣告同名模型時，無法依 Provider 區分席位。
- 內建直連 runtime 在直連路徑全數確定未送出時，不會自動回報 `dispatch_outcome: "not_sent"`；Group 換 Agent 需執行端回報。
