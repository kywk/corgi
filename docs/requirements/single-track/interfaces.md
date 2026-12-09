# 單軌重建介面設計

本文件凍結單軌重建後的資料模型、Flyway 規範、路由、授權與刪除清單。需求見[規格](spec.md)。Ticket 01 依本文件改寫 `contracts/`；之後的 ticket 只在 ticket 01 合併後的契約上實作。

## 共通規則

- 範圍識別一律是 `(workspace_id, project_id)`。Project ID 在 Workspace 內唯一，全平台以兩者組合定位。
- 跨範圍存取一律回 404，不回 403，避免洩漏其他範圍的存在。
- 錯誤格式、分頁、冪等鍵、`X-Gateway-User-ID` 宿主聲明維持現行 [HTTP v1](../../../contracts/http-v1.md) 的「通用格式與身分」。
- 回應與事件中的範圍欄位一律是 `workspace_id`、`project_id`，不再出現 `legacy_*` 欄位。
- 契約只描述現行行為，不寫「相容」「升級順序」「舊版」章節。

## 資料模型

基線 schema 以下列核心表為範圍骨幹；其餘業務表改以這兩個鍵加外鍵。

| 表 | 主鍵 | 重點欄位 | 取代 |
| --- | --- | --- | --- |
| `gateway_workspaces` | `id` | `name`、`status`（`active`／`archived`）、`created_at` | 舊 `gateway_workbench_workspaces` 與舊 `gateway_workspaces`（舊語意） |
| `gateway_projects` | `(workspace_id, id)` | `name`、`background`、`status`（`active`／`suspended`／`archived`）、`policy`、`policy_version`、`limits`、`rps_limit`、`model_used`、`model_reserved`、`created_at` | 舊 `gateway_projects`、`gateway_workbench_projects` |
| `gateway_keys` | `id` | `workspace_id`、`project_id`、譜系、期限、中繼資料、狀態欄位；`token_format` 欄位刪除 | 舊 `gateway_keys` 的 `role`、`workspace_ids` 刪除 |
| `gateway_project_agents` | `(workspace_id, project_id, agent_id)` | 分配的公司 Agent 版本與專案客製 | 舊 `gateway_workspace_agents` |
| `gateway_tasks` 等任務與帳本表 | 原主鍵 | `workspace_id`、`project_id` 改為指向新 Project 的外鍵；`key_lineage_id` NOT NULL | — |

整併規則：

1. 刪除 `gateway_workbench_scope_mappings`、`gateway_workbench_workspaces`、`gateway_workbench_projects`；`workbench_` 字首只在其語意仍是「工作台功能」時保留（例如派工、演練、Provider），否則改名去除。
2. 刪除 `gateway_agent_resource_policy_project_modes`、`gateway_agent_resource_policy_migration_previews`、`gateway_models`（Project 層級 v1 模型）及只為舊軌存在的欄位：`legacy_visibility_until`、`legacy_resource`、`token_format`、`environment_backfilled` 相關欄位。
3. 刪除 `gateway_schema_migrations`；版本紀錄改為 Flyway 的 `flyway_schema_history`。
4. 不保留任何 `INSERT`／`UPDATE` 資料轉換。基線只允許產品必要的參考資料（例如治理設定預設列）。
5. 各領域 ticket 對自己負責的表做最終定稿，見[分工任務](delegation.md)的「基線 schema 分區」。

## Flyway

| 項目 | 規範 |
| --- | --- |
| 位置 | `db/migrations/`。重建完成時只有 `V1__baseline.sql`。 |
| 設定 | `db/flyway.toml`：`locations = filesystem:db/migrations`、`validateMigrationNaming = true`、`cleanDisabled = true`、`baselineOnMigrate = false`。連線資訊只從環境變數讀取（`FLYWAY_URL`、`FLYWAY_USER`、`FLYWAY_PASSWORD`），不寫入檔案。 |
| 執行 | `scripts/flyway.sh <command>`：有本機 `flyway` CLI 就用，否則用固定版本的 `flyway/flyway` 容器映像。版本固定在腳本與 compose，升級版本視同依賴升級。 |
| Gateway | 移除內嵌遷移與 `migrate()`。啟動時讀 `flyway_schema_history` 最新成功版本，與編譯時嵌入的預期版本（`db/migrations` 最大版本號）比對，不一致則拒絕啟動，錯誤訊息指出目前與預期版本。 |
| 測試 | Go 測試輔助以 `db/migrations` 內容的雜湊命名範本資料庫（`corgi_tpl_<hash>`），以 advisory lock 保證只建一次並由 Flyway 套用；每個測試以 `CREATE DATABASE ... TEMPLATE` 建立獨立資料庫，結束後刪除。`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB` 權限。 |
| Compose | `integration/` 與 `deploy/` 的 compose 新增一次性 `flyway` 服務；Gateway 以 `depends_on: condition: service_completed_successfully` 等待。 |
| 本地重建 | 只在本地以 `FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean` 後再 `migrate`。共用或正式環境永不 `clean`。 |
| 重建期間 | 整合分支合併回 `develop` 前，`V1__baseline.sql` 可修改。合併後凍結：已合併的版本檔不得修改、刪除或重新編號；任何 schema 變更新增下一號 `V<n>__<描述>.sql`。 |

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
- 管理端身分來源：OIDC 會話（具名 actor）與 bootstrap 憑證（僅供建立第一位 superadmin 與自動化）。`AdminToken` 設定保留為 bootstrap 用途，命名與說明改為 bootstrap。
- 消費端身分：Project Key（`purpose: consumer`），身分帶 `workspace_id`、`project_id`、`key_lineage_id`。
- 節點身分：節點憑證，不變。

## 路由

舊路由一律刪除，不保留轉址或別名。下表是新舊對照；ticket 01 以此產出完整 OpenAPI。

### 管理端

| 新路由 | 取代 |
| --- | --- |
| `/v1/admin/session`、`/v1/admin/actors/...`、`/v1/admin/bootstrap-credentials/...` | 不變 |
| `/v1/admin/role-assignments/...`、`/v1/admin/effective-permissions`、`/v1/admin/actors/{actor}/role-assignments/{id}/revocation` | `/v1/admin/workbench/role-assignments...`、`/effective-permissions`；`PUT /v1/admin/actors/{id}/grant-revocations` 併入 |
| `/v1/admin/providers/...`（含 `credentials`、`models`、新增 `models/{model_id}/prices`） | `/v1/admin/workbench/providers/...`；`/v1/admin/projects/{p}/models...` 與 `prices` 刪除 |
| `GET/POST /v1/admin/workspaces`、`GET/PATCH /v1/admin/workspaces/{ws}`、`PUT .../status` | 新增；取代 backfill 與 Rudy preflight 建立 Workspace 的路徑 |
| `/v1/admin/workspaces/{ws}/provider-grants/...`、`/models` | `/v1/admin/workbench/workspaces/{ws}/provider-grants...`、`/models` |
| `GET/POST /v1/admin/workspaces/{ws}/projects`、`GET/PATCH .../projects/{p}`、`PUT .../status`、`PUT .../policy`、`PUT .../cost-budgets/{period}`、`POST .../cost-reconciliations`、`GET/PUT .../release-governance` | `/v1/admin/projects`、`/v1/admin/projects/{p}`、`/status`、`/policy`、`/cost-budgets`、`/cost-reconciliations`、`/release-governance` |
| `.../projects/{p}/keys/...`（核發、輪替、撤銷、暫停、恢復、領取、成本警示、流量） | `/v1/admin/projects/{p}/keys/...` |
| `.../projects/{p}/key-requests/...`、`.../projects/{p}/key-reviews/{id}/attest` | `/v1/admin/projects/{p}/key-requests...`、`/key-reviews/...` |
| `.../projects/{p}/agents/...`（分配、草稿、版本、評估、資源預覽） | `/v1/admin/projects/{p}/workspaces/{w}/agents/...` |
| `.../projects/{p}/publication/...` | `/v1/admin/workbench/workspaces/{ws}/projects/{p}/publication/...` |
| `.../projects/{p}/effective-agent-resources/...` | `/v1/admin/projects/{p}/effective-agent-resources...`；`agent-resource-policy-migration/*` 刪除 |
| `/v1/admin/workspaces/{ws}/rudy/...`、`/v1/admin/rudy/...` | `/v1/admin/workbench/workspaces/{ws}/rudy/...`、`/v1/admin/workbench/rudy/...`；`rudy/workspaces/preflights` 只保留與建立 Workspace 無關的部分，建立改走 Workspace API |
| `/v1/admin/company-agents/...`、`/v1/admin/agent-resources/...`、`/v1/admin/nodes/...`、`/v1/admin/resource-pools/...` | 不變 |
| `/v1/admin/tasks/...`、`/v1/admin/workflow-runs/...`、`/v1/admin/costs`、`/v1/admin/audit/...` | 不變；查詢參數以 `workspace_id`、`project_id` 篩選 |
| `/v1/admin/governance-settings`、`/v1/admin/key-requests`、`/v1/admin/key-reviews`、`/v1/admin/event-subscriptions/...`、`/v1/admin/event-deliveries/...`、`/v1/admin/security/leaked-tokens`、`/v1/admin/actors/{id}/offboard`、`/v1/admin/retention/purge`、`/v1/admin/release-governance` | 不變 |
| — | 刪除：`PUT /v1/admin/projects/{p}/legacy-visibility`、`PUT /v1/admin/projects/{p}/workspaces/{w}`、`PATCH .../keys/{id}` 的環境補登語意、`/v1/admin/projects/{p}/agent-resource-policy-migration/*` |

### 消費端（Project Key）

| 新路由 | 取代 |
| --- | --- |
| `GET /v1/targets` | `GET /v1/agents`、`GET /v1/workbench/targets` |
| `POST /v1/tasks`（body 以已發布目標 `target` 指定 Agent 或 Group）、`GET /v1/tasks/{id}`、`/result`、`/cancel`、`/resume` | `POST /v1/workbench/tasks`、`GET /v1/workbench/tasks/{id}`；舊 `/v1/tasks` 的 `workspace_id`、`agent_id` 送件格式刪除 |
| A2A（`A2APath`、Agent Card） | 不變，範圍改為 Key 所屬 Project |
| `/v1/workflow-runs/...`、`/v1/resources/leases/...`、`/v1/tool-grants/{id}/consume` | 不變，範圍改為 Key 所屬 Project |

### 節點

| 新路由 | 取代 |
| --- | --- |
| `POST /v1/nodes/{id}/sessions`、`DELETE /v1/nodes/{id}/sessions/{sid}` 與 session 內訊息 | 不變 |
| `/v1/nodes/{id}/attempts/...`、`rudy-sandbox/*` | 不變 |
| `POST /v1/nodes/{id}/register`、`POST /v1/nodes/{id}/claim` | 不變：session 流程的前置與領件步驟 |
| — | 刪除 `POST /v1/nodes/{id}/heartbeat`：心跳只走 session 訊息。[節點 session 契約](../../../contracts/node-sessions-v1.md)改為自成一體，不再引用 HTTP 心跳（ticket 10） |

## 事件

- `contracts/consumer-events-v1.md` 的事件主體改帶 `workspace_id`、`project_id`；刪除舊範圍欄位。
- 事件版本號維持 v1：尚未發布，直接修改，不另開 v2。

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
