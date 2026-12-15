# 單軌重建介面設計

本頁保留前期設計與驗收脈絡。現行需求見[需求索引](../README.md)，交付與重驗依[Agent Gateway 驗收表](../agent-gateway/acceptance.md)。

## 共通規則

- 專案範圍以 `(workspace_id, project_id)` 識別。Project ID 在 Workspace 內唯一，全平台以兩者組合定位。
- 範圍外讀取與查無資源使用相同錯誤，各協議依契約映射。
- 管理與產品操作依 [HTTP v1](../../../contracts/http-v1.md)。
- Workspace 管理 Key 譜系，專案授權列使用正式 `projectId`。欄位名稱與是否包含專案依個別 API 及事件契約。
- 契約只描述現行行為，不寫「相容」「升級順序」「舊版」章節。

## 資料模型

下表說明核心資料的歸屬。完整欄位與外鍵見 [Flyway 遷移](../../../db/migrations/)。

| 表 | 主鍵 | 重點欄位 | 取代 |
| --- | --- | --- | --- |
| `gateway_workspaces` | `id` | `name`、`status`（`active`／`archived`）、`created_at` | 舊 `gateway_workbench_workspaces` 與舊 `gateway_workspaces`（舊語意） |
| `gateway_projects` | `(workspace_id, id)` | `slug`、`name`、`background`、`status`（`active`／`suspended`／`archived`）、`policy`、`policy_version`、`limits`、`rps_limit`、`model_used`、`model_reserved`、`created_at` | 舊 `gateway_projects`、`gateway_workbench_projects` |
| `gateway_keys` | `id` | 以 `workspace_id,lineage_id` 連結 `gateway_key_lineages`。逐專案授權存於 `gateway_consumers` | [現行資料模型](../project-availability/data-model.md) |
| `gateway_project_agents` | `(workspace_id, project_id, agent_id)` | 分配的公司 Agent 版本與專案客製 | 舊 `gateway_workspace_agents` |
| `gateway_tasks` 等任務與帳本表 | 原主鍵 | `workspace_id`、`project_id` 改為指向新 Project 的外鍵；Key 任務綁定譜系，OAuth 任務無 Key 譜系 | — |

整併規則：

1. 刪除 `gateway_workbench_scope_mappings`、`gateway_workbench_workspaces`、`gateway_workbench_projects`；`workbench_` 字首只在其語意仍是「工作台功能」時保留（例如派工、演練、Provider），否則改名去除。
2. 刪除 `gateway_agent_resource_policy_project_modes`、`gateway_agent_resource_policy_migration_previews`、`gateway_models`（Project 層級 v1 模型）及只為舊軌存在的欄位：`legacy_visibility_until`、`legacy_resource`、`token_format`、`environment_backfilled` 相關欄位。
3. 刪除 `gateway_schema_migrations`；版本紀錄改為 Flyway 的 `flyway_schema_history`。
4. 不保留任何 `INSERT`／`UPDATE` 資料轉換。基線只允許產品必要的參考資料（例如治理設定預設列）。
5. 各領域 ticket 對自己負責的表做最終定稿，見[分工任務](delegation.md)的「基線 schema 分區」。

## Flyway

| 項目 | 規範 |
| --- | --- |
| 位置 | 使用 [db/migrations/](../../../db/migrations/) 的完整遷移集合。 |
| 設定 | `db/flyway.toml`：`locations = filesystem:db/migrations`、`validateMigrationNaming = true`、`cleanDisabled = true`、`baselineOnMigrate = false`。連線資訊只從環境變數讀取（`FLYWAY_URL`、`FLYWAY_USER`、`FLYWAY_PASSWORD`），不寫入檔案。 |
| 執行 | `scripts/flyway.sh <command>`：有本機 `flyway` CLI 就用，否則用固定版本的 `flyway/flyway` 容器映像。版本固定在腳本與 compose，升級版本視同依賴升級。 |
| Gateway | 移除內嵌遷移與 `migrate()`。啟動時讀 `flyway_schema_history` 最新成功版本，與編譯時嵌入的預期版本（`db/migrations` 最大版本號）比對，不一致則拒絕啟動，錯誤訊息指出目前與預期版本。 |
| 測試 | Go 測試輔助以 `db/migrations` 內容的雜湊命名範本資料庫（`corgi_tpl_<hash>`），以 advisory lock 保證只建一次並由 Flyway 套用；每個測試以 `CREATE DATABASE ... TEMPLATE` 建立獨立資料庫，結束後刪除。`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB` 權限。 |
| Compose | `integration/` 與 `deploy/` 的 compose 新增一次性 `flyway` 服務；Gateway 以 `depends_on: condition: service_completed_successfully` 等待。 |
| 本地重建 | 只在本地以 `FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean` 後再 `migrate`。共用或正式環境永不 `clean`。 |
| 版本維護 | 可修改或整併已合併版本。同步調整相依 SQL、版本檢查與測試，再以空庫驗證。 |

## 授權

| 角色 | 範圍 | 說明 |
| --- | --- | --- |
| superadmin | 全域 | 取代 `platform_admin`。 |
| ai manager | 全域 | Provider 檢視與 Workspace 授權。 |
| workspace admin | Workspace | 管理 Workspace 內所有 Project，含消費端 Key 與治理。 |
| workspace manager | Workspace | Agent、Group、資源、發布與演練；Key 寫入拒絕。 |
| business manager | 全域唯讀 | 統計與設定讀取，密鑰遮蔽。 |
| audit | 指派範圍 | 稽核讀取；匯出另需 `audit.export`。 |

- 刪除 `RolePlatformAdmin`、`RoleProjectAdmin`、`RoleProject`、`RoleOperator`、`RoleAuditor` 與所有換算規則（例如 `workbenchLegacyGrants`、session 的 `legacy_scopes`）。
- 管理端身分來源：LDAP 會話（具名 actor）與 bootstrap 憑證（僅供建立第一位 superadmin 與自動化）。`AdminToken` 設定保留為 bootstrap 用途，命名與說明改為 bootstrap。
- 消費端依[消費端授權](../../../contracts/agent-consumers.md)解析服務或委派主體。
- 節點身分：節點憑證，不變。

## 路由

現行路由依 [OpenAPI](../../../contracts/openapi-v1.json) 與[協定契約](../../../contracts/a2a.md)。下列路徑均相對於公開部署基底，不提供舊路由轉址。

### 管理端

`W` 代表 `/v1/admin/workspaces/{workspace_id}`，`P` 代表 `W/projects/{project_id}`。完整對照見[工作台功能矩陣](../project-workbench/integration.md)。

| 範圍 | 入口與操作 |
| --- | --- |
| 平台 | `/v1/admin/session`、`/v1/admin/role-assignments`、`/v1/admin/providers` 等操作依具名管理者的動作與範圍驗權。 |
| Workspace | `W/projects` 建立專案。回應的正式 ID 供後續管理操作使用。`W/api-keys` 管理譜系與授權。 |
| 申請、交接與複核 | `W/key-requests/{request_id}/issue` 領取正式 Key。`W/api-keys/{lineage}/claim` 只交接負責人。`/v1/admin/key-reviews` 查詢複核，`W/key-reviews/{review_id}/attest` 確認。 |
| Project | `P/agents` 管理分配，`P/publication` 管理發布。`P/availability` 與 `P/publications/{alias}/availability` 分別管理專案與目標。成本警示使用 `P/api-keys/{lineage}/cost-alerts/{currency}`。 |

### 消費端

| 入口 | 驗收重點 |
| --- | --- |
| 已知名片或 `GET /v1/projects/{project}/agents` | 只探索已授權的發布別名。 |
| [A2A 與 MCP](../../../contracts/a2a.md) | 任務與對話依 Workspace、Project、消費端、已驗證主體及發布別名隔離，每次操作重驗動作權限。成果從 Task artifacts 或工具回應取得。 |
| 流程、資源租約與工具授權 | 保留 [HTTP v1](../../../contracts/http-v1.md) 的個別業務操作與權限檢查。 |

### 節點

節點使用 [register、claim 與 attempt 操作](../../../contracts/agent-nodes-v1.md)。心跳只走 [session 訊息](../../../contracts/node-sessions-v1.md)。

## 事件

[消費端事件 v1](../../../contracts/consumer-events-v1.md)的 Workspace Key 生命週期、申請及複核事件省略 `project_id`。專案狀態、預算及 Key 成本警示事件帶 `workspace_id` 和 `project_id`。

## 刪除清單

| 區域 | 刪除 |
| --- | --- |
| 遷移 | `internal/gateway/migrations/`、`gateway.go` 的 `//go:embed migrations` 與 `migrate()`、所有遷移重跑或升級測試 |
| 範圍 | `workbench_scope.go`、`workbench_backfill.go`、`workbench_reconciliation.go`、`cmd/workbench-backfill`、所有 JOIN `gateway_workbench_scope_mappings` 的查詢 |
| 授權 | v1 角色常數、`adminRoles` 換算、`workbenchLegacyGrants`、session `legacy_scopes` |
| 消費端治理 | `legacy_visibility` 路由與欄位、譜系為空的舊規則、`cmd/consumer-key-report`、`cmd/consumer-key-expiry-report`、`legacy_expiry_backfill_days`、`expiry_backfilled` 稽核、環境補登、`Deprecation`／`Warning` 寬限、中繼資料強制日期設定、token v1 格式 |
| 模型 | Project 層級 v1 模型登錄、`legacyProviderModelAllowed`、`requireLegacyProviderModel`、`legacy_model` 成本來源、`modelLegacyWait` |
| Agent 資源 | legacy 模式、`agent_resource_policy_project_legacy.go`、`_migration.go`、`_diff.go`、轉移 API、v1 清單格式、`contracts/fixtures/agent-resources-legacy` |
| 節點 | `runtime` 的舊協定與 session 失敗退回、HTTP `/heartbeat`、`node_readiness` 的 v1 判斷、`TestSession*Legacy*`、`*AfterRollback` |
| 整合 | `integration/baseline/`（legacy-node、upgrade、recovery 中的舊版重播）、`pw10.sh`、`pw10_upgrade_test.go`、`product_tenants_*` 舊基線、`consumer_governance_rollback_test.go`、`consumer-governance-suspended-keys.sql` |
| 文件 | HTTP v1「升級與回復」、各規格的相容與升級段落、`project-workbench/integration.md` 的舊對映、`consumer-governance/implementation.md` 的部署順序與退回、交接文件的部署前待辦、`docs/company-agent-cutover.md`、`docs/migration-agent-interop.md`（若只描述轉移） |

## 保留清單

| 項目 | 位置 | 原因 |
| --- | --- | --- |
| MCP 協定版本協商 | `runtime/mcp_http.go` | 與第三方 MCP 伺服器互通 |
| WebSocket 改用長輪詢 | `runtime/session_manager.go` | 因應網路限制 |
| Key 輪替重疊期 | Key 治理 | 產品功能 |
| webhook secret 輪替雙簽章 | 事件出口 | 產品功能 |
