# Ticket 10 回報（節點與 runtime 單軌）

分支 feature/single-track-t10，已 merge feature/single-track（含 t03）。`go build ./...`、`go vet ./...` 通過。

## 完成項
- Schema（nodes 分區）：`gateway_node_projects(node_id, workspace_id, project_id)`（兩側 FK ON DELETE CASCADE）；移除 `gateway_nodes.project_ids`／`workspace_ids`；`ready_models` 改為 jsonb 陣列 `[{workspace_id,project_id,model_ids}]`；credential 觸發器 ID 前綴 `node-v1-` → `node-`。
- Gateway：`POST /v1/nodes/{id}/heartbeat` 路由刪除（心跳交易 `applyNodeHeartbeat` 只由 session 呼叫，且不再送 `X-Corgi-Agent-Resources*` 標頭）。`Node.Projects []NodeProject`、`ready_models` 陣列、管理端 `projects` 形狀；外部節點恰一筆 project；更新 projects 時修剪 ready_models。`node_readiness.go` 只收 v2 清單（v1 → 400 invalid_request）。排程／領件／通知／expire SQL 改查關聯表。
- runtime：移除 `UseSession`、`runPolling`、`pulseLegacy`、HTTP heartbeat、session 404 退回、能力降級（offerLevel）；一律 session。資源能力只提供 v2（有 RuntimeCapabilities 才提供，不再靠標頭協商）。新增 `runtime.ProjectKey`、`ProjectReadyModels`；MCP／直連模型改以 `(workspace_id, project_id)` 為鍵。
- `cmd/node`：移除 `disable_session`；設定 `projects` 改為陣列且每項含 `workspace_id`。`deploy/nodes/*.example.json` 同步。
- `integration/outbound-sessions`：刪除 `rollback.sh`、`rollback_driver.py`；`lib.sh` 在啟動 Gateway 前以 `scripts/flyway.sh migrate` 建表；`provider.sh` 移除 backfill 建置；osctl 移除 heartbeat 回歸與 disable_session，節點／設定改 `projects`。
- 契約：`openapi-v1.json` 的 `AgentResourceNodeCapabilities` 只留 v2；`agent-nodes-v1.md` 範例與設定改 workspace-qualified；node-sessions 契約已自成一體。
- 新增測試 `nodes_projects_postgres_test.go`（projects 驗證、ready_models 隔離與修剪、HTTP heartbeat 404、external 恰一筆、v1 清單拒絕）。

## 刪除清單
- Gateway 路由 `/heartbeat`；runtime 的 `runPolling`／`pulseLegacy`／`client.heartbeat`／`unsupported` 事件／offerLevel 降級。
- 測試：`TestSessionNotFoundFallsBackToLegacyProtocol`、`TestSessionReopenNotFoundFallsBackAfterRollback`、`TestSessionDisabledUsesLegacyProtocol`、`TestManagerReconcilesLostClaimAndCancelsAfterCleanup`、`TestManagerExpiresWorkerWhileHeartbeatIsBlocked`、`TestManagerNegotiatesAndLoadsResourceManifest`（皆綁舊 HTTP 心跳／標頭協商）；`TestPostgresNodeSessionHeartbeatMatchesLegacy` 改為 `...HeartbeatBodyValidation`。
- `integration/outbound-sessions/rollback.sh`、`rollback_driver.py`。

## 測試
- 通過：`go test ./runtime ./cmd/node ./contracts`；gateway：`TestPostgresNodeProjectsAndReadiness`、`TestPostgresNodeSessionHeartbeatBodyValidation`、`TestPostgresNodeSessionDefaults`、`TestNodeAgentResourceCapabilityReport`（改 v2）、`TestNodeProjectModelReadiness`（節點相關 28 項通過）。
- 失敗（-run 'Node|Pool|Outbound|Session' 共 27 項）：原因都是共用 fixture 仍呼叫舊路由（`/admin/projects/{p}/models|keys`、舊 task API），需 05／06／07 改寫 fixture 後才能驗證節點行為：`EA6NodeDirectFallback`、`EnterpriseNodeRotationInFlight`、`ExternalNodeScope`、`ExternalWorkerPoolAndAgentModels`、`ManagerPoolClaims`、`ManagerPoolShrinkOverSession`、`NodeAdminProjection`、`NodeDirectModelAccounting`、`NodeSession{Close,CrossScopeRejected,EpochIsolation,ExpiredAndGone,Notifications,NotifiesAcrossInstances,OpenAndRejections,RevokedCredentialEndsSession,SilentWebSocketGets4010,TransportReplaced,WorkWakesWebSocketAndResume}`、`OutboundProvider*`（7 項）、`SharedPoolAcrossNodes`。節點池指標測試（02 遺留）同樣待 fixture。
- 未驗證：`integration/outbound-sessions` 腳本（需 docker／隔離資料庫，`lib.sh` 的 Flyway 隔離 schema 參數 `FLYWAY_SCHEMAS`／`FLYWAY_DEFAULT_SCHEMA` 未實跑）；`cmd/worker-mcp` 測試目前失敗（見下）。

## 機械修改（他人範圍，只為讓 SQL／簽名可跑）
- `tasks.go`（06）：expire SQL 改 `gateway_workspaces.status`、Project 以 `(workspace_id,id)` join、`gateway_workspace_agents`→`gateway_project_agents`；`gateway_models` 以空子查詢暫代、`gateway_workbench_provider_allows_legacy` 暫置 `false`（07 須重寫）；刪除 `p.policy->'workspace_ids'` 判斷。
- `resources.go`（06）：同上之 workspace／project join。
- 全部非測試 Go 的 `gateway_workspace_agents` → `gateway_project_agents`（08／09 檔案）。
- `agent_resource_package_capabilities.go`（09）：ready package 仍只有 `project_id`，暫以 project_id 比對節點 projects，09 補 workspace_id 後改為精確比對。
- 呼叫端簽名：`op.nodesForProject(ws, p)`、`n.allows(ws, p)`、`readyForModel(ws, p, …)`、`attemptReadiness(…, workspaceID, …)`（enterprise_diagnostics／scheduling_eligibility／rudy_sandbox_admission）；`runtime.NewMCPChatWorker`／`NewDirectModels` 改以 `ProjectKey`（examples/stem-demo、examples/embedded、gateway 測試已機械更新）。
- `runtime/rudy_sandbox.go`（11）：沙箱 Worker 的 HTTP heartbeat 改為週期性 `register`（register 會更新 `heartbeat_at`）。11 請確認語意。
- 測試共用 helper：`fixture.node()` 改為「授權指定 Workspace 下全部 Project」；新增 `fixture.beat/beatWant`（以長輪詢 session 送心跳）。

## 未解問題（需 PM 決策）
1. **`cmd/worker-mcp` 未完成**：bridge 的 `applyState`／`pulse`／`checkIn` 仍以 HTTP `/heartbeat` 做「同步確認」，節點 `noSessions` 退回計時心跳也仍在；Gateway 刪除路由後這些路徑會 404，`TestLive*` 與其 postgres 測試目前失敗。需要設計「在既有 session 上同步交換一次心跳」（避免另開 session 造成 superseded），建議單獨派工；該設定檔也尚未補 `workspace_id`（`plugins/*` 的 node/manager 範例仍為舊 map 形狀）。
2. `X-Corgi-Agent-Resources*` 回應標頭 Gateway 端已不送；`agent_resources_preview.go`（09）仍讀 `PolicyProtocolHeader`，09 請一併移除。
3. `ready package`（09）缺 workspace_id，見上。
4. `integration/outbound-sessions/provider_driver.py` 仍用舊 API 與 `/heartbeat`、backfill，屬 15 的重寫範圍。
