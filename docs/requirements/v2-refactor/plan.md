# Corgi v2 全面重構計畫：標準化 Data Plane、精簡 Control Plane、純地端 HA 與模組化拆分

> **核心鐵律（已確認 Q1–Q14）**
> 1. **零向下相容、零舊資料遷移／回填**：舊架構、舊端點、舊表、舊測試、舊範例與過時文件**直接刪除**，不保留相容層。
> 2. **Flyway 全面重整**：刪除現有 `V1`–`V18` 全部遷移檔，產出單一乾淨的 `db/migrations/V1__baseline.sql`。
> 3. **純地端 HA 優先**：消除所有單點（全域鎖、記憶體限流、本地磁碟、單連線通知、75s 強制斷線），底座標準化為 **PostgreSQL HA + Redis HA + S3 相容物件儲存（MinIO）**。
> 4. **兩面嚴格分離**：**Data Plane** 100% 收斂為標準 **A2A v1.0 + MCP**（僅 2 個官方 A2A Extension）；**Control Plane** 精簡為單一 OpenAPI SSOT 的獨立 REST API。
> 5. **收尾必達**：重構最後階段全面同步更新文件、三語 SDK／範例程式、整合測試與本機 HA 驗收套件。

---

## 1. 目標系統架構總覽

### 消費端標準呼叫生命週期（2 步驟取代原本 7 道關卡）

1. **步驟 1 — 透過 Control Plane REST API 探索可用 Agent**（無狀態、支援 `ETag` 快取）：
   - `GET /v1/projects/{projectIdOrSlug}/agents`（帶 `Authorization: Bearer <token>`）
   - 回傳該消費端在此專案下**已核准且啟用**的發布目標清單，每筆包含：`alias`、`kind`（`managed` / `remote` / `group`）、`status`（`available` / `paused`）、`agentCardUrl`、`a2aHttpUrl`、`a2aJsonRpcUrl`、`mcpUrl`、`businessContractSchema`。
2. **步驟 2 — 直接以標準 A2A v1.0 或 MCP 調度 Agent**：
   - 微服務直接使用社群標準 A2A SDK（Go / Java / Node / Python）向 `agentCardUrl` 或 `a2aHttpUrl` 執行 `message:send`、`message:stream`、`tasks/{id}`、`tasks/{id}:cancel`。
   - AI Agent 直接以標準 MCP Client 連向 `mcpUrl` 執行 `tools/list`、`tools/call`。
   - **完全廢除**私有 `POST /v1/handshake`、每 10 秒背景心跳 `/availability`、與執行期 `Manifest / Registration` 申請流程。

---

## 2. 精準刪減清單（Pruning Inventory）

| 類別 | 刪除項目 | 原因 |
| :--- | :--- | :--- |
| **業務污染** | `Rudy` 助理與 Sandbox（`cmd/rudy-sandbox-worker`、`internal/rudysandbox`、`internal/gateway/rudy*`、15 張 `gateway_rudy_*` 表、6 個 `examples/rudy-*`、`integration/rudy.sh`） | 特定產品功能污染通用 Gateway 核心 |
| **私有工作流** | `linear-runs`、`workflow-runs`（含 6 張資料表、`examples/linear-workflow`、`examples/workflow-pilot`） | Data Plane 收斂至 A2A，不在 Gateway 內建編排引擎 |
| **私有消費端協定** | `POST /v1/handshake`、`/registrations`、`/bindings`、`/availability`、`/retirements`、`/messages:send`（複數）、`/requirements/{name}/tasks/*`、`/tool-results`、`/receipt:verify`、`contracts/openapi-consumer-registration.json` | 改由唯讀探索 API + 標準 A2A v1.0 / MCP + 2 個 A2A Extension 取代 |
| **Go 內嵌模式** | 根目錄 `gateway.go` 的 50+ 內部型別匯出與 `examples/embedded` | 解除內部模組重構耦合，專注獨立 HA 服務 |
| **重量級三語私有 SDK** | `sdks/go`、`sdks/java`、`sdks/node` 現有 2.1 萬行私有實作（含 JNA、Manifest 檔案解析器、背景心跳器） | 改為 OpenAPI 自動生成 Control Plane Client + 標準 A2A/MCP SDK |
| **過時原型與歷史規格** | `docs/design/agent-platform/` 靜態 HTML 原型；歷史需求目錄（`admin-workbench`、`single-track`、`consumer-registration`、`project-availability`、`enterprise-agent-gateway`、`rudy-assistant` 等）；過時 ADR（`0008`、`0011`、`0012`） | 消除文件矛盾與雙重維護成本 |
| **舊資料庫遷移** | `db/migrations/V1__baseline.sql` ～ `V18__*.sql` 全數刪除 | 重新整併為單一乾淨 `V1__baseline.sql` |

---

## 3. Data Plane 規格：100% A2A v1.0 + MCP + 最小化 Extension

### 3.1 標準入口路由（保留部署前綴）

- **A2A Agent Card**：`GET /v1/projects/{projectId}/agents/{alias}/.well-known/agent-card.json`（含 JWS 簽章與支援的 Extension URI 清單）
- **A2A Extended Card（依認證權限）**：`GET /v1/projects/{projectId}/agents/{alias}/http/v1/card`
- **A2A HTTP+JSON 基底**：`/v1/projects/{projectId}/agents/{alias}/http`
  - `POST /v1/message:send`、`POST /v1/message:stream`（SSE）
  - `GET /v1/tasks/{taskId}`、`GET /v1/tasks`、`POST /v1/tasks/{taskId}:cancel`、`POST /v1/tasks/{taskId}:subscribe`
  - `POST/GET/DELETE /v1/tasks/{taskId}/pushNotificationConfigs`
- **A2A JSON-RPC 2.0**：`POST /v1/projects/{projectId}/agents/{alias}/a2a`
- **MCP Streamable HTTP**：`/v1/projects/{projectId}/mcp`（`tools/list`、`tools/call` 與 MCP Tasks 擴充）
- **Artifact 安全下載**：`GET /artifacts/download?project=...&task=...&artifact=...&part=...&expires=...&sig=...`（底層由 S3/MinIO 提供預簽或串流代理）

### 3.2 兩個最小化 A2A v1.0 Extensions

在 Agent Card 的 `capabilities.extensions` 宣告，消費端透過 `A2A-Extensions` Header 選擇性啟用，資料附掛於 A2A Task / Artifact 標準 `metadata` 欄位：

1. **執行回條 Extension**：`https://corgi.internal/ext/receipt/v1`（含 `receiptId`、`taskId`、`attemptId`、`nodeId`、`outputSha256`、`issuedAt`、`jws`，消費端透過 `GET /v1/.well-known/jwks.json` 離線驗簽）。
2. **生效資源版本快照 Extension**：`https://corgi.internal/ext/resources/v1`（紀錄該次任務實際載入的 Skill / Harness 固定版本清單）。

> **消費端工具（Consumer Tool）**：廢除私有 `tool-results` 端點，統一由消費端暴露標準 **MCP Server**，或透過 A2A 原生 `TASK_STATE_INPUT_REQUIRED` 補件流程。

---

## 4. Control Plane 精簡 REST API 設計

- **單一規格檔**：只保留一份 `contracts/openapi-v1.json`（OpenAPI 3.1）作為唯一事實來源（SSOT）。
- **命名統一**：所有 JSON 欄位與路徑參數統一 **`camelCase`**，所有操作皆標註規範的英文 `tags`。
- **錯誤模型統一**：全面採用 **RFC 9457 Problem Details**（`application/problem+json`），刪除現有 22 個碎片化 Error schema。
- **三大端點分群**：
  1. **Consumer Discovery（唯讀）**：`GET /v1/projects/{projectIdOrSlug}/agents`（支援 ETag）、`GET /v1/projects/{projectIdOrSlug}/agents/{alias}`、`GET /v1/.well-known/jwks.json`。
  2. **Tenant / Subproject Provisioning**：`GET / POST /v1/projects/{projectId}/subprojects`、`GET / PATCH /v1/projects/{projectId}/subprojects/{subprojectId}`、`POST .../archive`。
  3. **Admin Governance（`/v1/admin/...`）**：Auth/LDAP/OAuth、Workspace/Project/Subproject/Transfer、Access Client/API Key 輪替與全數撤權、Remote/Managed Agent/Group、Skill/Harness 政策、雙人覆核發布與啟停、Node/Provider/預算對帳、Event Subscriptions 與稽核日誌。

---

## 5. 純地端 HA 高可用架構設計

| 現有單點／瓶頸 | HA 重構目標設計 |
| :--- | :--- |
| **全域單一 `pg_advisory_xact_lock(741409, 1)`** | **徹底移除**。唯讀請求無鎖；寫入改採短交易 + 樂觀鎖；排程領件改用 **`SELECT ... FOR UPDATE SKIP LOCKED`**。 |
| **HTTP 請求內聯 `op.expire()` 全庫掃描** | **移出請求路徑**，改由 `--mode=worker` 背景服務分批（上限 100 筆）定時非同步回收。 |
| **PostgreSQL 單點與舊驅動 `lib/pq`** | 升級至 **`jackc/pgx/v5`**（`pgxpool`），支援 **PgBouncer Transaction Pooling** 與 **Patroni 主從 HA**，強制設定 `MaxConnLifetime` 與 `MaxConnIdleTime`。 |
| **記憶體 `keyRateLimiter`** | 改由 **Redis HA（Sentinel / Cluster）** Lua 原子限流器，支援動態擴縮容。 |
| **單一 `pq.Listener` 驚群效應** | Outbound Session 註冊表與即時喚醒改由 **Redis HA**（TTL 心跳鍵 + 精準 Pub/Sub + 重連 Jitter）。 |
| **本地磁碟 `GATEWAY_ARTIFACT_DIR`** | HA 模式強制使用 **S3 相容物件儲存（MinIO 叢集）**。 |
| **全域 `WriteTimeout: 75s`** | 移除全域硬限制；短 API 用 `http.ResponseController.SetWriteDeadline` 套用 30s，SSE 與長 LLM 端點依設定放寬（300s–3600s）並加心跳。 |
| **Event Webhook 卡 DB Tx + SSRF** | 改採 **Transactional Outbox** + 獨立 Worker Pool（離開 DB Tx 後發送 HTTP）；全系統出口 HTTP Client 強制共用 **`SafeDialContext`**（封鎖 RFC 1918 / Loopback / Link-Local / CGNAT `100.64.0.0/10` / RFC 2544 `198.18.0.0/15`）。 |
| **純文字 `log.Printf` 與手刻 OTLP** | 全面導入 **`log/slog`**（JSON 結構化日誌）與官方 **OpenTelemetry Go SDK**（支援 W3C `traceparent`）。 |

---

## 6. Modular Monolith 模組拆分藍圖

```text
cmd/
├── corgi-gateway/          # 統一主程式，支援 --mode=all | control-plane | data-plane | worker
├── corgi-node/             # 地端受管執行節點
├── corgi-worker-mcp/       # 外部 Agent 領件用 MCP Bridge（核心抽離至 runtime/workermcp）
└── corgi-cli/              # 維運與消費端 CLI

internal/
├── platform/{config,database,redis,httpkit,crypto,telemetry}
├── identity/               # Workspace、Access Client、API Key、LDAP、OAuth、RBAC
├── catalog/                # Project、Subproject、Agent、Group、Skill/Harness、發布別名與唯讀探索
├── governance/             # 雙人覆核、啟停／退役、稽核日誌
├── billing/                # Provider、Model Proxy、四層預算預留／對帳、成本報表
├── scheduler/              # 任務狀態機、SKIP LOCKED 領件、Node/Outbound Session (Redis)、過期回收
├── artifact/               # S3/MinIO 共享成果儲存與簽章下載
├── events/                 # Event Subscription、Transactional Outbox 與非同步 Webhook Worker
├── dataplane/{a2a,mcp}     # 標準 A2A v1.0 (+ Extensions) 與 MCP Streamable HTTP
└── controlplane/           # 精簡 Control Plane HTTP 路由層
```

> 強制規則：重構完成後完全刪除 `internal/gateway/`；跨領域嚴禁循環依賴或直接存取他模組資料表；HTTP 適配層不直接撰寫 SQL。

---

## 7. 資料庫 Schema 整併（單一 `db/migrations/V1__baseline.sql`）

- 刪除既有 `V1`–`V18`（179 張表、323 個 `ALTER TABLE`）。
- 重建單一乾淨 `db/migrations/V1__baseline.sql`（精簡至約 55–65 張核心表，零 `ALTER TABLE` 補丁），分為 `identity_*`、`catalog_*`、`governance_*`、`billing_*`、`scheduler_*`、`events_*`。
- 補齊熱路徑部分索引（如 `scheduler_tasks(status, project_id, created_at) WHERE status IN ('submitted', 'working')`），排程過濾條件正規化或建立 GIN 索引。

---

## 8. 分階段派工任務樹（Wave 0 ～ Wave 6）

### Wave 0：契約 SSOT、資料庫 V1 與基礎設施底座
- **T0.1** 合併精簡單一 `contracts/openapi-v1.json`（`camelCase` + RFC 9457），刪除 `openapi-consumer-registration.json`。
- **T0.2** 刪除舊 `V1`–`V18`，重建乾淨 `db/migrations/V1__baseline.sql` 並通過空庫 `flyway migrate && validate`。
- **T0.3** 建置 `internal/platform/*`（`pgx/v5`、Redis HA、`SafeDialContext`、RFC 9457、Ed25519 JWS/JWKS、`log/slog`、OTel SDK）。

### Wave 1：核心領域模組拆分（`[可並行]`）
- **T1.1** `internal/identity`（含 LDAP/OAuth/API Key/CSRF 與 `X-Forwarded-Proto` 修正）
- **T1.2** `internal/catalog` + `internal/governance`（含唯讀探索 ETag 與雙人覆核）
- **T1.3** `internal/billing` + `internal/artifact`（S3/MinIO）
- **T1.4** `internal/events`（Transactional Outbox + 非同步 Webhook Worker + SSRF 防護）

### Wave 2：HA 排程引擎與地端受管節點
- **T2.1** `internal/scheduler`（移除全域鎖、`SKIP LOCKED` 領件、Redis Outbound Session 路由、背景過期回收 Worker）。
- **T2.2** 重構 `cmd/corgi-node` 與 `cmd/corgi-worker-mcp`（核心抽離至 `runtime/workermcp` 並補齊測試）。

### Wave 3：Data Plane 與 Control Plane 接線（`[可並行]`）
- **T3.1** `internal/dataplane/a2a`（A2A v1.0 + `receipt/v1`、`resources/v1` Extensions）與 `internal/dataplane/mcp`。
- **T3.2** `internal/controlplane` 與 `cmd/corgi-gateway`（`--mode` 角色啟動）；徹底刪除 `internal/gateway/`、`gateway.go`、Rudy、linear/workflow。

### Wave 4：三語薄層 SDK 與 `ui/admin` 翻新（`[可並行]`）
- **T4.1** 重寫 `sdks/go`、`sdks/java`、`sdks/node`（OpenAPI 生成探索／控制面 Client + 標準 A2A/MCP SDK 薄層整合 + 離線 JWS 驗簽，移除 JNA 與 monorepo 相對路徑耦合）。
- **T4.2** `ui/admin` 導入 OpenAPI TypeScript codegen、移除已刪除頁面與 `docs/design/agent-platform/` 原型、修正靜態目錄列表與 `AdminBasePath` 雙重掛載。

### Wave 5：純地端容器化、HA 編排與壓測驗收
- **T5.1** 撰寫多階段 `Dockerfile`、更新 `deploy/build.sh` 與 `deploy/release.sh`（移除硬編碼 V18）、建立 `deploy/ha/docker-compose.yml`（2+ Gateway + LB + PG + Redis + MinIO）與 CI workflow。
- **T5.2** 撰寫並執行自動化 HA 驗收套件（跨實例並發領件、單機斷線故障轉移、>90s SSE/LLM 不斷線、Redis 限流、SSRF 與跨租戶安全隔離）。

### Wave 6：文件、範例程式與測試程式全面更新（收尾必達）
- **T6.1** 全面更新 `README.md`、`AGENTS.md`、`SPEC.md`、`GLOSSARY.md`、`docs/guides/*`、`deploy/README.md`，刪除過時需求目錄與舊 ADR（`0008`、`0011`、`0012`）。
- **T6.2** 刪除過時範例，重寫 4 個可執行標準範例（三語 REST 探索 $\rightarrow$ A2A 呼叫、AI Agent MCP 呼叫、多租戶 Subproject + A2A、地端受管 Node 接入）。
- **T6.3** 清理 `integration/` 與 `contracts/` 歷史碎片測試，依領域與 HA 場景重組，將原 8 個零測試 package 歸零，全庫 `go test -race ./...` + 三語 SDK + HA 驗收全部通過。
