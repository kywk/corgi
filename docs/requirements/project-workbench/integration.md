# 現行功能對接矩陣

> **2026-12-09 起由[單軌重建](../single-track/spec.md)取代相容與轉移相關內容：**不保留舊範圍、舊角色、相容期或資料轉移，資料庫以 Flyway 重建。本文件與其衝突處以單軌重建為準，由 ticket 16 清理。

PW01 以 `07b09a9` 盤點。下表的「新增」與「轉接」描述相對於該基線的工程範圍。整合後的實際路由以 [HTTP v1](../../../contracts/http-v1.md)、[模型來源](../../../contracts/workbench-providers-v1.md)、[目標調度](../../../contracts/workbench-dispatch-v1.md)、[資源與發布](../../../contracts/project-workbench-publication.md)及[隔離演練](../../../contracts/workbench-rehearsal-v1.md)為準。[各波驗收結果](../../tracking/implementation.md#工作台整合驗收)

現行路徑以 [OpenAPI](../../../contracts/openapi-v1.json) 與 [HTTP v1](../../../contracts/http-v1.md) 核對。下表中管理端路徑省略 `/v1/admin`，花括號代表既有路徑參數。新增能力須在契約先提交資料形狀、權限、錯誤與正反例，再由 React 與 Go 實作共用。驗收編號對應[產品規格](SPEC.md)。

| 工作台能力 | 現行讀寫與程式入口 | 新版接線、缺口與驗收 |
| --- | --- | --- |
| 登入與會話 | `/session`、`/session/oidc`、`/session/oidc/callback`、`/actors/{actor_id}/sessions`、`/actors/{actor_id}/grant-revocations`；[OIDC](../../../internal/gateway/oidc.go) | 沿用伺服器會話、穩定 subject 與撤銷；新增 LDAP 群組映射、六角色指派 CRUD、有效權限查詢與解釋。確認 LDAP 接入方式後再定帳密表單或 IdP 轉址。PW-08/09 |
| 範圍、政策、Key | `/projects`、`/projects/{project_id}/workspaces`、同 Project 下的 `policy`、`keys`、`keys/{key_id}/rotate`；[政策](../../../ui/admin/src/projects.tsx)、[憑證](../../../ui/admin/src/keys.tsx) | 現行 Workspace 以 Project 為父範圍。新增 top-level Workspace 與 Project 歸屬，授權 scope、Key 所屬、版本與工作查詢一併轉換。沿用一次性顯示、輪替重疊與撤銷。PW-01/06/08 |
| Provider 與模型 | `/projects/{project_id}/models`、`models/{model_id}`、`models/{model_id}/prices`；[模型管理](../../../ui/admin/src/models.tsx) | 新增全域 Provider／模型 ID、連線憑證參照、模型同步狀態、全域啟停、Workspace grant 與實際調度時的授權判定。OpenAI 相容 API 需處理認證失敗、模型清單分頁與消失項目；祕密只由後端使用。PW-02/03 |
| 外部 AI Manager | 現行節點以 register／heartbeat／claim 與 attempt API 執行；MCP 工具與 A2A 各自有契約。[節點](../../../contracts/agent-nodes-v1.md) · [MCP](../../../contracts/mcp.md) · [A2A](../../../contracts/a2a.md) | 新增可識別 Manager 的能力宣告、模型清單 revision、重新連線更新、失聯後的可用性與執行轉接；節點報到、工具 MCP 與 Provider 宣告需各自驗證。PW-02/05 |
| Agent、Group、送件 | `/company-agents`、`/projects/{project_id}/workspaces/{workspace_id}/agents`；消費端 `GET /v1/agents`、`POST /v1/tasks`、task result／cancel／resume | 新增 Group 與明確型別的發布目標、成員順序、單一 Agent 綁定、分流狀態與 failover attempts。舊 agent_id 直呼透過範圍對映保留；工具權限、已驗證原使用者與 idempotency key 隨原請求傳遞。PW-01/03/05 |
| Harness、Skill 與治理 | `/agent-resources`、Project 範圍的 agent-resources、versions、draft attachments、upgrades、effective-agent-resources、資源 policy 與 emergency-disable；[資源契約](../../../contracts/agent-resources-v1.md) · [政策](../../../contracts/agent-resource-policy.md) | 沿用不可變版本、套件多附件、引用影響及緊急封鎖。擴充 Group／Agent 私有歸屬、共用引用、路徑相關解析；以實際 attempt 載入結果核對畫面。PW-04/07 |
| 發布與版本試跑 | `/release-inbox`、公司與分配 drafts／preflight／approve／reject／publish、revisions／restore、隔離 scope 的 evaluation/suite、quotes、runs；[發布](../../../internal/gateway/release_publish.go) · [試跑](../../../internal/gateway/evaluation_worker.go) | 新增 Project 對外目標清冊的版本；既有公司版本與分配版本沿用雙人覆核、預檢與樂觀鎖。測試結果從正式試跑查詢；本機固定回覆只供設計評估。PW-03/07 |
| 工作、演練、工作流程 | `/tasks`、`/tasks/{id}/diagnostics`、`/tasks/{id}/agent-configuration`、`/workflow-runs`、明細及 approval；[診斷 UI](../../../ui/admin/src/enterprise/diagnostics.tsx) · [工作流程](../../../internal/gateway/workflow_views.go) | 沿用分頁、狀態／原因與兩步流程。增加 group 目標、每次選路結果、有效 Provider／模型與覆寫來源、隔離演練標記。每次重試留存當次快照。PW-04/05 |
| 節點與容量 | `/nodes`、`/nodes/{node_id}/credentials`、`/resource-pools/{pool_id}`、節點 heartbeat 及資源租約；[節點管理](../../../ui/admin/src/nodes.tsx) | 以投影呈現專案可用節點、就緒狀態與容量，實體資源池及全域憑證操作仍依平台權限檢查；模型可選與節點可服務分別顯示。PW-02/05/08 |
| 成本統計與對帳 | `/statistics`、`/costs`、Project cost-budgets、cost-reconciliations、模型價格版本、attempt 的 reserve／start／settle；[帳本](../../../internal/gateway/costs.go) | 依新 scope 與 Provider／Agent／Group 維度加投影。以帳本與收據統計，不按現行牌價重算歷史；跨頁核對分幣別、預留、已結算與未知狀態。PW-05/06 |
| 稽核查詢與匯出 | `/audit/events`、`/audit/exports`、checkpoint 與 ack；[稽核路由](../../../internal/gateway/enterprise_diagnostics_routes.go) | 新增 Provider 授權、群組調整、演練及角色指派事件。保留伺服端範圍裁切、稽核讀取與匯出的權限差異；匯出檔應與核准快照相符。PW-08/09 |
| 外框、品牌、導覽 | [管理台路由](../../../ui/admin/src/routes.ts)、[既有 UI 元件](../../../ui/packages/design-system)、[選定原型](../../design/agent-platform/project.html) | 實作於 ui/admin 與共用元件；登入插畫、獨立小尺寸圖示、選單與目前位置沿用 DESIGN。每頁處理載入、空資料、錯誤與過期授權，正式資料來自 API。PW-10 |

## 切換驗收資料集

建立兩個舊 Project，各有同名 Workspace；各放入工作、Key、公司 Agent 分配、資源版本、費率與稽核，再加入尚在執行且有模型預留的工作。使用舊複合識別建立唯一映射，無法判定歸屬的資料列入待處理清單。逐 Project 記錄前後資源數、可探索目標、可操作範圍、未結清預留與分幣別金額；驗證同名 Workspace 不會合併或擴權。

先以測試環境重播回填並證明可重跑；透過舊入口與新入口比對讀取及下游送件，同冪等鍵只產生一筆工作。對既有 Bloodhound、Charlotte、LADDI、A2A 及嵌入式宿主，各留一份回歸與回復演練紀錄。切回舊入口時須可查到切換期間新增的工作與收據，並保存版本及稽核鏈。任何授權擴大、未能對映的生產 Key、對帳差額或重複扣款均應暫停該範圍切換。[既有租戶需求](../product-tenants/spec.md)

## PW01 範圍與宿主相容交接

基線 `07b09a9`，供 PM 合入 `project-workbench/integration.md`。現行 v1 以 Project 為 Workspace 的父層。新版以 Workspace 代表團隊，Project 分別作為下游認證及發布邊界。相容期建議由 Gateway 以原 `(project_id, workspace_id)` 解析明確的新 `(workspace_id, project_id)` 對照，以同一筆工作及帳本提供兩種範圍檢視。所有試跑使用本機合成資料。 [產品](../../../ui/admin/PRODUCT.md) · [規格 PW-01、PW-03、PW-05、PW-06、PW-08、PW-09](../../../docs/requirements/project-workbench/SPEC.md) · [實作及切換計畫](../../../docs/requirements/project-workbench/plan.md) · [分工](../../../docs/requirements/project-workbench/tasks.md)

### 範圍證據矩陣

| 資料／操作 | 現行契約、儲存與驗證點 | 新版接線與驗收 |
| --- | --- | --- |
| Workspace、Project、政策 | `gateway_workspaces` 主鍵是 `(project_id, id)`。現行管理 scope 需先提供 Project 才可指定 Workspace。`PUT /v1/admin/projects/{project_id}/policy` 校驗 `expected_version`，落後回 `409 version_conflict`。 [HTTP v1](../../../contracts/http-v1.md#作用域與管理路由) · [001.sql](../../../internal/gateway/migrations/001.sql) · [projects.go](../../../internal/gateway/projects.go) · [admin_authorization.go](../../../internal/gateway/admin_authorization.go) | **新增**頂層 Workspace、Project 歸屬與具來源的對照。每筆記錄舊組合、目標雙 ID、宿主／團隊、確認人及狀態。用完整舊組合回填；同名、未認領、多個候選和碰撞各留可追溯紀錄。確認前由原入口服務。 |
| Key 與使用者 | `gateway_keys` 帶原 `id`、`project_id`、`role`、`workspace_ids`、雜湊、期限與撤銷。消費 Key 隸屬一個舊 Project，允許一或多個既有 Workspace；`project_admin` 是原 Project 管理 scope。Bearer 決定 Project，消費端每次傳可信的 `X-Gateway-User-ID`。發行與輪替一次回傳明文，撤銷／過期使用回 `401 unauthenticated`。 [HTTP v1](../../../contracts/http-v1.md#機器憑證期限與輪替) · [auth.go](../../../internal/gateway/auth.go) · [projects.go](../../../internal/gateway/projects.go) · [001.sql](../../../internal/gateway/migrations/001.sql) | **沿用**既有 v1 驗證、輪替重疊及撤銷。**轉接**每把舊 Key 的 allowlist，保留憑證 ID 與稽核來源。已確認跨多個新 Project 的 Key，建議按新 Project 核發獨立 Key；新 Key 的目標集合限於已確認的原範圍。部分無對照的 Key 先整把留 v1，撤銷或過期的 Key 沿用失效狀態。管理角色另由 PW03 審核有效動作與範圍。 |
| Agent 分配與發布 | `gateway_workspace_agents` 以 `(project_id, workspace_id, agent_id)` 識別，分配有獨立 revision、委派欄位及有效資源，解析時連到當前公司 Agent revision。`GET /v1/agents?workspace_id=…` 只列當前合法分配的 `id`、`name`。 [HTTP v1](../../../contracts/http-v1.md#公司-agent-目錄與-workspace-分配) · [007.sql](../../../internal/gateway/migrations/007.sql) · [010.sql](../../../internal/gateway/migrations/010.sql) · [workspace_agents.go](../../../internal/gateway/workspace_agents.go) | **轉接**以同一公司 `agent_id` 及來源複合鍵建立直呼目標，逐筆核對目錄／分配 revision、委派及有效資源。**新增**新版 Project 固定公司版本的分配及發布清冊，區分 Agent 與 Group。停用、撤銷或未發布的目標排除在各自探索結果之外，保留歷史版本。 |
| HTTP v1 送件、查詢與重送 | `POST /v1/tasks` 只收 `workspace_id`、`agent_id`、`input`、`idempotency_key`；同 Project 以原使用者、Workspace、Agent 及內容比對冪等，同鍵異內容回 `409 idempotency_conflict`。重送先檢查現行送件授權。`GET /v1/tasks/{id}` 依 Project、原使用者及 Workspace 驗權。其他範圍或未獲配回 `404 not_found`，角色或政策拒絕回 `403`，附加送件欄位回 `400 invalid_request`。 [HTTP v1](../../../contracts/http-v1.md#消費端) · [OpenAPI](../../../contracts/openapi-v1.json) · [tasks.go](../../../internal/gateway/tasks.go) · [001.sql](../../../internal/gateway/migrations/001.sql) | **沿用**舊入口及舊回應的 Project／Workspace／任務識別。**轉接**同一業務直呼的舊／新重送到同一冪等紀錄，同步保存原使用者與正規化後的輸入。新版 Project Key 分別驗證探索、送件及結果。舊 `qa` 查詢以所持 Key 的 Project 為準，跨租戶拒絕案例應帶確實屬於另一 Project 的 task ID 或未分配 Agent。 |
| 在途任務、租約與宿主結果 | 送件寫入 `task_id`、原身分／Key、舊 scope、政策版本及 Agent 快照。`gateway_attempts` 保存 `attempt_id`、`node_id`、`lease_version`、期限與完成重送收據。排隊／補件／執行工作在撤權檢查點可停止；撤銷原 Key 會影響綁該 Key 的工作。執行中取消先進 `cancelling`，確認回收才釋席，過時完成回 `409 stale_lease`。 [HTTP v1](../../../contracts/http-v1.md#消費端) · [tasks.go](../../../internal/gateway/tasks.go#L423) · [nodes.go](../../../internal/gateway/nodes.go#L945) · [Worker MCP](../../../contracts/worker-mcp-v1.md) | **沿用**原 task、attempt、使用者、初始 Key 和租約；在途對帳也維持 `result_ref`、工具 grant、續行鍵和原宿主關聯。舊任務若無 Agent 快照，歷史顯示保留空值。既有工作依原快照及當下撤權規則完成或取消。核對原入口可重讀試行期間的工作、結果與版本。 |
| 模型收據、預留與任務費 | `gateway_model_calls` 以 `(attempt_id, request_id)` 識別。`gateway_model_ledger` 另帶 `route_attempt`、`route_key`、原價目、幣別、帳期及狀態。取消時未放行的 `reserved` 轉 `released/not_sent`，已有放行的 `started` 轉 `pending/unknown`。成功任務費以 `task_id` 為唯一鍵。成本讀取依 task scope。 [HTTP v1 成本與對帳](../../../contracts/http-v1.md#模型成本預算與對帳) · [008.sql](../../../internal/gateway/migrations/008.sql) · [012.sql](../../../internal/gateway/migrations/012.sql) · [model_ledger.go](../../../internal/gateway/model_ledger.go) · [costs.go](../../../internal/gateway/costs.go) | **轉接**從 task／attempt 歸屬勾稽原收據，保留原價目、原帳期、未結清預留及未知值。逐新 Project 按幣別核對成功費最小單位、模型估算與預留 micros 及待對帳筆數；原 Project 模型請求額度、席位和預算的分配需另確認。用同一收據重播結算，驗證資料與金額只列一次。 |
| 稽核與匯出 | `gateway_audit` 保存 `id`、企業事件 `event_id`、原 scope、actor、憑證、事件時點及 task／attempt／request 關聯。查詢經伺服端裁切；企業稽核匯出有獨立權限與 checkpoint，讀取與 ack 重查權限。 [HTTP v1](../../../contracts/http-v1.md#稽核匯出與清理) · [011.sql](../../../internal/gateway/migrations/011.sql) · [enterprise_diagnostics_routes.go](../../../internal/gateway/enterprise_diagnostics_routes.go) · [enterprise_diagnostics_exports.go](../../../internal/gateway/enterprise_diagnostics_exports.go) | **沿用**事件及 checkpoint 的識別與事件原貌。**轉接**有明確舊複合範圍的事件到新範圍授權，查詢可追到原 ID、關聯、理由與版本。只有舊 Project scope 或屬全域的事件維持原授權，按原範圍調閱。回歸範圍裁切、`audit.export`、游標與 ack。 |

### 逐宿主 handoff

每個宿主回填舊 Project／Workspace、新 Workspace／Project、原 Key ID、直呼 Agent ID／分配版、選用的 Group、責任人及回切方式。實測紀錄使用可互相勾稽的工作、回呼與收據代號。 [消費端交接](../../../docs/handoff/project-workbench-consumers.md)

| 宿主或接入方式 | 本次核對 | 隔離回歸與回切證據 |
| --- | --- | --- |
| Bloodhound | 合成 `pt-bloodhound / qa / pt-field-impact`。本機 Bloodhound `8cefc1a` 的 `bloodhound_report/gateway.py`、`job_store.py`、`background.py` 保存原送件，讀取時核對 Project／Workspace／使用者／Agent，輸出另綁報告、路徑與證據摘要。 [PT 指南](../../../docs/guides/product-tenant-acceptance.md) | 重播欄位影響判讀、遺失 `202`／重啟、證據撤權與晚到結果。回切至既有入口及前一分配，重讀原報告；核對確定性分析可用與其他產品隔離。CI 派工由站點與身分主責簽認。 |
| Charlotte | 合成 `pt-charlotte / qa / pt-case-hypothesis`。本機 Charlotte `7bd9746` 的 `charlotte/gateway.py`、`background.py`、`store.py` 保存案件、修訂、候選及補查輪次。結果參照綁原 Project／Workspace、使用者、Agent、task、attempt、租約版本與業務輸入。 [PT 指南](../../../docs/guides/product-tenant-acceptance.md) | 重播遺失 `202`、同輪重啟、絕對截止時間、撤權及候選切換後的晚到結果。停用試點後重查原候選、任務和參照，並驗證確定性時間線仍可用。 |
| LADDI | 合成 `pt-laddi / qa / pt-widget-draft`。Corgi 的租戶規格與 fixture 記錄限域 Key、草稿生成、共讀／私有資料、實際 Worker Skill 和原使用者。宿主原始碼待站點覆核。 [租戶規格](../../../docs/requirements/product-tenants/spec.md) · [三租戶 fixture](../../../integration/testdata/product-tenants.json) | 驗證 widget 草稿修訂、同鍵重送、原擁有者與私有資料讀取，晚到草稿依現行授權及修訂處理。回切該產品入口與前一分配，重讀原草稿，對照另外兩租戶。 |
| Whippet | 本機 Whippet `d19d118` 的 `docs/guides/agent-gateway-integration.md` 及 `gateway_dispatch.go`、`gateway_routing.go`、`gateway_callbacks.go`、`gateway_external.go` 已核對。宿主比對 UUID Workspace、原 Project、原使用者、Agent、能力與租約，另關聯 Run、候選稿、核准與報告。 [Whippet 交接](../../../docs/handoff/whippet-corgi.md) | 分別驗受管撰稿、外部撰稿／領件與瀏覽器驗證。以隔離 `gateway-whippet-smoke.py` 核對 callbacks、單一 Run、取消、報告及模型收據；依宿主指南以 `draining` 排空工作與瀏覽器租約，再回 `legacy`，重讀試行報告和費用。 |
| Recruitment | 交接指定 `assistant/dispatch/corgi.mjs` 與 Spring `recruitment/gateway`，Flashlight／Elite 各用自身 Workspace、Project Key 及業務 Agent。BFF 傳可信使用者，保留遮罩、依 attempt 冪等回呼與原擁有者讀取。宿主原始碼待站點覆核。 [Recruitment 交接](../../../docs/handoff/recruitment-corgi.md) | 分別以 `corgi-assistant-smoke.mjs`、受影響的 `gw4-applicant-smoke.py` 驗跨 Workspace 及擁有者拒絕、晚到或重複回呼、換模型後原封包相容。各自回復入口與分配，重讀試行 task 及業務結果。 |
| A2A | `Config.A2A` 固定 Project／Workspace／直呼 Agent。Agent Card 與 `/a2a`、`/a2a/` 依原使用者驗權，保留 `messageId`、`contextId`、task ID 與 artifact `resultRef`。越界 RPC 回 `-32001`，憑證失效 HTTP `401`。 [A2A 契約](../../../contracts/a2a.md) · [a2a_tasks.go](../../../internal/gateway/a2a_tasks.go) | `TestA2AInvalidParams` 已通過。隔離環境以 `TestPostgresA2A` 及實際客戶端驗 Agent Card、兩條 RPC 送件、查詢／續行／取消、回應遺失重送。回切原綁定後重讀試行期間的 task 和 artifact。 |
| Go 內嵌宿主 | `gateway.Open`、`Config.Identity` 的已驗證 `ProjectID`、`WorkspaceIDs`、`UserID` 沿用。指定 Bearer 時採 Bearer；`OpenWithAdmin` 可另提供具名管理身分。節點持獨立 token。範例以原使用者轉送工作並核對工具 grant。 [HTTP v1](../../../contracts/http-v1.md#通用格式與身分) · [嵌入範例](../../../examples/embedded/README.md) · [auth.go](../../../internal/gateway/auth.go) | `TestNotesMCPStateless` 已通過。隔離環境補跑 `TestPostgresEnterpriseEmbeddedScope`、`TestPostgresEnterpriseLegacyUpgrade` 與嵌入範例。舊 `IdentityProvider` 回切後重讀原 task、驗證 scope 與結果，以及兩種憑證優先序。 |
| HTTP 節點與外部 Worker MCP | `register`／`heartbeat`／`claim`、工具授權與 `finish` 仍使用部署授權及原 attempt。定向領件查無或越界回 `204`，MCP 轉接為 `empty`。轉接器持有原派工範圍、結果及領件紀錄。 [節點契約](../../../contracts/agent-nodes-v1.md) · [Worker MCP](../../../contracts/worker-mcp-v1.md) · [A2／A4 runner](../../../integration/README.md) | `TestStdioOneAttemptAndLostResponses` 已通過。隔離重跑 A2／A4，驗舊節點領件、宿主回呼範圍、取消回收、重啟後的 attempt／收據及模型出口。回切先保留在途租約與轉接器紀錄，再重讀結果。 |

三租戶的 `TestPTFixture` 本次已通過。實作追蹤另記錄 PM 在 `093e160` 隔離環境跑過 A2、A4、PT 及三個 Python client，這是既有基線。各宿主的新版回歸與回切證據待 PW10 和站點簽認。 [既有 PT 驗收紀錄](../../../docs/tracking/implementation.md#三個產品租戶接入)

### 待決事項與責任

| 主責 | 待決與放行證據 |
| --- | --- |
| PW02 資料工程與各資料負責人 | 簽認每筆舊組合、新 ID、衝突或未認領理由及相容期限。確認同一舊 Project 拆分後每個 Project／Workspace 的有效授權、政策、併行席位與未決預算。交付隔離 PostgreSQL 回填兩次、前後計數、原 ID 查詢及帳期／幣別勾稽。 |
| PW02 與各宿主憑證保管人 | 確認多 Workspace 舊 Key 的逐新 Project 發行清單、未知範圍暫留 v1 的處置、重疊及撤權時點。依 `task.key_id` 核對排隊、執行中與補件中的工作，再排空或依現行語意取消。只在對照與驗收記錄留 Key ID。 |
| PW03 身分工程與目錄維運 | 建議沿用伺服端 OIDC 轉址，先確認企業 IdP 能用 LDAP 群組 claim 提供穩定群組及 `(issuer, subject)` 身分。現行 session 存登入時核准的群組，每次請求重算合併及資料庫撤權。IdP 群組移除如何傳到已發行的 session、最長撤權時間及最後一位 superadmin 保護待實測。若 IdP 無法滿足，另定直接 LDAP 驗證、同步與維運。 [OIDC](../../../internal/gateway/oidc.go) · [Session 撤銷](../../../internal/gateway/auth.go) |
| PW06 調度工程與 PW07 發布工程 | PW06 負責消費端目標 DTO／路由與兩入口冪等；PW07 負責分配固定版、發布清冊及衝突。PM 待凍結 Agent／Group 形狀、錯誤碼及跨入口可辨認的同請求規則。Group 有自己的意圖與重送；同一舊 Project 拆分後若冪等鍵碰撞，由單一寫入路徑判定。未確認舊入口具備讀回與回切能力的新版目標，延後加入試行。 |
| PW08 帳務及稽核工程 | 凍結成本和稽核投影、Project 層級或歸屬不明事件的讀權、切換中的匯出游標及 ack 相容性。驗證取消未送達、逾時結果未知、結算重送、已知狀態衝突及歷史缺價。以受管帳本、成功費及外部紀錄逐幣別與帳期勾稽。 |
| PW10 QA／SRE 與站點主責 | 每個試行 Project 先指定單一寫入方。逐宿主保存版本、舊新讀取、重送、撤權與回切紀錄。回切核對試行期間新增工作、收據及稽核都能沿原授權追查，再恢復舊入口送件。出現越權、Key 無法對照、重複結算、資料或版本遺失、無法說明的差額時暫停該範圍切換。 |

### 本次驗證結果

2026-12-03，macOS arm64／Python 3.9.6／Go 1.27.4。下列 fixture 驗證一次通過，3 個測試，內含兩次記憶體回填。6 把舊 Key 產出 4 把規劃中的新版 Key。同一舊 Project 同鍵同內容重送會指向原 task；另一舊 Project 使用相同的 `qa`、使用者及請求鍵仍為自己的工作。`unclaimed` 的 1 把 Key 及 1 件任務保留在舊入口。 [Fixture 資料](../../../contracts/fixtures/project-workbench/scope/scope.json) · [重播說明](../../../contracts/fixtures/project-workbench/scope/README.md)

| 新 Project | 分配／可探索 | 工作／attempt | 模型收據 | 帳務勾稽 | 可投影稽核 |
| --- | --- | --- | --- | --- | --- |
| `team-alpha / alpha-qa` | 1／1 | 1／1，執行中 | 3 | TWD 預留 50,000 micros，含未放行 8,000、結果未知 42,000 | 2 |
| `team-alpha / alpha-review` | 1／1 | 1／1，歷史快照為空 | 1 | 歷史未定價與幣別皆為未知 | 0 |
| `team-beta / beta-qa` | 2／1 | 1／1，已成功 | 1 | EUR 模型估算 725 micros，另有 7 minor 成功任務費 | 1 |

```sh
python3 -B contracts/fixtures/project-workbench/scope/verify.py -v
go test ./contracts ./integration ./internal/gateway ./examples/embedded ./cmd/worker-mcp \
  -run '^(TestOpenAPIV1MatchesRoutes|TestPTFixture|TestA2AInvalidParams|TestNotesMCPStateless|TestStdioOneAttemptAndLostResponses)$' -count=1 -v
```

Go 清單中的 5 個既有測試皆通過，執行時停用模組下載並清除 Gateway 資料庫連線環境變數。本工作階段無法存取本機 Docker socket。隔離 PostgreSQL 遷移、實際 API 雙讀與單一寫入、各宿主 smoke、站點切換與回切列為待驗。 [PostgreSQL 驗收方式](../../../docs/requirements/project-workbench/plan.md#驗收環境與交付證據) · [跨元件 runner](../../../integration/README.md)

## PW01 API 調度契約核實

基線為 `pw01/api` 的 `07b09a9`。現行 v1 可沿用舊宿主的 Agent 直呼、工作冪等、受管模型收據、費用對帳及公司／分配草稿衝突。新版全域 Provider 探索與授權、Project 發布目標及 Group 成員調度需要新增契約與儲存。對接狀態採 PW01 的沿用、轉接及新增。[規格](../../../docs/requirements/project-workbench/SPEC.md) · [計畫](../../../docs/requirements/project-workbench/plan.md) · [分工](../../../docs/requirements/project-workbench/tasks.md) · [PM 對接矩陣](../../../docs/requirements/project-workbench/integration.md)

### 證據矩陣

表內既有測試為程式核對所見的斷言，實際執行結果列於文末。

| 項目／處置 | 現行契約 | Gateway handler 與授權 | 儲存與交易 | 既有測試與新版缺口 |
| --- | --- | --- | --- | --- |
| **Project／Workspace 與 Key**（PW-01、08）<br>沿用 v1 Key 及原使用者，轉接新版 scope | 消費端以 Project bearer 加宿主驗證的 `X-Gateway-User-ID`。探索要求一個 `workspace_id`。一般結果由 `GET /v1/tasks/{id}` 回 `result_ref`；`/result` 供符合驗證交付條件的成功任務。[HTTP v1](../../../contracts/http-v1.md#消費端) · [OpenAPI getTask](../../../contracts/openapi-v1.json#L3076) | `authenticate` 驗 Key 與使用者。`workspace` 以 Key 所屬 Project 查啟用 Workspace 和政策。`ownedTask` 以 task ID、Project、原使用者查詢，再核對 Workspace；超出範圍回 `404 not_found`。[auth](../../../internal/gateway/auth.go#L86) · [workspace](../../../internal/gateway/projects.go#L375) · [ownedTask](../../../internal/gateway/tasks.go#L235) · [verified result](../../../internal/gateway/agent_resource_verified_results.go#L162) | `gateway_workspaces` 主鍵為 `(project_id,id)`。`gateway_keys` 保存 Project 與 `workspace_ids`；任務保存舊 scope、原使用者與核發 Key ID。[001](../../../internal/gateway/migrations/001.sql#L20) | `TestPostgresProjectBoundary` 用兩個 Project 的 `qa` 與交換 Key／使用者驗 404。新版需把舊複合 scope 明確映射到 Workspace 之下的 Project，保留同一 Workspace 內兩個 Project 的 Key、發布與工作隔離。[測試](../../../internal/gateway/gateway_postgres_test.go#L349) |
| **Provider 探索與授權**（PW-02、08）<br>沿用受管模型設定，新增全域目錄與 Workspace grant | `GET /v1/admin/projects/{project_id}/models` 列本地設定；PUT 以 Project 下的 `{model_id}` 維護 `endpoint`、供應商 `model`、`routes` 與 `enabled`。回應揭露設定狀態 `credential_configured`。[HTTP v1](../../../contracts/http-v1.md#作用域與管理路由) · [OpenAPI listModels](../../../contracts/openapi-v1.json#L10187) | `listModels`／`putModel` 走 `RolePlatformAdmin` 與路徑 Project 授權。缺憑證 401、角色不符 403、適用角色的 scope 不涵蓋目標 404。`schedulingModels` 以 Project `model_ids` 過濾，檢查模型啟用、路由及 Gateway 憑證。[routes](../../../internal/gateway/projects.go#L65) · [grant](../../../internal/gateway/admin_authorization.go#L173) · [models](../../../internal/gateway/models.go#L56) · [readiness](../../../internal/gateway/models.go#L195) | `gateway_models` 主鍵為 `(project_id,id)`。憑證以 Project 和模型 ID 作為附加認證資料加密儲存。現行 schema 缺全域 `(provider_id,model_id)`、同步狀態及 Workspace Provider grant。[001](../../../internal/gateway/migrations/001.sql#L46) · [credential](../../../internal/gateway/models.go#L117) | `TestEnterpriseE0AdminRouteMatrix` 斷言模型路由角色，`TestPostgresAdminPutCreateOnly` 驗設定版本與憑證狀態。OpenAI 相容模型探索、AI Manager 能力宣告、各層啟停、同步保留最近成功清冊及派工撤權須新增。[角色測試](../../../contracts/enterprise_e0_test.go#L24) · [模型測試](../../../internal/gateway/gateway_postgres_test.go#L272) |
| **Agent 直呼**（PW-03、04）<br>沿用舊宿主，轉接新版已發布直呼目標 | `GET /v1/agents?workspace_id=…` 只回已獲配、啟用、政策及模型就緒的 `id/name`。`POST /v1/tasks` 僅接受 `workspace_id/agent_id/input/idempotency_key`，成功 `202 {task_id}`。未獲配、撤銷、停用 Agent 404，政策或模型不符 403 `policy_denied`。[HTTP v1](../../../contracts/http-v1.md#消費端) · [OpenAPI createTask](../../../contracts/openapi-v1.json#L2783) | `listAgents`、`createTask` 分別走 `listCompanyAgents`、`authorizedCompanyAgent`；拒絕多餘送件欄位及查詢參數。`snapshotCompanyAgent` 解析工具、Harness、Skill、政策、版本及費率。[tasks](../../../internal/gateway/tasks.go#L108) · [assignment](../../../internal/gateway/workspace_agents.go#L328) · [snapshot](../../../internal/gateway/workspace_agents.go#L355) | 分配主鍵 `(project_id,workspace_id,agent_id)`，送件寫入 `gateway_tasks.agent_snapshot`。v1 分配讀取現行公司 Agent，快照保存當時公司／分配 revision、模型 ID 和出口；實際 `model_version` 於領件寫入 attempt。[007](../../../internal/gateway/migrations/007.sql#L22) · [現行分配](../../../internal/gateway/workspace_agents.go#L29) · [attempt](../../../internal/gateway/nodes.go#L750) | `TestPostgresCompanyTaskSnapshotAndCharges` 驗未獲配拒絕、欄位封閉、停用／解除與快照保留。新版需加固定公司版本的 Project 分配、可直呼發布清冊、Provider 複合綁定及直呼路徑的資源投影。[測試](../../../internal/gateway/company_tasks_postgres_test.go#L11) |
| **Group 成員備援**（PW-03、04、05）<br>新增 Group；沿用受管模型出口備援的安全判定 | v1 模型 `fallback` 僅同一 Agent、租約、Project、邏輯模型及出口的供應路由。含主路徑最多三次。可證明 DNS／TCP 未建立可寫連線，或送出前被冷卻擋下，才選後續路由。HTTP 回應、TLS 錯誤或送達未知均停止切換。[HTTP v1](../../../contracts/http-v1.md#受管模型備援) · [直連 v1](../../../contracts/agent-nodes-v1.md#受管模型帳務與路由嘗試) | `dispatchManagedModel` 選 `route_key`，逐次用 `modelAttempt` 重驗租約與政策。`nextModelDeadline` 要求上一筆已釋放、正確序號、可切換原因及剩餘時限。節點直連使用 `reserve/start/settle` 協商。[dispatch](../../../internal/gateway/models.go#L269) · [route fence](../../../internal/gateway/model_fallback.go#L218) · [node receipts](../../../internal/gateway/model_receipts.go#L134) | 模型 `fallback` 綁模型版本，冷卻持久化至 `gateway_model_circuits`，帳本 `route_attempt` 為同一任務 attempt 下的模型路由序號。現行 schema 缺 Group、成員、發布目標、分流狀態與換 Agent 的 attempt 快照。[012](../../../internal/gateway/migrations/012.sql#L37) · [013](../../../internal/gateway/migrations/013.sql#L1) | `TestPostgresEA6GatewayFallback`、`TestPostgresEA6NodeDirectFallback` 驗模型備援、冷卻、重送與未決逾時。新版須驗同 Project 兩個 Group 加一個直呼目標、跨專案成員拒絕、撤權後選合法成員、並發 round robin，以及直呼只保留選定 Agent。[測試](../../../internal/gateway/enterprise_fallback_postgres_test.go#L108) · [直連測試](../../../internal/gateway/enterprise_fallback_postgres_test.go#L256) |
| **送件重送與冪等**（PW-03）<br>沿用 v1 Project 冪等範圍 與既有收據，轉接新版 typed target | 同 Project、使用者、Workspace、Agent、鍵及等價 JSON 送件重送回 `202` 原 `task_id`，鍵相同而內容不同回 `409 idempotency_conflict`。續行的冪等範圍是 Task。[HTTP v1](../../../contracts/http-v1.md#消費端) | `enqueueTask` 先查現行 Workspace 和 Agent 政策，再以使用者與正規化請求比對 hash。重送沿用原 ID／快照，仍受緊急政策檢查；解除分配或停用後重送可回 404。只有首次接受才寫快照。[enqueueTask](../../../internal/gateway/tasks.go#L147) · [canonical JSON](../../../internal/gateway/http.go#L383) | `gateway_tasks` 唯一鍵 `(project_id,idempotency_key)` 加 `request_hash`；`gateway_resumes` 用 `(task_id,idempotency_key)`。Gateway 交易以 PostgreSQL advisory lock 串行化跨程序授權、租約與額度異動。[001](../../../internal/gateway/migrations/001.sql#L97) · [交易](../../../internal/gateway/gateway.go#L218) | `TestPostgresProjectBoundary` 驗 JSON 鍵順序、不同內容與 scope。`TestPostgresCompanyTaskSnapshotAndCharges` 驗改配置後重送、撤權與並行結算。新版需決定雙入口同一意圖的正規形、重送授權及同鍵保留期，再做兩 Gateway 同時送件。[scope 測試](../../../internal/gateway/gateway_postgres_test.go#L349) · [快照測試](../../../internal/gateway/company_tasks_postgres_test.go#L86) |
| **上游逾時、費用與對帳**（PW-05、06）<br>沿用帳本與成功任務費，轉接新版維度 | 受管 Gateway 呼叫逾時且送達未知，以 `502 model_provider_failed` 回節點（連線仍可回覆且租約有效時），帳本維持 `pending/unknown`、`outcome_unknown`，無後續路由。已確認未送出可依證據釋放。對帳用 `attempt_id/request_id/route_attempt/route_key`，相衝突的已知結果或用量回 `409 idempotency_conflict`。[HTTP v1](../../../contracts/http-v1.md#模型成本預算與對帳) · [OpenAPI callModel](../../../contracts/openapi-v1.json#L3938) | `invokeModel` 分類；`prepareModel` 重送既有收據且不再發送。`reconcileProjectModel` 先驗 Project 平台 grant 及該 Project 的 attempt。`reconcileManagedModel` 按原預留價目、幣別及週期更新，已知用量不可覆寫。[上游結果判定](../../../internal/gateway/models.go#L527) · [重送處理](../../../internal/gateway/models.go#L388) · [對帳 handler](../../../internal/gateway/costs.go#L296) · [帳本](../../../internal/gateway/model_ledger.go#L261) | 模型收據 `(attempt_id,request_id)`，計費明細 `(attempt_id,request_id,route_attempt)`，價目與預留快照隨列保存。固定成功任務費以 `task_id` 唯一，在成功完成的交易寫入一次；失敗任務仍可有模型費。成本讀取區分 `managed_model` 與 `task_fee`。[001](../../../internal/gateway/migrations/001.sql#L145) · [012](../../../internal/gateway/migrations/012.sql#L37) · [任務費唯一鍵](../../../internal/gateway/migrations/008.sql#L1) · [完成交易](../../../internal/gateway/nodes.go#L1005) · [費用投影](../../../internal/gateway/costs.go#L94) | `TestPostgresEA5GatewayCostLedger` 驗取消／逾時未決、重送無再次呼叫、原價對帳和成功費去重；`TestPostgresEA6GatewayFallback` 驗未送達釋放與逾時僅一筆 route。新版須將 Provider／目標／實際 Agent 接到同筆收據，保留未決費用並凍結 Group 成功費歸屬。[EA5](../../../internal/gateway/enterprise_costs_postgres_test.go#L197) · [EA6](../../../internal/gateway/enterprise_fallback_postgres_test.go#L225) |
| **版本衝突與發布**（PW-07）<br>沿用公司版本與分配版本，新增發布目標版本 | 公司 Agent 與 Workspace 分配各有 drafts、preflight、approve、publish、revisions、restore。草稿版本、發布基準、預檢依賴變動回 `409 version_conflict`；無當版預檢／核准回 `409 invalid_state`，自核回 `403 forbidden`。Project 政策另以 `expected_version` 鎖版本；v1 模型 PUT 自增版號，`If-None-Match: *` 已存在回 `412 already_exists`。[HTTP v1 治理](../../../contracts/http-v1.md#配置治理與版本) · [OpenAPI publish](../../../contracts/openapi-v1.json#L6483) · [模型 PUT](../../../contracts/openapi-v1.json#L10243) | `releaseVersionRequest` 驗具名與 `expected_draft_version`，`releaseCandidates` 驗 `base_revision`，發布前重算預檢依賴並驗第二位覆核者。草稿可重讀、重設基準後重跑預檢；依賴更新可推進 draft version 並要求重審。[publish](../../../internal/gateway/release_publish.go#L25) · [preflight 依賴](../../../internal/gateway/release_publish.go#L115) · [草稿更新](../../../internal/gateway/release_drafts.go#L409) | `gateway_release_drafts` 保留草稿和預檢 hash；`gateway_release_reviews` 按草稿版本與 preflight ID 關聯；`gateway_release_revisions` 按目標和 revision 唯一。衝突不更新草稿或生效版本。成功以同交易套用設定、記版、標記草稿。[010](../../../internal/gateway/migrations/010.sql#L7) · [發布交易](../../../internal/gateway/release_publish.go#L204) · [操作 savepoint](../../../internal/gateway/http.go#L234) | `TestPostgresEA2ReleaseLifecycle` 驗並行草稿更新、過期 draft／base／依賴、自核及有舊任務時發布。`TestPostgresAdminPutCreateOnly` 驗 `412` 與普通 PUT。新版需為對外 Agent／Group 清冊加獨立版本及相同衝突語意。[發布測試](../../../internal/gateway/enterprise_releases_test.go#L281) · [模型測試](../../../internal/gateway/gateway_postgres_test.go#L272) |

### 待決事項與負責工作包

| 負責工作包 | 需要凍結的契約或決策 | 放行證據 |
| --- | --- | --- |
| **PW02 範圍與遷移** | 定義舊 `(project_id,workspace_id)` 與新 `(workspace_id,project_id)` 對照、Key 相容期與未認領資料責任人。 | 同名 `qa` 不合併。新版同 Workspace 的兩個 Project 各用自己的 Key 做探索、送件、工作查詢。回填重跑後 ID、餘額、版本快照不變。 |
| **PW03 身分與 API 授權** | 建議沿用企業 IdP 透過既有 OIDC 傳群組，待身分團隊確認 LDAP、六角色的動作 × scope 對照、群組移除與撤權時效。現行會話用登入時的 `approved_groups` 加上當前設定與本地撤權表，企業目錄異動何時反映到會話待實測。 | 用隔離 IdP 驗證具名 `(iss,sub)`、群組移除、會話撤銷，以及 ai manager 只可讀目錄／改使用授權。另回補 OpenAPI 的安全宣告，現行 `listModels`、`putModel`、`callModel` 的空 `security` requirement 會把匿名列為可用選項，與 handler 的驗證條件有差異。[OIDC](../../../internal/gateway/oidc.go#L315) · [會話](../../../internal/gateway/auth.go#L193) · [OpenAPI 管理模型](../../../contracts/openapi-v1.json#L10187) · [OpenAPI 節點呼叫](../../../contracts/openapi-v1.json#L3938) |
| **PW05 Provider DTO、管理路由與 schema** | 確認 Provider／Model／Workspace grant 欄位與各層啟停，舊模型 ID 映射，OpenAI 相容同步的錯誤／分頁／消失項目政策，MCP Manager 的身分、revision 與失聯語意。確認撤權在新綁定、接收、領件和送出各階段的生效點。 | 同名模型跨 Provider 各自存在；重複同步維持人工停用；同步失敗保留上次成功時間與目錄；撤權後，該 Workspace 的新派工略過已撤權來源，其他 Workspace 照常。 |
| **PW06 調度 DTO、送件路由與 attempt schema** | 確認 typed target 與舊入口的共存方式、跨入口重送何時視為同一意圖、兩 Gateway 的 round robin 推進時點與範圍。定義可備援錯誤與證據，特別是 Agent 已執行工具但上游尚未收件。候選 fixture 僅在能確認未送達的指定情境切換，未知結果保留待確認。 | 並行送件、回應遺失及撤權各留 task ID、候選與實際 Agent、路由／政策版本、attempt 與外部發送次數。測同 `target.id` 不同 `target.type` 的同鍵衝突。 |
| **PW07 分配、資源與發布 DTO／schema** | 定義固定公司版本的分配、自有／共用資源來源、Group overlay 的 Agent 優先規則、Project 對外清冊版本及撤銷對排隊和執行中工作的效力。 | 直呼及 Group 各留有效資源快照；預檢依賴改變及兩人搶發布各回衝突，草稿可重讀與重設基準。 |
| **PW08 成本、對帳及工作投影** | 確認成功備援後的任務費歸屬，以及費用以請求目標與實際 Agent 各自查詢的規則。明定未知結果的查核責任、證據與可釋放預留條件，以同一組收據 fixture 與 PW06 對齊。 | 以同 task／attempt 查到模型費、已知未送達的釋放、未知預留及唯一成功費。重算按原價與原幣別；分幣別核對跨週期、部分用量、重複與衝突對帳。 |

### 重播結果

本機以 Python 3.9.6 離線執行一次，結束碼 0。20 筆 v1 HTTP 樣本、4 組新版送件情境通過。檢查包含 OpenAPI 路徑、狀態和欄位形狀、同鍵重送、跨 Project 404、逾時預留 `70` micros 及對帳 `14` micros、`409` 後保留草稿。新版情境檢查 Provider 授權撤回、直呼、Group 可備援及送達未知的預期資料。[Fixture](../../../contracts/fixtures/project-workbench/api/dispatch.json) · [最小驗證](../../../contracts/fixtures/project-workbench/api/verify.py) · [重播說明](../../../contracts/fixtures/project-workbench/api/README.md)

```sh
/usr/bin/env -i /usr/bin/python3 -I -B contracts/fixtures/project-workbench/api/verify.py
```

既有 Go 契約、handler、PostgreSQL 測試已核對程式與斷言。實際 Gateway／PostgreSQL 並行、遷移、租約及帳本交易，連同企業 IdP、MCP Manager 和上游實際計費，待 PW05–PW10 在隔離環境重播。此次工作限本機資料與驗證器，正式環境未連線或異動。[驗收計畫](../../../docs/requirements/project-workbench/plan.md#驗收環境與交付證據)

## PW01 身分與 RBAC 契約基線

供 PM 合入 `integration.md` 的登入與會話、範圍與 Key、稽核查詢與匯出三列。PW01 交付現行契約證據及新工作台的驗收案例，PW03 與 PW04 可據此實作身分授權與畫面接線。驗收對應 PW-01 範圍、PW-08 認證與授權、PW-09 稽核。現行基線為 `07b09a9`。[產品](../../../ui/admin/PRODUCT.md) · [規格](../../../docs/requirements/project-workbench/SPEC.md) · [對接矩陣](../../../docs/requirements/project-workbench/integration.md) · [分工](../../../docs/requirements/project-workbench/tasks.md)

### 身分、會話與稽核證據矩陣

表內路徑以 `/v1/admin` 為前綴。狀態碼依現行 handler 及 v1 契約核對。完整合成步驟包含請求、預期回應與動態回填值。[HTTP v1](../../../contracts/http-v1.md#管理登入與設定) · [OpenAPI](../../../contracts/openapi-v1.json) · [v1 fixture](../../../contracts/fixtures/project-workbench/rbac/v1.json)

| 功能／接線 | 現行證據與預期行為 | 新工作台驗收與交接 |
| --- | --- | --- |
| **OIDC 登入，沿用** | `GET /session/oidc` 啟動 Authorization Code 與 S256 PKCE，回 `302`。`GET /session/oidc/callback` 驗證簽章、issuer、audience、nonce、有效期及一次性登入交易。成功回 `303`，核發會話 cookie 並返回原頁面 hash。無效或重用的 callback 回 `401`，已驗證但沒有核准群組或有效 grant 回 `403`。`(iss, sub)` 對應同一具名 actor，電子郵件變更維持同一 actor。 | `login-start`、`login-callback`、`login-callback-retry` 固定正反例。PW03 沿用具名 actor，PW04 驗收深連結、登入失敗和部署前綴。[OIDC handler](../../../internal/gateway/oidc.go) · [識別儲存](../../../internal/gateway/migrations/009.sql) · [OIDC 回歸案例](../../../internal/gateway/enterprise_oidc_test.go#L294) |
| **Session 與授權來源，沿用／新增** | `GET /session` 回 `role`、`actor`、`grants[]`。`role` 是 v1 相容欄位，API 依每筆 `role + scope + permissions` 判定。登入時保留核准群組快照，逐請求套用 Gateway 的群組對應及資料庫撤權。相同角色與範圍會合併，回應欠缺來源識別。可信內嵌 `AdminIdentityProvider` 可逐請求提供授權。 | `session-before` 驗收兩組相同角色及範圍合併，且另有不同範圍的 operator。PW03 新增具名個人和群組指派、來源 ID、有效 Workspace 清單和動作判定原因。PW04 依有效權限更新畫面及清除舊範圍資料。[會話讀取](../../../internal/gateway/auth.go#L196) · [授權判定](../../../internal/gateway/admin_authorization.go) |
| **作用範圍，轉接** | v1 `{}` 為明確全域，Project grant 涵蓋所屬 Workspace，單一 Workspace grant 以 `(project_id, workspace_id)` 比對。`GET /audit/events` 先依稽核角色可見範圍裁切，再分頁。只持有 operator 的 `demo` 授權，仍無法讀取相同 `demo` 的稽核。 | `read-own-audit` 回 `200` 且只含本域事件。`read-other-project`、`read-other-workspace` 均回 `404`。PW02 定義舊複合 ID 對映；新 Workspace 包含多個 Project，Project 仍是消費端認證及發布邊界。PW03 由資源查得父範圍再驗權，拒絕錯配的 Project 與 Workspace。[限域判定](../../../internal/gateway/admin_authorization.go) · [稽核查詢](../../../internal/gateway/enterprise_diagnostics_routes.go#L52) |
| **稽核 `audit.export`，沿用／轉接** | `POST /audit/exports` 需同一目標範圍的稽核讀取及 `audit.export`，回 `201` 與 checkpoint。可持有稽核讀取的 v1 角色包含 `platform_admin`、`project_admin`、`auditor`，匯出仍需權限。`GET /audit/exports/{checkpoint_id}` 與 `POST /audit/exports/{checkpoint_id}/ack` 均重驗目前授權。checkpoint 固定 scope 與查詢；ACK 前保留原事件與 delivery cursor。 | `export-own`、`export-page`、`export-ack-retry` 驗收成功與重送。`export-other-project`、`export-global` 均回 `404`。PW03 將獨立匯出權限套入新指派，PW08 沿用限域 checkpoint 與 ACK。[匯出 handler](../../../internal/gateway/enterprise_diagnostics_routes.go#L98) · [游標與 ACK](../../../internal/gateway/enterprise_diagnostics_exports.go) · [稽核回歸案例](../../../internal/gateway/enterprise_diagnostics_postgres_test.go#L374) |
| **精確撤權與重試，沿用／轉接** | 平台管理者 `PUT /actors/{actor_id}/grant-revocations` 對已知 OIDC actor 的精確 `role + scope` 撤銷整筆 grant；帶 `permission: "audit.export"` 時只移除該權限，`revoked: false` 可恢復。成功回 `204`。重查時其他角色與更大的重疊授權依原條件生效。 | `revoke-export` 後，同 cookie 查 session 與稽核仍回 `200`，重試建立匯出、原 checkpoint 取頁與原 ACK 均回 `403`。若他域仍有匯出 grant，本域 checkpoint 可回 `404`。`restore-export` 後重送原頁與 ACK。PW03 新增指定指派來源的撤權與理由，驗收重疊 grant 及下一次請求重算。[撤權與重算](../../../internal/gateway/auth.go#L371) · [OIDC 撤權案例](../../../internal/gateway/enterprise_oidc_test.go#L348) |
| **到期、撤銷會話與登出，沿用** | OIDC 會話效期 8 小時。`DELETE /actors/{actor_id}/sessions` 撤銷該 actor 的現行會話；`DELETE /session` 刪除原會話並清除 cookie，皆回 `204`。遺失、到期或被撤銷的 cookie 下次請求回 `401`。有效 cookie 下角色或權限不足回 `403`，有動作授權但目標在範圍外回隱蔽的 `404`。 | `session-after-revoke`、`session-after-logout` 固定 `401`。剩餘有效 grant 可再登入，`relogin-session` 保有同一 actor 並套用先前撤權。PW04 另驗收登出、到期、撤權後清除資料和重查深連結。[會話與撤銷](../../../internal/gateway/auth.go) · [HTTP 錯誤契約](../../../contracts/http-v1.md#作用域與管理路由) |

### 六角色動作與範圍

每筆有效指派各自提供可用的動作和範圍。Workspace 指派可及同一 Workspace 的所屬 Project，平台上限、發布前置條件與雙人覆核照常檢查。`workbench.json` 以原型的全平台 AI manager 與 business manager 作為合成基線，動作代號供 PW03 對照實際 API。[工作台 fixture](../../../contracts/fixtures/project-workbench/rbac/workbench.json) · [角色與範圍原型](../../../docs/design/agent-platform/project-access.js#L85)

| 角色 | 允許的動作與範圍 | v1 對接與拒絕案例 |
| --- | --- | --- |
| `superadmin` | 全平台配置、政策、角色指派、會話、稽核查閱與匯出。重要異動需理由，須保留至少一位有效平台管理者。 | `platform_admin` 提供平台與會話操作；v1 匯出仍須 `audit.export`。`superadmin-assign`、`superadmin-export-global` 驗收目標權限；最後管理者保護由 PW03 新增。[平台 gate](../../../internal/gateway/admin_authorization.go) · [撤權 handler](../../../internal/gateway/auth.go#L371) |
| `ai manager` | 讀取上游目錄，授予或撤回指定 Workspace 的 Provider 使用權。 | v1 模型 API 掛在 Project 下且需平台角色。Provider 使用授權由 PW05 新增並由 PW03 驗權。`ai-grant-workspace` 允許，`ai-provider-settings-denied`、`ai-credential-denied` 拒絕其他管理寫入或讀取憑證。[現行模型路由](../../../internal/gateway/projects.go#L53) · [模型投影](../../../internal/gateway/models.go#L45) |
| `workspace admin` | 管理獲指派 Workspace 的 Project、Agent、Group、資源、政策、預算、消費端 Key、執行配置與發布。 | 可沿用 Project 政策、消費端 Key 與分配操作，再調整父範圍。v1 Project Key 管理需完整 Project grant，成本預算路由目前需平台角色。`admin-issue-key`、`admin-manage-second-project` 允許，`admin-cross-workspace`、`admin-mismatched-project-parent` 回隱蔽拒絕。[Project 路由](../../../internal/gateway/projects.go#L53) · [預算路由](../../../internal/gateway/costs.go#L11) |
| `workspace manager` | 在獲指派 Workspace 配置 Agent、Group、Harness、Skill，執行授權內的發布與演練。 | v1 專案分配調整及發布使用管理角色，試跑以平台 gate 加細權限。PW03 需拆小授權動作。`manager-configure-agent`、`manager-publish`、`manager-run-evaluation` 允許；Key 與平台費率回 `403`；同一 actor 對他域有唯讀授權時，`mixed-roles-write-other` 仍回 `404`。[資源路由](../../../internal/gateway/agent_resources.go#L74) · [發布路由](../../../internal/gateway/releases.go#L53) · [演練路由](../../../internal/gateway/evaluation.go#L53) |
| `business manager` | 跨 Workspace 唯讀統計、費用與設定細節，憑證只顯示設定狀態。 | v1 `/statistics` 與 `/costs` 以平台或專案管理 grant 查詢。PW03 與 PW08 新增唯讀角色和遮蔽投影。`business-statistics`、`business-costs` 允許；`business-write-denied`、`business-credential-denied` 回 `403`。[統計 gate](../../../internal/gateway/admin_statistics.go#L144) · [費用 gate](../../../internal/gateway/costs.go#L11) |
| `audit` | 按有效範圍查事件及必要關聯 ID。額外 `audit.export` 只在具名指派的範圍生效。 | 沿用 `auditor` 稽核及獨立匯出權限，轉接 scope 與生效來源。`audit-readonly-no-export` 回 `403`；他域可讀仍無法匯出，`audit-export-other` 回 `404`；撤掉個人匯出指派後，現有群組稽核讀取照常生效。[稽核 gate](../../../internal/gateway/admin_authorization.go#L57) · [匯出契約](../../../contracts/http-v1.md#稽核匯出與清理) |

### LDAP 選項與待決事項

| 待決事項 | 建議與驗收條件 | 主責 |
| --- | --- | --- |
| **A．LDAP 透過企業 OIDC IdP，建議優先** | 若 IdP 能將 LDAP 成員資格放入已簽章 ID Token 的 `groups` 字串陣列，沿用現有登入與 actor `(iss, sub)`。確認群組穩定 ID、巢狀群組展開、群組改名與目錄同步延遲。既有 session 仍持有登入時的群組資料。同步期間可用 Gateway 精確撤權；若要以會話撤銷處理，須確認重新登入時 IdP 已提供更新後的群組。核定最大撤權延遲，驗收同名帳號、群組移除、同 cookie 下一請求和重新登入。 | 身分團隊、部署方、PW03 |
| **B．Gateway 直接 LDAP，備選** | 若 IdP 無法提供所需 claims 或撤權時效，另定服務端登入與目錄查詢契約。決定 TLS 與信任來源、服務帳號、穩定目錄主體 ID、群組同步及目錄不可用時的授權處理；帳密在服務端驗證，沿用 Gateway session 與具名稽核。先決定舊 OIDC actor 與 LDAP actor 的對應方式，再測同名、停權及兩種登入的稽核歸屬。 | 身分團隊、部署方、PW03 |
| **Scope 對映與 DTO** | 核定以舊 `(project_id, workspace_id)` 對到新 Workspace／Project ID，決定 Project 細粒度指派是否納入 PW03。接續處理同名、未認領與有歧義的資料，並確認 session／有效權限的新欄位能和舊呼叫相容。 | PM、資料負責人、PW02、PW03 |
| **角色授予與最後管理者** | 核定 AI manager 可管理的 Workspace 範圍、business manager 的遮蔽欄位、角色與 action 識別碼、直接／群組指派的 CRUD 與原因欄位。角色或群組映射異動須能追到操作者和來源。驗收並行撤權時仍保留一位可登入的 superadmin，並核定回應碼及目錄同步責任。 | PM、PW03、PW05、PW08 |
| **稽核匯出指派與續傳** | 核定 `audit.export` 是否可授予群組、重疊指派的撤權粒度、全域匯出政策及新舊 checkpoint 的 scope 相容。逐一驗收建立、取頁與 ACK；確認撤權後拒絕、恢復後原頁可重送、重複 ACK 保持原進度。 | PM、PW03、PW08 |
| **前台與隔離環境驗收** | 用正式 React 管理台及測試 Gateway 跑六角色、舊深連結、跨 Workspace 切換、會話失效與登出。用測試企業目錄驗證 claims 和除權時效，留存同一 actor 的會話及稽核證據。 | PW04、PW09、PW10、部署方 |

LDAP 選項 A 沿用目前驗證過的群組登入介面，選項 B 需新增服務端驗證契約。最終選擇取決於企業 IdP 能力、同步時效及部署責任。[現行 OIDC 設定](../../../contracts/http-v1.md#管理會話與瀏覽器登入) · [實作及切換計畫](../../../docs/requirements/project-workbench/plan.md#開工決策與資料回填)

### 驗證紀錄

本機 Go 1.23.12（darwin/arm64），使用暫存編譯快取，執行一輪 `-count=1`。32 個 v1 步驟的路由、gate、OpenAPI 狀態碼與錯誤代碼核對通過。工作台合成判定 28 個初始情境、3 個撤權重試全數通過。既有 OpenAPI 路由與 E0 管理端角色矩陣也通過。[驗證程式](../../../contracts/project_workbench_rbac_test.go) · [重播與隔離驗收方式](../../../contracts/fixtures/project-workbench/rbac/README.md)

```sh
GOCACHE="$(mktemp -d)" GOPROXY=off GOTOOLCHAIN=local go test ./contracts \
  -run '^(TestPW01RBAC.*|TestOpenAPIV1MatchesRoutes|TestEnterpriseE0AdminRouteMatrix)$' \
  -count=1 -v
```

待環境驗證的項目包含實際 HTTP fixture 重播、PostgreSQL 上的會話及 checkpoint、企業 IdP／LDAP 與瀏覽器。此工作區無可用的隔離 PostgreSQL，沙盒拒絕存取本機 Docker socket。工作樹異動限交接文件、合成 fixture 與離線測試。正式環境異動數為零。
