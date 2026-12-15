# PA01 · AT-01 儲存與管理清冊附表

補充[清冊](inventory.md)的欄位與行為差異。B0 僅盤點，目標依[資料模型](data-model.md)、[介面](interfaces.md)與[管理權限](admin.md)。SQL 位於 `db/migrations/`，Go 預設位於 `internal/gateway/`。

## Flyway 與身分

| 主責 | 現行檔案與限制 | 目標與驗證去向 |
| --- | --- | --- |
| PA11 | `V1__baseline.sql` 的 gateway_keys 帶 project_id，`V10__agent_gateway.sql` 再綁 consumer_id，輪替外鍵含兩者 | 憑證改綁 (workspace_id,lineage_id)，token_hash 全域唯一。gateway_consumers 每譜系每專案一列，跨 Workspace 外鍵拒絕。補 `internal/testdb/agent_gateway_schema_test.go` |
| PA11 | `V11__agent_tasks.sql` 任務外鍵含專案、consumer、譜系與 Key，`V14__push.sql` 訂閱綁 Key 且傳送要求 lineage_id=consumer_id | 分驗憑證譜系與專案授權，推播另驗目的地。補 `internal/testdb/agent_tasks_test.go` 輪替隔離與撤權停送 |
| PA11 | `db/embed.go` 取最高版，目前為 `V18__remote_cost.sql` | 直接改初始結構，空庫以 `scripts/flyway.sh` 跑 migrate、validate，核對 `internal/testdb/testdb.go` 範本 |
| PA12 | `consumer_identity.go` 依 token_hash 查單一專案，直接以 lineage_id 當 consumer ID。現行 `/projects/{project}/consumers/{consumer_id}` 由 `consumer_identity_admin.go` 管理 | 先驗譜系，再以指定專案取獨立 consumer 與 principal。OAuth 分開。無效 Key 回 401，專案未知或無權回 404 project_inaccessible。補 `consumer_lineage_postgres_test.go` |

## 管理寫入

以下路徑相對於 `/v1/admin/workspaces/{workspace}`，P 代表 `/projects/{project}`，管理端使用正式 ID。

| 主責 | 現行路由、handler 與 SQL | 目標差異 | 測試去向 |
| --- | --- | --- | --- |
| PA12 | `projects.go` 的 P/keys 由 workbenchKeyIssue 核發，`key_requests.go` 的 P/key-requests 由 workbenchKeyApprove 覆核 | 改 /api-keys、/key-requests。owner_actor_id、owning_team 對應 owner、owningTeam，至少一個啟用專案。prod 禁自審，覆核後領取一次 | `key_requests_postgres_test.go` |
| PA12 | `key_metadata.go` 依 key_id 更新，P/consumers 分開寫授權 | PATCH /api-keys/{lineage} 省略 grants 則保留，有值整份原子替換。projectId 不重複，enabled/actions/targets 限該專案，撤權清除 createSubproject | `key_metadata_postgres_test.go`、`consumer_identity_test.go` |
| PA12 | `key_rotation.go` 寫 revoke_after、revoked_at，`key_suspend.go` 以 workbenchKeySuspend 切換 suspended_at，`key_leaks.go` 依專案驗 PermissionKeyLeakReport | POST /api-keys/{lineage}/{action}。輪替重疊保留授權，暫停可恢復，撤銷不可逆。外洩通報重驗 Workspace 範圍，稽核只留遮罩與識別 | `key_rotation_postgres_test.go`、`key_suspend_postgres_test.go`、`key_leaks_postgres_test.go` |
| PA13 | `scopes.go` 接受建立者提供 id，V1 的 gateway_projects 主鍵為 (workspace_id,id) | 系統產生不可改的 prj_ 加 UUID。選填 slug 在 Workspace 內唯一，修改後舊值立即失效 | `scopes_postgres_test.go` |
| PA13 | `projects.go` PUT P/status → `project_status.go` setProjectStatus 收 status、reason，archiveProject 逐把撤銷 Key | GET、PUT P/availability 以 enabled 對應 active、suspended。archived 不可恢復，只撤該專案授權，保留共用 Key | `project_status_postgres_test.go`、`integration/project_status_test.go` |
| PA11、PA13 | V10 的 alias 全域 UNIQUE，`publication_store.go` 的 checkPublicationBinding 全域比對 p.alias，含停用列 | 改 (workspace_id,project_id,alias) 唯一。Agent、Group 同專案互斥，跨專案可同名。保留專案內 tool_name 檢查 | `publication_alias_test.go` |
| PA13 | `workbench_publications.go` 的 P/publication/drafts 由 workbenchPublish 審核發布，publishAliases 重設 gateway_publications.enabled | GET、PUT P/publications/{alias}/availability 依專案、種類與實體 ID 另存開關。停 Agent 排除群組選員，停 Group 不改成員，重新發布不覆蓋開關 | `workbench_publications_postgres_test.go` |
| PA21、PA22 | `publication_directory.go` 已限 Workspace、專案與 enabled，`protocol_service.go` 任務查詢另限 consumer、principal | 狀態可見已授權停用項，enabled 與 available 分列。`invocation.go` 重驗新工作，停用回 403 project_suspended 或 target_disabled，已受理工作續行 | `integration/agent-gateway/interop` |

具名 superadmin、workspace admin 依範圍管理。workspace manager 僅可啟停獲授權的發布目標。消費端 Key 無管理權。沿用 `scopes.go` 的角色不足 403、範圍外 404。
PA11–PA13 共用 Workspace 的 availability_revision。管理寫入比對 revision，過期回 409，異動與稽核同交易，重複設定不增版。補雙人競寫與回滾測試。

## 範例與整合交接

| 主責 | 去向 |
| --- | --- |
| PA41 協同 PA12 | `examples/embedded/key-issue.json`、`prod-key-request.json`、`key-rotation.json` 改多專案核發與輪替，對應 `integration/consumer_key_*_test.go`。外洩通報同步 `examples/key-scanner/verify.py` |
| PA41 協同 PA13、PA22 | `examples/embedded/project-status.json` 分開啟停與封存，`examples/customer-assistant/host_test.go`、`integration/workbench_test.go` 覆蓋同名隔離與恢復 |
| PA01、PA42 | 同步 `contracts/agent-consumers.md`、`contracts/http-v1.md`、`contracts/openapi-v1.json` 與 `docs/guides/consumer-integration.md` |
