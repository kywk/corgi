# 單軌重建驗收紀錄

記錄決策、各波整合結果、殘留檢查與完整驗收。區分通過、略過與尚待環境驗證。

## 決策紀錄

| 日期 | 決策 | 來源 |
| --- | --- | --- |
| 2026-12-09 | 開發階段不保留向下相容、舊資料保存或轉移；資料庫可全部清空重建。 | 使用者 |
| 2026-12-09 | 採 Workspace ⊃ Project 為唯一模型，移除 v1 複合範圍與 v1 角色（規格 D1）。 | 使用者 |
| 2026-12-09 | 路由改為乾淨資源路徑，刪除 `/workbench` 字首（D2）。 | 使用者 |
| 2026-12-09 | 實際導入 Flyway，只留 `V1__baseline.sql`；未來 schema 變更全部走 Flyway，寫入 AGENTS.md（D3、D4）。 | 使用者 |
| 2026-12-09 | 消費端治理 01–17 的功能保留並改掛新範圍，只刪過渡機制（D5）。 | 使用者 |
| 2026-12-09 | Key 只有消費端用途；價格掛在 Provider 模型；Project 設定不再跨 Workspace 共用（D6–D8）。 | PM 定案，可由使用者推翻 |

### Ticket 01 待決事項定案（2026-12-09，PM）

| # | 問題 | 定案 | 落實 ticket |
| --- | --- | --- | --- |
| 1 | 預算路徑鍵 | 採 `PUT .../cost-budgets/{currency}`，`period` 放 body。 | 05 |
| 2 | 受管模型 fallback 歸屬 | 掛在 Provider 模型的 `fallback` 欄位。 | 07 |
| 3 | 節點授權 `projects` 與 `ready_models` 形狀 | 採 01 的設計。 | 10 |
| 4 | 依權限粒度撤銷 | 保留為產品功能：`PUT /v1/admin/actors/{actor_id}/grant-revocations`（以動作為單位），與角色指派撤銷並存；補回契約。 | 03 |
| 5 | `AdminToken` 名稱 | 改名為 bootstrap（`GATEWAY_BOOTSTRAP_TOKEN`、`Config.BootstrapToken`），不保留舊名。 | 03 |
| 6 | Rudy preflight 建立 Workspace | preflight 不再建立 Workspace，只接受既有 Workspace；建立一律走 Workspace API。 | 11 |
| 7 | Agent 草稿與評估兩組並存 | 分配草稿（`projects/{p}/agents/{a}/drafts`）與發布草稿（`publication/drafts`）是不同版本化物件，兩者保留；評估只保留 `publication/agents/{a}/evaluation`，刪除 `projects/{p}/agents/{a}/evaluation`。 | 08 |
| 8 | `metadata_complete` 與 409 `metadata_required` | 核發即必填，兩者刪除。 | 05 |
| 9 | workflow 與租約 body 不帶 `workspace_id` | 採用，範圍由 Key 決定。 | 06 |
| 10 | Agent 資源 runtime manifest v1／v2 協商 | 屬舊軌，刪除 v1 與協商，只接受 v2。 | 09、10 |
| 11 | 舊 rbac v1 route-gate 重播 | 採用，由各 ticket 的 Gateway 授權測試取代。 | 03 |
| — | 引用已刪 fixture 的測試與文件 | 由檔案所屬 ticket 處理：`enterprise_identity_test.go`→03、`workbench_scope_postgres_test.go`→04、`workbench_publications_test.go`→08、`workbench_provider_postgres_test.go`→07、`workbench_dispatch_test.go`→06、`ui/admin/src/enterprise/fixtures.tsx`→13、`integration/*`→15、文件→16；`workbench-*.md` 契約改名→16。 | 各 ticket |

## 整合分支失敗清單

02 合併後建立；每波更新。格式：`套件／測試 → 負責 ticket → 狀態`。

| 波次 | 失敗數 | 備註 |
| --- | --- | --- |
| W7（06b 合併後，`6c9718a`） | 0 | 全 repo `go test -count=1 -p 1 ./...`：13 套件全部通過。`/v1/tasks` 支援 `gateway`、`node_direct`、`external` 與 Provider 模型備援；A2、A4、manager-pools 改走 `/v1/targets`、`/v1/tasks`。 |
| W6（13 第二階段、14、15 合併後，`b03aed9`） | 0 | 全 repo `go test -count=1 -p 1 ./...`：13 套件全部通過。15 刪除舊基線／升級重播／退回演練，`integration/run.sh all` 通過；13 管理台 build、30 測試、smoke（390px／鍵盤）通過。調度只接受 `gateway` 路由的缺口另開 06b；A2、A4、manager-pools 暫以 A2A 驗收。瀏覽器、Compose 全流程、故障注入為尚待環境驗證。 |
| W5（03b、10c 合併後，`2a2b7ca`） | 0 | 全 repo `go test -count=1 -p 1 ./...`：13 套件全部通過。10c 修正三項節點 session 回歸；03b 共用範圍過濾套用 Project 層撤銷並新增集合查詢撤銷測例。略過項目為瀏覽器與部署環境案例（尚待環境驗證），`TestOpenAPIV1MatchesRoutes` 仍由 16 恢復。 |
| W4（01–12、10b、W3-fix 合併後，`600288d`＋契約修正 `164ada4`） | 3 | 全 repo `go test -count=1 -p 1 ./...`：`internal/gateway`、`cmd/worker-mcp` 失敗，其餘 11 套件通過（含 `contracts`、`integration`、`runtime`、`examples/*`）。剩 `TestPostgresEA6NodeDirectFallback`、`TestPostgresManagedMCPTool`、`TestLiveGatewayNodeSessions`，歸 10c。W3-fix 回報三個核心套件 272 通過／3 失敗／28 略過（略過為瀏覽器與部署環境案例）。 |
| W3（01–08、10、10b 合併後） | 114 | 3 套件失敗（`internal/gateway`、`cmd/worker-mcp`、`integration`）。主因為共用測試輔助函式仍走舊軌：公司 Agent 缺 Provider／Model（23）、舊 Project 模型路由（29）、直接寫入缺 `key_lineage_id`（16）／`expires_at`（6）、舊路徑。另派修正票 W3-fix（`st-fx`）收斂共用 fixture。 |
| W1（02 合併後） | 174 | 主因：`gateway_projects` 需 `workspace_id`，舊 `POST /v1/admin/projects` 500。完整清單見 02 回報，已依下表歸屬。 |

| 負責 ticket | 失敗測試數 | 範圍 |
| --- | --- | --- |
| 03 | 8 | `enterprise_identity_test.go`、`enterprise_oidc_test.go`、`workbench_authorization_test.go` |
| 04 | 9 | `project_status_postgres_test.go`、`workbench_operations_postgres_test.go`、`workbench_rbac_postgres_test.go`；`gateway_postgres_test.go` 的 `TestPostgresAdminPutCreateOnly`、`TestPostgresProjectBoundary`；`admin_statistics_postgres_test.go` 改由 12 |
| 05 | 34 | `key_*_postgres_test.go`、`consumer_lineage_postgres_test.go`、`rate_limit_postgres_test.go`、`integration/consumer_*_test.go`（事件除外） |
| 06 | 16 | `a2a_postgres_test.go`、`company_tasks_postgres_test.go`、`workbench_dispatch*_test.go`、`workflows_postgres_test.go`、`mcp_postgres_test.go`；`gateway_postgres_test.go` 的排程、領件、共用池 4 項 |
| 07 | 7 | `enterprise_costs_postgres_test.go`、`workbench_provider_postgres_test.go`、`enterprise_fallback_postgres_test.go` |
| 08 | 12 | Agent 生命週期、公司 Agent、發布、評估、演練、release inbox、task agent configuration |
| 09 | 18 | `agent_resource*_test.go`、`node_agent_resources_test.go` |
| 10 | 36 | `nodes_*_postgres_test.go`、`agent_nodes_postgres_test.go`、`workbench_provider_outbound_postgres_test.go`、`cmd/worker-mcp/*_postgres_test.go` |
| 11 | 20 | `rudy_*_postgres_test.go` |
| 12 | 14 | `admin_tasks_test.go`、`enterprise_diagnostics_postgres_test.go`、`events_test.go`、`integration/consumer_events_test.go`、`admin_statistics_postgres_test.go`、`metrics_postgres_test.go` |

02 刪除的遷移測試中混有領域斷言，由各 ticket 在新結構上補回：事件出口（12）、發布生命週期（08）、節點池指標（10）、Key 申請到期與 Key 生命週期 dry-run（05）。

### Ticket 02 遺留事項定案（2026-12-09，PM）

| 項目 | 定案 | 落實 ticket |
| --- | --- | --- |
| `gateway_keys`／`gateway_key_requests.workspace_ids`、成本警示函式讀已刪欄位、治理設定 legacy 欄位的 Go 引用 | 刪除並改用 `(workspace_id, project_id)` | 05 |
| `gateway_version_legacy_submission`、`gateway_legacy_submission_revision`、`gateway_preserve_legacy_agent_lifecycle`、`legacy_write` 原因碼 | 語意是「無草稿直接寫入」：改名為 `direct_write` 系列，名稱不得含 legacy；不再需要者刪除 | 06、08 |
| release 表以 `('', '')` 作公司層哨兵 | 改為可為 NULL 的範圍欄位或獨立公司層表，不用空字串哨兵 | 08 |
| `gateway_model_circuits`／`gateway_model_prices` 無外鍵 | 改掛 Provider 模型（D8） | 07 |
| `gateway_nodes.workspace_ids` | 改為 01 定義的 `projects` 授權形狀 | 10 |
| `gateway_admin_grant_revocations` | 改為 `(actor_id, permission, workspace_id, project_id)`，依 01 待決第 4 項 | 03 |
| `gateway_projects.release_version`、`created_at` | 保留 | 04、08 |
| `integration/baseline/` 全部、腳本直接啟動 Gateway 未先遷移 | 15 刪除 baseline；10 與 15 的腳本先執行 `scripts/flyway.sh migrate` | 10、15 |
| 文件中「Gateway 自動遷移」描述 | 改為 Flyway | 16 |
| 節點授權儲存（t10 提問） | 關聯表 `gateway_node_projects(node_id, workspace_id, project_id)`，雙向 ON DELETE CASCADE；`ready_models` 留在節點狀態 jsonb | 10 |
| 跨範圍呼叫端（t10 提問） | 允許為新簽名做機械修改，不保留相容欄位或 helper；修改清單列於 pm-report | 全部 ticket 適用 |
| 節點設定與契約（t10 提問） | `cmd/node` 設定與範例補 `workspace_id`；節點相關契約由 10 直接修正，`AgentResourceNodeCapabilities` 只留 v2 | 10 |
| Project／Workspace 狀態權限（t04 提問） | Project 暫停、封存：該 Workspace 的 workspace admin 與 superadmin；Workspace 狀態：只有 superadmin | 03 |
| 每個請求的 `op.expire()` 引用已刪結構（t04 回報） | 節點部分 10 修正；`tasks.go`／`resources.go` 的完整重寫屬 06、模型屬 07，期間只做讓 SQL 可執行的機械修改 | 10、06、07 |
| `GovernanceKeyReview` 缺 `workspace_id`（t13 提問） | 回應補 `workspace_id`，契約一併修正 | 05 |
| 事件訂閱只有 `project_id`（t13 提問） | 訂閱與回應補 `workspace_id`，契約一併修正；管理台於 13 第二階段對接 | 12、13 |
| worker-mcp 同步心跳（t10 回報） | 拆為 ticket 10b：同步確認改走既有 session 的 `heartbeat`／`seq` 確認，刪除 HTTP 心跳退回 | 10b |
| `PolicyProtocolHeader`、ready package 缺 `workspace_id`（t10 回報） | 移除標頭讀取並補 `workspace_id` | 09 |
| `provider_driver.py` 舊 API（t10 回報） | 重寫或刪除 | 15 |
| `op.emit` 缺 `workspace_id` 導致治理交易回滾（t05 回報） | 授權 05 依 `consumer-events-v1.md` 對齊 emit 與 outbox 寫入；投遞、重送、訂閱與查詢仍屬 12 | 05、12 |
| 送件稽核查 `gateway_models`、快照查政策模式表（t06 回報） | 06 依最終狀態機械修改：固定 enforced、模型改查 Provider 模型表；09、07 後續清理 | 06、07、09 |
| Agent 快照缺 `provider_id`（t06 回報） | 依 PW-03，公司 Agent 版本與 Project 分配皆必填 `provider_id`＋`model_id`；08 負責 schema、API、契約與填值，06 只讀快照做唯一配對 | 08、06 |
| 公司 Agent 的 `none`／`external` 路由（t08 提問） | 刪除 `none`；`external` 保留，`provider_id` 指向外部 MCP AI Manager Provider（PW-02），`model_id` 為其宣告的模型，皆必填 | 08 |
| OpenAPI 價格路由 POST→PUT、`model.price.write`、Provider 模型 `routes`／`version`／fallback、成本彙總與預算的 Workspace 欄位（t07 回報） | 契約對齊 | 16（併入 OpenAPI 嚴格比對） |
| 直連節點測試的舊式放行請求、節點契約舊直連範例（t07 回報） | 改為 Provider 模型放行 | 15、16 |
| Rudy 測試的舊模型登錄 fixture（t07 回報） | 改用 Provider 模型 | 11 |
| `examples/embedded` 舊 Project 模型路徑、`provider_driver.py` 舊路徑（t07 回報） | 改寫 | 14、15 |
| Key 複核與租約 sweep 殘留 `workspace_ids` 查詢（t07 回報） | 清除 | 05 |
| A2A 可見範圍（t06 提問） | Agent 設定只約束 SendMessage 的建立目標；讀取與操作採所有者範圍，不限建立管道 | 06 |
| 管理台公司 Agent 表單、評估、任務比較的新欄位（t08 回報） | 第二階段對接 | 13 |
| 節點群組測試與 `manager-pools` fixture 的舊外部模型陣列（t08 回報） | 改為固定 Provider／Model 組合 | 15 |
| Host 身分回呼共用切片可能競態（t08 回報） | 回呼結果在 Gateway 端複製後再填值 | 12 |
| Rudy Workspace 預檢與套用（t11 提問） | 修正第 6 項：保留配額預檢與確認收據；apply 呼叫 04 的同一 Workspace 建立邏輯（同授權、稽核、驗證），不直接寫表、不新增 Project 套用 | 11 |
| 政策 `project_overrides`、緊急封鎖 `scope.project_ids` 只帶 Project ID（t09 提問） | 改為 `{workspace_id, project_id}` 完整目標；09 直接修正契約、OpenAPI 與 fixture（含 `ready_packages.workspace_id`） | 09 |
| 緊急停用寫入 `emergency_targets` 缺 `workspace_id`，API 500（t06 回報） | 補雙欄位範圍並驗收 API 寫入 | 09 |
| `workbench-dispatch-v1.md` 冪等命名空間與 Provider／Model 配對、`http-v1.md` 的 `Config.Identity`、同 Project 換使用者 409 敘述（t06 回報） | 契約對齊 | 16 |
| `examples/embedded`、`workflow-pilot`、`consumer-rate-limit` 舊送件；`integration/product_tenants*`、`consumer_rate_limit_test.go` 舊探索路由（t06 回報） | 改寫或刪除 | 14、15 |
| Workspace 層訂閱收不到預算／Key 成本事件（t12 回報） | 07 已完成，授權 12 修改 models 分區的 `gateway_enqueue_cost_alert`，並同步事件契約、OpenAPI 與 `examples/event-receiver` | 12 |
| Rudy 10 個資源整合測試（`TestPostgresRudyChatDraftContexts`、`RudyHistorySandbox`、`RudyApplyResourceEvidence`、`RudyApplyTicketEvidence`、`RudySandbox*`、`RudySandboxManagerTransport`、`RudySandboxTestSite*`）（t11 回報） | 09 合併後由 PM 重跑 | 09 後重跑 |
| Rudy 歷程、交接 `sandbox_source`、Sandbox Provider／Model、模型診斷政策欄位、Workspace 套用動作的 OpenAPI 對齊（t11 回報） | 契約對齊 | 16 |
| 管理台改用 `policy_resolution`、`scope.projects`、完整覆寫目標與 v2 下發診斷（t09 回報） | 第二階段對接 | 13 |
| `examples/rudy-apply`、`rudy-sandbox` 完整路徑；`stem-demo/opencode/host.py` 載入 v2 清單（t09 回報） | 改寫 | 14 |
| `http-v1.md` 企業診斷段落的範圍識別敘述（t12 回報） | 契約對齊：Workspace 可單獨查詢，Project 需同時提供 Workspace | 16 |
| 共用 `scopeFilter` 只處理全域與 Workspace 層撤銷，Project 層撤銷只在 12 的查詢套用（t12 回報） | **授權風險**：在共用入口統一套用 Project 層撤銷並補跨範圍測試 | 03b |
| `integration/outbound-sessions` 退回演練 | `rollback.sh`、`rollback_driver.py` 刪除 | 10 |
| 消費端調度只接受無備援的 `gateway` 路由，`node_direct`／`external` 發布後送件 403（t13、t14、t15 回報） | 實作未跟上已凍結契約：調度與發布預檢共用可用性判定，支援三種路由與備援；A2、A4、manager-pools 改走 `/v1/targets`、`/v1/tasks` | 06b |
| 工作流建立在 `http-v1.md`／OpenAPI 列必填 `workspace_id`，實作依 Project Key 決定範圍並拒絕該欄位；單任務讀取回應為 `{task, dispatch?}`（t14 回報） | 契約對齊 | 16 |
| `docs/guides/rudy-assistant.md` 建立 Workspace 動作列為 `project.write`（t14 回報） | 改為 `workspace.write` | 16 |
| `agent-nodes-v1.md` 開頭仍寫外部公司 Agent 採空模型 ID；`workbench-dispatch-v1.md` 的 `SubmitTask`→`SubmitWorkbenchTask`、`model_not_sent`→`workbench_model_not_sent`（t06b 回報） | 契約對齊：一律 `provider_id`＋`model_id`，外部路由 `model_requests` 為 0、領件用 `worker_model` | 16 |
| `integration/` 外部文件引用已刪除或搬移的案例與路徑：根 README、容量基線與產品租戶指南、E4 部署說明、治理及工作台交接、需求紀錄與追蹤文件（t15 回報） | 同步文件與命令 | 16 |
| GA12、GA13 以 SQL 調整 API 核發 Key 的建立時間，Gateway 無跨元件時間注入入口（t15 回報） | 記為測試限制，不新增產品時間注入 | 16（記錄） |
| 外部 Worker Pool 只宣告模型名稱，同一 Project 兩個外部 Provider 宣告同名模型時無法依 Provider 區分席位（t06b 回報） | 使用者裁決：記為已知限制，於契約與驗收紀錄註明；合併後另開票讓宣告帶 `provider_id` | 16（記錄） |
| 內建直連 runtime 在直連路徑全數確定未送出時不會自動回報 `dispatch_outcome: "not_sent"`，Group 換 Agent 需執行端回報（t06b 回報） | 記為已知限制 | 16（記錄） |

## 殘留檢查

16 執行，命中必須全部在允許清單內：

```sh
rg -n -i 'legacy|backfill|deprecat|scope_mappings|project_admin|platform_admin|/workbench/|legacy_visibility|token_format|x-corgi-planned' \
  --glob '!docs/requirements/single-track/**' --glob '!docs/requirements/consumer-governance/**' .
ls internal/gateway/migrations 2>/dev/null && echo "內建遷移仍存在"
ls db/migrations   # 只應有 V1__baseline.sql
```

| 允許命中 | 原因 |
| --- | --- |
| `runtime/mcp_http.go`、`cmd/worker-mcp/domain_mcp.go`、`stdio.go`、MCP 相關測試的 `legacy` 識別字 | MCP 協定版本協商（規格 D9），指舊版協定修訂，非本產品相容層 |
| `internal/modelmeter/chat.go`、`internal/gateway/key_idle.go` 註解、測試內的 `legacy` 變數或字串 | 中性命名（例如 Chat Completions 舊參數 `max_tokens`、通知「不回補」），非相容行為 |
| `a2a_postgres_test.go`（`/workbench/targets` 回 404）、`single-track.test.tsx`、`enterprise_costs_postgres_test.go`（`legacy_model` 被拒）、`contracts/openapi_test.go`（禁用字首與 `x-corgi-planned` 斷言） | 斷言舊形式不存在的測試 |
| `docs/requirements/{admin-workbench,agent-resource-policy,outbound-sessions}` 的驗收與證據紀錄、`docs/tracking/` | 歷史紀錄，不描述現行行為 |
| `examples/stem-demo/site/vendor/markdown-it.min.js` | 第三方壓縮檔 |

### 檢查結果（16，2026-12-10）

- `internal/gateway/migrations` 不存在；`db/migrations` 只有 `V1__baseline.sql`。
- 上列 `rg` 的命中全部落在允許清單內；活文件（`README.md`、`contracts/`、`deploy/`、`docs/guides/`、`docs/handoff/`、`docs/architecture/`、需求 spec／interfaces）無命中。
- 同步另查舊路徑 `/v1/admin/projects`、`/v1/admin/workbench`、`/v1/agents`：活文件、測試資料（`internal/gateway/testdata`）與範例已無引用。`ui/scripts/*.py` 的 `#projects/.../agents?workspace_id=` 是管理台前端網址片段，非 API 路徑，交驗收 worker 隨 smoke 一併確認。

### 已知限制（契約與驗收皆註明）

- 外部同名模型席位已解決：群組宣告 `model` 時必帶 `provider_id`，領件依 `(provider_id, model)` 配對。 [01 號票](../outbound-sessions/tickets/01-worker-pool-provider-id.md)
- 直連未送出自動回報已解決。A2 使用單一直連 Provider 的連線建立失敗驗證，Group 會在 Gateway 核對收據後換 Agent，固定 Agent 任務以 `failed` 結束。 [02 號票](../outbound-sessions/tickets/02-direct-not-sent-outcome.md)
- GA12、GA13 以 SQL 調整 API 核發 Key 的建立時間（測試限制；產品不提供時間注入）。

## 驗收案例

| 編號 | 案例 | 對應需求 | 結果 |
| --- | --- | --- | --- |
| ST-A1 | 空資料庫 `scripts/flyway.sh migrate`、`validate` 成功；版本不符時 Gateway 拒絕啟動 | ST-10 | 通過（T16：另建空庫遷移至 v1、`validate` 成功後刪除；`TestOpenChecksFlywayVersion` 通過） |
| ST-A2 | 只用 API：建 Workspace → 建 Project → 授權 Provider → 分配與發布 Agent → 發 Key → `/v1/tasks` 送件 → 查成本與稽核 | ST-01、ST-02、ST-04、ST-06 | 通過（T16：`run.sh all` 的 `TestWorkbench` 通過） |
| ST-A3 | 同 Workspace 兩個 Project、跨 Workspace 的 Key 與管理操作皆 404 | ST-02、ST-05 | 通過（T16：`TestPostgresProjectBoundary` 聚焦通過；`internal/gateway` 全過） |
| ST-A4 | OpenAPI `paths` 與註冊路由嚴格一致；舊字首不存在 | ST-03 | 通過（T16：`TestOpenAPIV1MatchesRoutes` 嚴格比對通過） |
| ST-A5 | `/v1/tasks` 與 A2A 任務互相可見；跨 Project 404 | ST-04 | 通過（T16：`run.sh all` 的 `TestA2`＋7 拒絕子案例通過） |
| ST-A6 | 消費端治理整合案例以新範圍通過（事件、雙實例流量、暫停、申請單、外洩） | ST-09 | 通過（T16：`run.sh all` 的 GA5／GA8／GA9／GA10／GA11／GA12／GA13／GA14／GA15／GA16 事件與非瀏覽器部分全過；14 瀏覽器子案例略過，缺管理台目錄與瀏覽器環境變數） |
| ST-A7 | 節點回報 v1 清單被拒；WebSocket 被拒時長輪詢可運作 | ST-07、ST-08 | 通過（T16：`TestPostgresNodeSessionOpenAndRejections`、`TestPostgresNodeSessionTransportReplaced`、`TestPostgresEA6NodeDirectFallback` 聚焦通過） |
| ST-A8 | 管理台建置、單元測試、smoke、390px、鍵盤 | ST-11 | 通過（2026-12-10，`aa8fa8d`，Playwright 1.65.2／Chromium headless shell：建置通過；單元 30／30；`test:e2e` 印出「Gateway UI smoke passed (390px and keyboard included)」；`test:e2e:company-agents` 通過；Key 頁補查：無「中繼資料未指定」、輪替按鈕僅依鎖定停用、中繼資料編輯的環境為唯讀。瀏覽器子案例另有 13 項失敗，不屬本項，見交接文件） |
| ST-A9 | `go test -race -p 1 ./...` 全部通過 | 全部 | 通過（PM 於 `08545da` 重跑 `go test -race -count=1 -p 1 ./...` 13 套件全過；`integration` 整包含 `-race` 另重跑 4 次皆過。T16 測試 worker 曾兩次觀察到 `integration/TestManagerPools` 第二次領件回空池（`manager_pools_test.go:63`），無法重現，列為偶發失敗另行追蹤） |
| ST-A10 | 殘留檢查只剩允許命中 | ST-12 | 通過（T16：重跑驗收指令，98 命中皆屬允許類別，活文件無命中） |

## 批次結果

| 波次 | 合併提交 | 整合檢查 | 備註 |
| --- | --- | --- | --- |
| W0 | 01 | `go vet`／`go test ./contracts/...` 通過；`go build ./...` 通過 | `TestOpenAPIV1MatchesRoutes` 暫跳過至 16 |
| W1 | 02 | `go build`／`go vet` 通過；空庫 `flyway migrate` 成功；領域測試失敗 174（已歸屬） | 13 第一階段並行中 |
| W2 | 03、04、10、13（第一階段） | 各自合併後 `go build`／`go vet` 通過 | 10 拆出 10b |
| W3 | 05、06、07、08、10b | 各自合併後 `go build`／`go vet` 通過；完整測試 114 失敗（W1 為 174），派 W3-fix | Gemini 額度用盡，改由 Codex 接手 |
| W4 | 09、11、12 | 各自合併後 `go build`／`go vet` 通過；Rudy 9 項資源測試因測試節點仍送 v1 能力宣告而失敗，併入 W3-fix | 使用者指示：進行中的 sub-agent 完成後暫停派工 |
| T16 完整驗收 | `382caa1`（文件與契約對齊；本輪未改程式） | `go test -race -count=1 -p 1 ./...`：14 個含測試套件中 13 通過，唯一失敗 `integration/TestManagerPools`（兩次重現）；`integration/run.sh all`：14 通過、1 失敗（同案）、14 瀏覽器子案例略過；管理台建置通過、單元 30／30 通過，smoke 瀏覽器尚待環境驗證 | ST-A9 未通過（失敗交 PM 判定）；ST-A8 瀏覽器部分尚待環境驗證；其餘依上表 |
| T16 PM 重跑 | `08545da` | `go test -race -count=1 -p 1 ./...` 13 套件全部通過；`TestManagerPools` 單獨、整包、含／不含 `-race` 共 6 次皆通過 | ST-A9 改判通過；偶發失敗另行追蹤 |
