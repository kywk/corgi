# Corgi v2 系統規格

[English](docs/en/SPEC.md) | 繁體中文

開發主線為 `main`。v2 指架構版本。REST 路徑使用 `/v1`，A2A 使用 `1.0`，資料庫從 Flyway V1 建立。三者各自定義版本。v1 契約與 Flyway V1 自 `1.0.0-rc.1` 起[凍結](docs/adr/0021-freeze-v1-contract-at-rc1.md)，之後只做相容的新增。

Corgi 是**純粹的企業級 Agent Gateway**（方案 B）：負責多租戶授權、雙人覆核、標準 A2A v1.0／MCP 路由、排程與槽位治理、任務級配額／限流、執行回條簽章（`receipt/v1`）與選填用量對帳（`usage/v1`）。Gateway **不代理 LLM 請求、不保存 LLM API Key、也不維護模型目錄或費率表**；所有上游外部 Agent 皆自行直連企業既有 LLM Gateway 執行推理。

## 重建範圍與驗收順序

[管理台設計](DESIGN.md)定義版型、入口及互動，[工作台細節](ui/admin/DESIGN.md)定義逐頁驗收。以下流程串起服務與畫面。欄位、錯誤回應和必填條件依 [OpenAPI](contracts/openapi-v1.json)，資料面依 [A2A 與擴充](contracts/a2a.md)，儲存結構依 [Flyway 遷移序列](db/README.zh-TW.md)。歷史文件僅供追溯。

| 階段 | 最小可驗收結果 |
| --- | --- |
| 啟動與登入 | 空庫遷移至 V5，建立第一位管理者。控制面提供部署設定與管理工作階段。以企業帳號或管理權杖登入後恢復可用的站內連結，未指定範圍時選第一個可用工作區與專案。 |
| 授權 | 同區建立兩案、Access Client 和限單案的 Key。驗證探索、呼叫、讀取、續接與取消各自受授權限制。使用另一案 ID 不能取得原案任務。管理工作階段、消費端 Key 和上游 Token 分開驗證。 |
| 發布 | 建立直連與外連 Agent，發布技能與 Harness 並固定掛載版本。Agent 或群組送審後，申請人不能自審。核准後以授權 Key 重新探索，停用後不得再以該發布發起新任務。[發布流程](docs/guides/agent-publication.md) |
| 執行與補件 | 外連經註冊、心跳、派工與事件回報。補件釋放槽位，續接保留任務身分並換發 attemptId，拒絕舊嘗試回報。WebSocket 派工收件確認可能與事件共用 correlationId；單純的 ok 不能確認終態，須核對任務、嘗試與狀態。驗收取消、逾時、改派和斷線復原。[執行架構](docs/architecture/execution.md) |
| 成果與觀測 | 完成後核對成果與簽署回條，選填用量須可追到帳本。以一次失敗後改派成功的案例核對外部服務、發布目標及各次嘗試。無有效分母時顯示缺資料，保留失敗原因與期間。 |

管理台使用同源 `/v1/admin/`，一般資源依完整請求網址在工作階段記憶體內共用讀取。重新進頁距前次成功超過 5 秒時背景重讀；寫入成功後重讀使用中的清單，忽略較早請求的結果。一般更新失敗可保留同範圍舊值，401、403、404 清除該次讀取資料。工作階段失效或登出後清除快取。分頁隱藏時暫停輪詢，切回後立即更新監控。管理操作入口只輔助導覽，每次請求仍由 Gateway 授權。

## 授權與範圍邊界

唯一範圍模型為 **Workspace ⊃ Project**。Workspace 管理 Access Client、API Key 與 Project 授權。Gateway 解析 Bearer API Key 後核對目標 Project、操作、發布別名與啟用狀態。別名在專案內解析，Upstream Agent（`direct`／`outbound`）與 Agent Group 都能成為發布目標。知道 URL 或 Task ID 不授予存取權。

Subproject 是具正式 Project ID 的單層子專案。外部識別碼（`externalProjectId`）供業務系統查找，執行時使用子專案正式 ID。建立權、執行權與管理權分開檢查。新建子案時，Gateway 同步授權建立者的 Access Client，並將子案加入本次使用的 API Key 範圍；其他 Key 不會自動取得權限，子案也不能再建子案。子案可直接使用母案已核准、啟用且可見的發布目標，同名時優先採用子案發布。子案任務依發布來源核對執行 Agent 資格（含工頭委派範圍同時解析子案與母案授權之已核准 Worker），任務與回條仍歸屬子案。即使同一個 Client 擁有兩案授權，也必須拒絕在乙案讀取或取消甲案任務。

## 控制面與上游管理

[OpenAPI 3.1](contracts/openapi-v1.json) 是 REST 唯一契約。欄位採 `camelCase`，錯誤採 RFC 9457 `application/problem+json`。管理操作位於 `/v1/admin/`，工作階段寫入須核對 Origin 與 `X-CSRF-Token`。部署可用的操作依[組裝清單](internal/controlplane/README.zh-TW.md)核對，授權拒絕回 403；[管理操作執行器](internal/controlplane/admin.go)通過授權後若找不到對應處理器，回 503。

- **消費端唯讀探索**：`GET /v1/projects/{projectIdOrSlug}/agents` 取得授權目錄（支援 ETag／`If-None-Match`），追加 `/{alias}` 查單筆。`kind` 欄位維持下游零破壞映射：`outbound` 對應 `"managed"`、`direct` 對應 `"remote"`、群組維持 `"group"`。簽章公鑰由 `GET /v1/.well-known/jwks.json` 提供。
- **子專案佈建**：以 `/v1/projects/{projectId}/subprojects` 列出或建立子專案。建立須帶 `Idempotency-Key`，更名與封存核對 `revision`。
- **統一上游 Agent 管理（`/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents*`）**：
  - 統一管理 `direct` 與 `outbound` 兩種連線模式及 `manager`（工頭）／`worker`（工班）角色，支援 `POST .../upstream-agents/probe` 即時探測 Direct Agent 的 `AgentCard`、介面與擴充宣告。
  - 發布採**雙人覆核（Dual Review）**，核准 `publish`／`enable`／`disable` 後原子更新 `catalog_published_targets.enabled` 並立即反映於消費端探索目錄。
  - **Agent Card 比對**：背景工作定期讀取已發布 Direct Agent 的 Agent Card，與核准版本比對。結果列在 `cardCheck`，內容不同時留下 `upstreamAgent.cardDrifted` 稽核，不影響派工。更新時帶入 `cardUrl` 會重新讀取 Card 並產生待覆核的新版本。
  - **Direct Agent 安全強化**：支援 `none`、`bearer`、`api_key_header` 與 `oauth2_client_credentials` 上游認證；靜態憑證採 `v<N>:<base64>` AES-256-GCM 綁定 AAD 加密，並透過 `GATEWAY_ENCRYPTION_KEYS` 支援無停機金鑰輪替。出站連線預設封鎖私網／Loopback／Link-Local／CGNAT 並防範 DNS Rebinding，僅放行命中 `GATEWAY_UPSTREAM_ALLOWLIST`（CIDR 或精確 Hostname）的受信任內網目標。
  - **Outbound 憑證管理**：提供 `credentials` 清單、一次性明文 Token（`corgi_agt_*`，資料庫僅存 SHA-256 雜湊）核發、輪替與撤銷。
- **稽核（`GET /v1/admin/audit`）**：工作區內的管理變更與消費端的子專案變更都與稽核寫在同一筆交易，稽核寫入失敗時變更一併取消。`actor.kind` 區分 `human`、`consumer` 與 `system`，`details` 為變更後的主要設定，不含憑證。設計取捨見 [ADR-0019](docs/adr/0019-borrow-from-agent-governance-toolkit.md)。
- **Outbound 反向連線通道（`/v1/upstream/outbound/{connect,poll,send}`）**：採 `Authorization: Bearer <agent_token>` 認證，支援單連線多工 WebSocket（`connect`）與代理受限環境自動降級之 HTTP Long-Poll（`poll`／`send`），僅承載極薄信封（`frameType`、`correlationId`、`payload`）與標準 A2A／Extension 負載。

### Agent 執行監控

管理台透過 `/v1/admin/monitoring` 的六支 GET 查即時負載、摘要、趨勢、任務清單、單筆歷程與異常提示。POST 匯出 CSV 會重新授權並寫入稽核。專案看外部服務結果，發布目標看任務結果，上游看每次嘗試。改派成功仍保留前次失敗。提示只供查閱，維持既有路由、費用與 Agent 契約。

統計期間含起點、不含終點。呼叫與委派依受理時間，完成數與回應時間依完成時間，嘗試數與改派率依派工時間，上游成功率與耗時依嘗試結束時間。跨界耗時保留全長，百分位取有效觀測值排序後的最近秩。連續失敗按結束時間、attemptId 依序計算，成功歸零，取消不增加失敗。容量觀測有缺口或重疊時不推估忙碌率。

Gateway 依工作區與使用專案授權，另查共用容量可見範圍。排程交易記錄事件，worker 或 all 非同步補登及彙總。先套用 Flyway 至 V5，再升 Gateway 與管理台。單區報表依工作區時區，跨區及未設定時採 Asia/Taipei。詳見[使用指南與權限](docs/requirements/agent-monitoring/spec.md)、[資料流與 API](docs/requirements/agent-monitoring/architecture.md)及[升級與回退](docs/requirements/agent-monitoring/plan.md)。

## 資料面與標準 A2A Extensions

依[協定決策](docs/adr/0015-standard-data-plane-and-control-plane-split.md)，消費端從探索結果選用以下入口：

| 入口 | 行為 |
| --- | --- |
| `cardUrl` | 取得已簽章 Agent Card，確認介面及 Extension |
| `a2aHttpUrl` | 加上 `/v1/message:send` 或 `/v1/message:stream`，以 `/v1/tasks/{taskId}` 追蹤 |
| `a2aJsonRpcUrl` | A2A v1.0 JSON-RPC 2.0 |
| `mcpUrl` | 專案層級 MCP Streamable HTTP，依 `tools/list` 的 schema 執行 `tools/call` |

資料面同時支援 Direct Agent 即時 SSE 轉發（`SendStreamingMessage`／`SubscribeToTask`）與標準多模態 Parts（`Text`、`File` URL/Raw、`Data`），並支援任務級 `rateLimitRps`、`maxConcurrency` 與四層預算配額（Workspace、母案、子案、Access Client + API Key）。

### A2A Extensions

- **下游**：
  - `https://corgi.internal/ext/receipt/v1`：Direct 與 Outbound 任務完成後皆簽發 JWS 執行回條，payload 以 `agentId` 標示執行的 Agent。消費端須保留 `data` 成果的 canonical JSON 原始位元組供[離線驗簽](contracts/a2a.md#離線驗證執行回條)。
  - `https://corgi.internal/ext/usage/v1`：消費端選用後，於 Task 附上最近一次執行的帳本紀錄。內容由 Agent 自行回報，Gateway 不驗證，也不在回條簽章範圍內。詳見[任務用量](contracts/a2a.md#任務用量-usagev1)。
  - `https://corgi.internal/ext/recovery/v1`：以原訊息鍵查回本地 Outbound 任務，別名暫停時仍可使用。詳見[按訊息鍵查件](contracts/a2a.md#按訊息鍵查件)。
  - `https://corgi.internal/ext/resources/v1`：記錄本次執行載入的 Skill 與 Harness 版本快照。
- **上游**（詳見 [ADR-0018](docs/adr/0018-upstream-a2a-extensions-and-mcp-bridge.md) 與[上游規格](docs/requirements/upstream-a2a-standardization/spec.md)）：
  - `https://corgi.internal/ext/agent-runtime/v1`：隨 Outbound `register`／`heartbeat` 同步至 Redis HA，宣告 `role`、`modelProfile`、`skills`、`maxSlots`、`availableSlots` 與本地 `crew[]`。
  - `https://corgi.internal/ext/manager-dispatch/v1`：讓 `AI Manager` 查詢同專案（含母案授權範圍）可用 Worker 花名冊（`dispatch.roster`），並帶入 `parentTaskId`、`targetAgentId`／`requiredSkills`／`preferredModel` 委派子任務（強制執行深層上限 `8` 與防循環檢查），維持 `parent_task_id` 譜系、`input-required` 釋放槽位等待補件，以及父任務取消時的級聯取消。
  - `https://corgi.internal/ext/usage/v1`：選填附掛於終態 Task／Artifact `metadata`，由 Gateway 與完成狀態在同一交易冪等記錄至 `billing_cost_ledger`，供任務級成本對帳並交付消費端。

## 任務狀態與固定行為

重建時以下行為須一致。部署可調的數值以 [gateway.env.example](deploy/gateway.env.example) 為準，括號內為預設值。

| 目前狀態 | 可轉入 |
| --- | --- |
| `submitted` | `working`、`failed`、`canceled`、`rejected` |
| `working` | `submitted`（租約到期重派）、`input-required`、`completed`、`failed`、`canceled`、`rejected` |
| `input-required` | `submitted`（收到補件）、`failed`、`canceled` |
| `completed`、`failed`、`canceled`、`rejected` | 終態，不再轉換 |

- **版本與代次**：每次轉態遞增任務版本，寫入時核對版本。每次領件產生新的 attemptId，舊代次的回報一律拒絕。
- **期限**：任務期限（30 分鐘）從受理起算，含排隊、重試和等待補件，到期即失敗。嘗試租約（3 分鐘）到期則重新排隊，兩者同時到期時以任務期限為準。回收程序每秒執行，每批最多 100 筆，先鎖任務再複查租約。
- **外連工作階段**：TTL 30 秒，心跳 10 秒，派工確認等候 2 秒，長輪詢 25 秒，WebSocket 單一訊息上限 8 MiB。
- **委派與掛載**：委派深度上限 8 層。每個 Agent 最多掛載 16 項資源，內容合計 256 KiB。
- **事件投遞**：事件與狀態變更寫在同一交易，只投遞給同專案、已啟用且訂閱該類型的端點。以 HMAC-SHA256 簽署「時間戳.內容」，輪替期間同時附新舊兩個簽章。2xx 以外視為失敗，不跟隨重新導向。重試間隔從 30 秒倍增至 1 小時，滿 24 小時停止。投遞至少一次，接收端以 `X-Gateway-Event-ID` 去重。
- **投遞併發**：worker 只領取當下有空可處理的筆數，一個緩慢端點只占用一個名額，其餘投遞照常進行。
- **登入**：管理工作階段 8 小時。15 分鐘內同帳號失敗 10 次或同來源失敗 50 次後回 429。

### 熱路徑的成本

重建時以下設計決定資料面的延遲。[TestHotPathCost](cmd/corgi-gateway/hot_path_test.go) 以實際 SQL 次數把關，超過上限即失敗。

- **認證一次**：Workspace 由 API Key 推得，每個請求只認證一次。讀取成果與串流期間另行複查授權。
- **路由一次**：同一請求的授權與路由結果交給後續送件沿用，限同一工作階段、動作、別名與任務。可用性只查目標別名，不列出整份目錄。
- **連線重用**：所有 Direct 呼叫共用一個連線池，每次建立連線時仍核對出站白名單。

| 操作 | SQL 次數上限 |
| --- | --- |
| 取得 Agent Card | 4 |
| 查詢任務 | 8 |
| Direct 送件 | 20 |
| Outbound 送件 | 25 |

## 程式與資料分工

HTTP 處理程式不寫 SQL，資料表前綴代表擁有者。跨領域寫入限於必須同交易完成的四處：資料面的 `store` 記錄直連任務、嘗試、成果與回條（`scheduler_`）、子專案授權（`identity_`）、覆核核准（`catalog_`），以及排程寫入監控事件（`monitoring_`）。

| 目錄 | 職責 | 資料表前綴 |
| --- | --- | --- |
| `cmd/corgi-gateway` | 讀設定、組裝四種模式、啟停背景工作 | 無 |
| `internal/controlplane` | REST 路由、契約驗證、管理工作階段 | 無 |
| `internal/dataplane`、`internal/protocol` | A2A 與 MCP 入口、限流 | 無 |
| `internal/connector` | 呼叫 Direct Agent、上游認證與共用連線池 | 無 |
| `internal/catalog`、`internal/registry`、`internal/cardmonitor` | 專案、上游、群組、發布、資源與 Agent Card | `catalog_` |
| `internal/identity` | 工作區、用戶端、Key、角色與登入 | `identity_` |
| `internal/governance` | 雙人覆核與稽核 | `governance_` |
| `internal/scheduler`（`dispatch`、`outbound`） | 任務、嘗試、委派、外連通道與回條 | `scheduler_` |
| `internal/artifact`、`internal/mount` | 成果讀寫與摘要驗證、派工時的技能與 Harness 全文 | 無 |
| `internal/billing` | 預算預留、結算與用量帳本 | `billing_` |
| `internal/events` | 交易式 outbox 與 Webhook | `events_` |
| `internal/monitoring` | 事件投影、容量、彙總、查詢與報表 | `monitoring_` |
| `internal/platform` | 設定、資料庫、Redis、HTTP、稽核與記錄 | 無 |

監控資料依 `events → facts → rollups` 單向產生，派工流程只寫事件。讀取流程依序為授權範圍、`reader` 取事實、`report` 篩選與計算。任務清單依時間排序且未篩選嘗試類條件時由資料庫分頁，其他條件讀完整期間後再排序。兩種路徑的結果與順序必須相同。

管理台的目錄、元件與頁面定義見[設計](DESIGN.md)。

## 工具鏈、開源框架整合與執行架構

- **執行檔**：
  - [corgi-gateway](cmd/corgi-gateway/main.go)：支援 `all`、`control-plane`、`data-plane`、`worker` 四種模式，均提供 `/healthz` 存活檢查與 `/readyz` 就緒檢查。`worker` 僅對外提供健康檢查。`control-plane` 模式同時初始化物件儲存、排程與帳務寫入以支援 Outbound 終態成果持久化與回條簽發。
  - [corgi-bridge](cmd/corgi-bridge/main.go)：單一輕量橋接工具，提供 `mcp`（stdio MCP Server，Token 嚴格隔離於 Bridge 行程內不暴露給 LLM）與 `a2a-proxy`（轉發至內網原生 A2A v1.0 端點）雙模式。
  - [corgi](cmd/corgi/README.zh-TW.md)：下游消費端 CLI（包裝 Go SDK 的 `discover`、`subproject`、`a2a`、`verify-receipt`）。
- **開源框架整合**：提供標準 [SKILL.md](skills/corgi-agent/SKILL.md)、[上游整合指南](docs/guides/upstream-agent-integration.md)，以及 [OpenCode](examples/upstream-opencode/README.zh-TW.md)、[Pi](examples/upstream-pi/README.zh-TW.md)、[Hermes](examples/upstream-hermes/README.zh-TW.md)、[Freehand](examples/upstream-freehand/README.zh-TW.md) 可執行範例。
- **持久化**：PostgreSQL HA 保存授權、統一上游目標（`catalog_upstream_agents`）、Agent 憑證（`scheduler_agent_credentials`）、任務譜系與帳本（`billing_cost_ledger`）；Redis HA 管理 `session:agent:*`、`runtime:agent:*`（均加上 `GATEWAY_REDIS_KEY_PREFIX`）、原子槽位扣減／釋放／比較刪除 Lua 腳本與即時事件頻道 `task:events:*`；MinIO 儲存共享成果。只有 Flyway 可執行 DDL，結構調整以 [V1](db/migrations/V1__baseline.sql) 之後的新版本檔疊加。

驗收須涵蓋[跨租戶拒絕](examples/subproject-provisioning/README.zh-TW.md)、[上游整合流程](docs/guides/upstream-agent-integration.md)、[多實例故障情境](docs/architecture/execution.md)與三語 SDK 契約測試。
