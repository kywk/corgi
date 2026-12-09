# 單軌重建分工任務

派工單位是[垂直切片 ticket](tickets/README.md)。本文件定義寫入範圍、共用介面主責、基線 schema 分區與檔案衝突規則。共用介面要變更時，先由主責更新契約或共用程式，再通知受影響的 ticket。

## 寫入範圍

| Ticket | 寫入範圍 | 不得修改 |
| --- | --- | --- |
| 01 | `contracts/`（文件、OpenAPI、fixture、契約測試） | Gateway 實作 |
| 02 | `db/`、`scripts/flyway.sh`、`internal/gateway/gateway.go`（遷移與版本檢查）、測試資料庫輔助、`integration/` 與 `deploy/` 的 compose、刪除 `internal/gateway/migrations/` | 領域邏輯（只做機械改名） |
| 03 | `admin_authorization.go`、`workbench_authorization.go`、`auth.go`（身分與角色）、`workbench_session.go`、`http.go`（角色指派路由） | 範圍解析 |
| 04 | `workbench_scope.go`（刪除）、`workbench_backfill.go`、`workbench_reconciliation.go`、`cmd/workbench-backfill`、新增 `scopes.go`（Workspace／Project API 與範圍解析）、`projects.go` 的範圍 CRUD 部分 | Key 與治理邏輯 |
| 05 | `projects.go`（Key、政策、限制）、`key_*.go`、`governance_settings.go`、`rate_limit.go`、`cmd/consumer-key-*`（刪除） | 送件與任務可見範圍 |
| 06 | `tasks.go`、`a2a*.go`、`workflows.go`、`workflow_views.go`、`resources.go`、`tool_grants*.go`、`workbench_dispatch*.go` | Key 核發與治理 |
| 07 | `models.go`、`model_*.go`、`workbench_providers.go`、`costs.go`、`nodes.go` 中的模型判斷 | 節點 session |
| 08 | `workspace_agents.go`、`company_agents.go`、`workbench_publication*.go`、`evaluation*.go`、`releases.go` | 資源政策解析 |
| 09 | `agent_resource*.go`、`agent_resources*.go`、Gateway 節點下發與 runtime assignment 中的資源專用分支、`contracts/agent-resource*.md` | 發布流程 |
| 10 | `runtime/`、`node_readiness.go`、`nodes.go` 中的協定與清單判斷、`cmd/node`、`cmd/worker-mcp`、`integration/outbound-sessions/` | 模型判斷 |
| 11 | `rudy_*.go`、`cmd/rudy-sandbox-worker`、`contracts/rudy-*.md` | Workspace 建立邏輯（使用 04 的入口） |
| 12 | `admin_tasks.go`、`task_operations.go`、`enterprise_diagnostics_*.go`、`audit.go`、`events.go`、`event_delivery.go` | Key 治理 |
| 13 | `ui/admin/`、`ui/packages/design-system`（必要時）、`ui/scripts/smoke.py` | 後端 |
| 14 | `examples/` | — |
| 15 | `integration/`（compose 由 02 建立後接手） | — |
| 16 | `docs/`、`AGENTS.md`、`README.md`、`contracts/openapi_test.go`（恢復嚴格比對） | 實作 |

## 共用介面主責

| 介面 | 唯一寫入主責 | 使用者 |
| --- | --- | --- |
| 契約、OpenAPI、fixture、事件目錄 | 01（之後由 PM 指定的契約維護者） | 全部 |
| Flyway 設定、腳本、測試資料庫輔助、Gateway 版本檢查 | 02 | 全部 |
| 角色與動作表、`g.route` 授權參數 | 03 | 04–12 |
| 範圍解析入口（`op.project(ws, p)` 與消費端身分的範圍） | 04 | 05–12 |
| `op.emit` 與事件主體範圍欄位 | 05（先依契約對齊 emit／outbox 寫入），之後 12 | 05、07、12 |

### 範圍解析入口（04，`internal/gateway/scopes.go`）

| 簽名 | 用途 |
| --- | --- |
| `op.project(ws, p string) (Project, error)` | 以完整範圍載入 Project；不存在回 `errNotFound`。不做授權。 |
| `op.authorizeScope(action, ws, p string) error` | 以工作台動作授權並確認範圍存在。動作缺失回 403；範圍不存在、`p` 缺 `ws`、或指派未涵蓋回 404。`ws`、`p` 皆空代表平台層。 |
| `op.authorizedProject(action, ws, p string) (Project, error)` | `authorizeScope` 後載入 Project。 |
| `op.pathProject(action string) (Project, error)` | 同上，範圍取自路由路徑值 `workspace_id`、`project_id`；並填入稽核事件的範圍。 |
| `op.requireExistingScope(Scope) error`、`op.resolveScope(workbenchScope)` | 只確認範圍存在。 |
| `op.visibleWorkspaces(action)`、`op.scopeFilterSQL(action, column, &args)` | 清單依動作過濾 Workspace。 |
| `workbenchConsumerScope(WorkbenchConsumerIdentity)` | 暫存：以 Key 驗證消費端範圍。05、06 改為 Key 自帶的 `(workspace_id, project_id)` 後刪除。 |

所有業務表的 `workspace_id`、`project_id` 欄位一律是 Workspace 與 Project 本身；Go 的 `Scope{ProjectID, WorkspaceID}` 與 `workbenchScope` 同義。新路由以 `g.route(pattern, adminSession, action, handler)` 註冊並在 handler 內呼叫上列入口授權。

## 基線 schema 分區

| 分區 | 主責 | 主要表 |
| --- | --- | --- |
| `scope` | 04 | `gateway_workspaces`、`gateway_projects` |
| `authz` | 03 | `gateway_admin_actors`、`gateway_sessions`、`gateway_oidc_transactions`、`gateway_workbench_role_assignments`、`gateway_workbench_assignment_revocations`、`gateway_admin_grant_revocations`、`gateway_bootstrap_credentials` |
| `keys` | 05 | `gateway_keys`、`gateway_key_*`、`gateway_actor_offboardings`、`gateway_governance_settings`、`gateway_cost_budgets`、`gateway_policy_versions` |
| `tasks` | 06 | `gateway_tasks`、`gateway_attempts`、`gateway_resumes`、`gateway_claim_requests`、`gateway_workflow_*`、`gateway_resource_leases`、`gateway_tool_grants`、`gateway_workbench_dispatch*`、`gateway_workbench_round_robin` |
| `models` | 07 | `gateway_workbench_provider*`、`gateway_provider_credentials`、`gateway_model_*`、`gateway_task_charges`、`gateway_cost_alert_period_events` |
| `agents` | 08 | `gateway_company_agents`、`gateway_project_agents`、`gateway_release_*`、`gateway_evaluation_*`、`gateway_workbench_rehearsal_*` |
| `agent_resources` | 09 | `gateway_agent_resource*`、`gateway_task_agent_resource_pins` |
| `nodes` | 10 | `gateway_nodes`、`gateway_node_projects`、`gateway_node_credentials`、`gateway_node_sessions`、`gateway_resource_pools` |
| `rudy` | 11 | `gateway_rudy_*` |
| `audit_events` | 12 | `gateway_audit*`、`gateway_event_*` |

分區內的表名在定稿時去除不再有意義的 `workbench_` 字首。

## 檔案衝突注意

- `projects.go`：04 先取出範圍 CRUD 到 `scopes.go`，05 在 04 合併後接手其餘部分。
- `auth.go`：03 先改角色與身分，05、06 在 03 合併後才改各自的掛鉤。
- `nodes.go`：07（模型判斷）與 10（協定與清單）可能同檔衝突，後合併者解衝突並重跑兩者的測試。
- `http.go` 路由註冊：每張 ticket 只改自己領域的 `g.route` 區塊；後合併者解衝突。
- `V1__baseline.sql`：只改自己的分區；跨分區外鍵依[實作計畫](implementation.md)規則。
