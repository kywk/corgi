# PA01 · AT-01 呼叫端清冊附表

[inventory.md](inventory.md) 為主表。下表依[介面設計](interfaces.md)與[後臺權限](admin.md)記錄 B0 當時的差異。現行串接見[消費端指南](../../guides/consumer-integration.md)。P 為 `/v1/projects/{正式 ID}`，W 為 `/v1/admin/workspaces/{workspace}`。

## 三語 SDK

檔名相對於各語言的 `sdks/{語言}/`，Java 省略主程式與測試的 `com.whippet.corgi.sdk` 套件路徑。各主責同步改各自 README.md 的執行與管理範例。

| 主責 | 目錄、別名與 A2A 發送端 | admin 路由與資料型別 | 既有測試與增補 |
| --- | --- | --- | --- |
| PA31 Go | client.go、agent.go | admin/client.go、admin/types.go | client_test.go、admin/client_test.go，補併發與取消 |
| PA32 Java | CorgiClient.java、AgentClient.java | admin/ 下 CorgiAdminClient.java、ProjectKey.java、ConsumerGrant.java、KeyRequest.java | CorgiClientExecutionTest.java、StreamingAndErrorTest.java、admin/CorgiAdminClientTest.java，補排程關閉後回呼 |
| PA33 Node.js | src/client.ts、src/agent-client.ts | src/admin/client.ts、src/admin/types.ts | test/ 下 execution.test.mjs、exports.test.cjs、admin.test.mjs，補計時器與監聽清理 |

| 三語共通入口 | 現況 → 目標 | PA02 樣本與三語斷言 |
| --- | --- | --- |
| Corgi 初始化 | Bearer 可用 OAuth → 必須提供 API Key，逐專案並行 POST /v1/handshake，`projects:[ID 或 Slug]`，依 index 讀 projects/errors | 200 仍可能有 project_inaccessible，慢或拒絕不阻塞其他專案。確認共用 Key 無效的 401 才全停 |
| 目錄與別名 | `/v1/agents`、只靠別名組 `/agents/{alias}` → P/agents 及其別名下的名片、HTTP、串流、任務與成果 | 多專案必須明選，同名不互送。保留獨立通用 A2A 的名片與 HTTP URL 直連、OAuth 測試 |
| 狀態 | 空目錄無法判定停用 → GET P/availability 讀 revision、project、targets，分開 enabled、available、reason。僅 invoke 無 discover 時加 ?alias 精查 | Project 為 AVAILABLE 且目標可用才送件。403 project_suspended／target_disabled 分層失效，404 project_inaccessible 僅撤該專案。驗本機零請求、過期、事件與恢復 |
| admin 授權 | 專案 /consumers 的 Key 授權及 /keys 的 project_id、expires_at、owning_team → W/api-keys 的 grants[]、expiresAt、owningTeam、revision | 每列 projectId、enabled、actions、targets，createSubproject 暫為 false。PATCH 省略保留、提供整份替換，拒跨 Workspace。OAuth 登錄分開驗 |
| admin 生命週期 | 專案 /keys/{id} 的 DELETE → POST W/api-keys/{lineage}/revoke，輪替、暫停、恢復同依譜系。正式申請改 W/key-requests | 驗第二人覆核、一次領取。現有 /v1/admin/key-requests 查詢與 /keys/{id}/claim 由 PA12 與 PA01 於 B1 核對申請及領取識別 |

## PA34 前端（ui/admin/src）

| 現行入口 | 差異與權限 | 測試去向 |
| --- | --- | --- |
| projects/projects.tsx、keys/keys.tsx、api.ts、consumer-grants.tsx | ProjectKeys 依專案與 key.issue 等動作載入 → Workspace 清單，專案僅篩選。依 ID、Slug、名稱搜尋，前兩名加剩餘數，可展開全部授權 | single-track.test.tsx、ui/scripts/workbench_pw09.py 改導覽與授權，驗切換清除明文 |
| keys/key-requests-api.ts、keys/key-lifecycle.ts、keys/key-suspension.tsx | 單專案申請與停權 → 顯示全部受影響專案，暫停保留授權，撤銷不可恢復 | keys/ 下 key-requests.test.ts、key-lifecycle.test.ts、key-suspension.test.tsx 改範圍與拒絕案例 |
| projects/project-status.tsx、api.ts | /status 的 status、reason → 啟停 PUT W/projects/{id}/availability，送 enabled、revision。ID 唯讀，Slug 修改前警告。封存唯讀，移除「撤銷所有 Key」提示 | projects/project-setup.test.ts、ui/scripts/smoke.py 補封存不影響共用 Key 的其他專案 |
| workbench/workbench-api.ts、workbench/workbench-publication.tsx、publication/publication-directory.tsx | /publication 發布流程另加專案下 /publications/{alias}/availability。Agent、Group 各自啟停，顯示有效狀態與原因 | publication/publication-contracts.test.ts、ui/scripts/workbench_pw09.py 補專案恢復保留個別開關、409 重讀差異 |
| workbench/workbench-auth.ts、projects/projects.tsx | superadmin、workspace admin 依範圍管理。workspace manager 僅限獲授權目標，其他角色與消費端 Key 無開關寫權 | Chromium、WebKit 驗桌面與窄螢幕、鍵盤、同列高度、越權直達 403、跨範圍 404 |

## PA41 範例與整合

| examples/ 入口（含各 README.md） | 變更與保留案例 |
| --- | --- |
| embedded/main.go、host.go、host_test.go | GATEWAY_PROJECT_KEY 與別名組址改 Workspace Key 加專案，驗 P 下送件與查任務 |
| customer-assistant/cmd/web/main.go、host.go、host_test.go | PROJECT_KEY、SUPPORT_URL、REPORT_URL 改專案網址與憑證設定，保留委派隔離，連動 integration/customer_assistant_host_test.go |
| consumer-rate-limit/host.go、host_test.go | 保留外傳完整網址，改範例與斷言的 /agents 前綴，連動 integration/consumer_rate_limit_test.go 驗 429 |
| stem-demo/site/server.py、deploy/compose.yml、test_demo.py | STEM_A2A_URL 改含專案，更新送件、續行、串流與輪詢斷言 |
| consumer-costs/README.md | 專案 /keys/{id}/cost-alerts 與 integration/consumer_cost_alerts_test.go 同步核對譜系範圍，由 PA12 與 PA01 於 B1 核對成本警示路徑 |

PA41 以 integration/workbench_test.go 與 integration/agent-gateway/interop/README.md 區分 Corgi 專案路由及通用 A2A。PA42 同步正式契約與 docs/guides/consumer-integration.md。
