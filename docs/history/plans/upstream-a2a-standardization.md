# 上游 Agent 標準化：分批實作計畫與分工任務

> 歷史參考，不是現行契約。見[說明](../README.md)。

本計畫對應 [規格書](../../requirements/upstream-a2a-standardization/spec.md) 與 [架構流程圖](../../requirements/upstream-a2a-standardization/architecture.md)，採 **Wave 0 ～ Wave 6** 分批交付。所有任務嚴格遵守 [AGENTS.md](../../../AGENTS.md) 的程式碼規模紅線（單檔目標 ≤ 400 行、軟上限 500 行、硬上限 800 行；HTTP/WS 層不寫 SQL；跨領域零循環依賴）與**下游消費端零破壞原則**。

---

## 分批交付里程碑總覽

| 波次 | 主題 | 交付物與可驗證成果 | 可並行分工 |
| :--- | :--- | :--- | :--- |
| **Wave 0** | 契約 SSOT、Flyway V1 清理與舊碼拆除 | 乾淨 OpenAPI 3.1、Flyway V1 基線遷移通過、移除 LLM Proxy 與舊 Node/Connector 死碼 | 循序（全庫地基） |
| **Wave 1** | 上游領域模型、安全底座與配額轉型 | `Upstream Agent` 儲存與認證、版本化金鑰輪替、SSRF Allowlist、任務級四層配額與 `usage/v1` 對帳 | 3 條線並行 |
| **Wave 2** | Direct Agent 強化與 Outbound Hub 引擎 | Direct A2A 認證＋SSE 串流＋多模態 Part；Outbound WS/Long-Poll Hub＋`agent-runtime/v1`＋Redis HA 槽位 | 2 條線並行 |
| **Wave 3** | 工頭調度（`manager-dispatch/v1`）與控制面 API 接線 | 工班花名冊查詢、依 Skill/Model 委派子任務、`parentTaskId` 譜系、完整 `/v1/admin/upstream-agents*` 接線 | 2 條線並行 |
| **Wave 4** | 單一 `corgi-bridge`（MCP + A2A Proxy）與標準 Skill | `cmd/corgi-bridge` 雙模式執行檔、`skills/corgi-agent/SKILL.md`、Token 隔離驗證 | 2 條線並行 |
| **Wave 5** | 管理台 UI（`ui/admin`）重整與開源框架範例 | 移除 Provider 頁、上游 Agent／憑證／探測專屬 UI、`form.tsx` 修復；OpenCode/Pi/Hermes/Freehand 範例 | 2 條線並行 |
| **Wave 6** | 全庫整合驗收、下游零破壞回歸與文件收尾 | 4 大測試接縫全綠、三語消費端 SDK 零破壞回歸、HA 斷線恢復測試、`SPEC.md` 與操作文件同步 | 循序收尾 |

---

## 詳細分工任務樹（Work Packages）

### Wave 0：契約 SSOT、資料庫基線與舊碼拆除（地基）
- **W0.1 刪除 LLM Proxy 與舊私有執行期死碼**
  - 移除 `cmd/corgi-gateway/model.go`、`internal/modelmeter/`、`cmd/corgi-node/`、`cmd/connector/`、`cmd/corgi-worker-mcp/` 與 `runtime/` 內舊私有 Session／Direct Model 程式。
  - 清理 `SPEC.md`、`contracts/` 與 `examples/` 中指向舊 LLM Provider 與舊節點協定的過時引用。
- **W0.2 更新唯一契約 `contracts/openapi-v1.json`**
  - 移除所有 `/v1/admin/providers*` 端點與 LLM Provider／Model／Price／Fallback Schema。
  - 定義 `/v1/admin/upstream-agents*`（CRUD、即時 AgentCard 探測 `POST .../probe`、憑證清單／核發／輪替／撤銷）與 Outbound 連線契約；執行 `go generate ./internal/controlplane`。
- **W0.3 整併單一 `db/migrations/V1__baseline.sql`**
  - 移除 `billing_model_providers`、`billing_provider_models`、`billing_model_routes`。
  - 整併上游 Agent 表（`catalog_upstream_agents`、`catalog_upstream_agent_versions`、`scheduler_agent_credentials`）並於 `scheduler_tasks` 補上可空 `parent_task_id` 與索引。
  - 驗證：空庫執行 `scripts/flyway.sh migrate && scripts/flyway.sh validate` 全綠。

### Wave 1：核心底座與領域重整（`[可 3 線並行]`）
- **W1.1 安全底座（`internal/platform/crypto` + `internal/platform/httpkit`）**
  - 實作 `v<N>:<ciphertext>` 版本化 AES-256-GCM 加密與多金鑰解密輪替（`GATEWAY_ENCRYPTION_KEYS`）。
  - 擴充 `SafeDialContext` 支援 `GATEWAY_UPSTREAM_ALLOWLIST`（CIDR／精確 Hostname），預設仍嚴格封鎖未放行私網。
  - 單元測試覆蓋輪替解密、私網封鎖、Allowlist 放行與 DNS rebinding 防護。
- **W1.2 上游目錄與憑證儲存（`internal/catalog` + `internal/scheduler`）**
  - 實作 `Upstream Agent`（`direct` / `outbound`、`manager` / `worker`）儲存、雙人覆核發布接線、憑證核發／輪替／撤銷與雜湊驗證。
  - 維持唯讀探索 API `kind` 欄位對下游的向下相容映射（`outbound -> managed`、`direct -> remote`）。
- **W1.3 任務級四層配額與 `usage/v1` 對帳（`internal/billing`）**
  - 移除 `models.go` 的 Provider/Model/Route 程式碼，精簡為任務層級四層配額／預算預留與釋放。
  - 新增 `usage/v1` A2A Extension 解析與選填對帳寫入 `billing_cost_ledger`。

### Wave 2：上游調度雙引擎（`[可 2 線並行]`）
- **W2.1 Direct Agent 強化（`internal/connector/a2a` + `internal/dataplane/a2a`）**
  - 實作上游驗證注入（Bearer、自訂 API Key Header、OAuth2 Client Credentials 含 Token 快取與重試）。
  - 實作上游 A2A `SendStreamingMessage`／`SubscribeToTask` 即時 SSE 轉發（取代 1 秒輪詢），放寬支援標準 Text／File／Data Parts。
  - 確保 Direct Agent 完成任務亦簽發標準 `Execution Receipt`（`receipt/v1`）。
- **W2.2 Outbound Agent Hub（`internal/scheduler/outbound`）**
  - 實作 WebSocket 雙向反向通道與 HTTP Long-Poll 降級端點（拆分為獨立小檔：`hub.go`、`ws.go`、`longpoll.go`、`protocol.go`，皆 ≤ 400 行）。
  - 實作連線註冊（驗證標準 A2A AgentCard + `agent-runtime/v1`）、心跳更新 Redis HA 路由與即時槽位（`maxSlots`、`availableSlots`、`crew`）、標準 A2A 任務下發／串流事件轉發／取消與斷線重連回收。

### Wave 3：工頭調度擴充與控制面完整接線（`[可 2 線並行]`）
- **W3.1 工頭調度引擎（`internal/scheduler/dispatch` + `internal/dataplane/a2a`）**
  - 實作 `manager-dispatch/v1`：即時查詢同 **Project** 已核准且在線的 **Worker Agent** 花名冊（含即時槽位、Skills、`modelProfile`）。
  - 實作子任務委派路由：支援明確 `targetAgentId` 或依 `requiredSkills` + `preferredModel` 自動選派，寫入 `parent_task_id`、扣減槽位、核對配額並防止循環委派（防死鎖深度上限）。
  - 支援子任務與父任務的 A2A `input-required` 傳遞與取消級聯。
- **W3.2 Control Plane Admin API 全數接線（`internal/controlplane` + `cmd/corgi-gateway`）**
  - 接線所有 `/v1/admin/upstream-agents*` 操作（CRUD、即時 `probe` 遠端 AgentCard、憑證 CRUD／輪替／撤銷），消除未接線 403/503 殘留。
  - 撰寫 Seam 2 & Seam 3 端到端契約測試。

### Wave 4：單一 `corgi-bridge` 與標準 Skill（`[可 2 線並行]`）
- **W4.1 `cmd/corgi-bridge` 實作（拆分為 `transport`、`mcpserver`、`a2aproxy` 乾淨小檔）**
  - `transport`：Token 驗證、WebSocket 連線與自動重連、HTTP Long-Poll 降級、A2A AgentCard + `agent-runtime/v1` 註冊與心跳。
  - `mcp` 模式：暴露標準 MCP Tools（`corgi_wait_task`、`corgi_report_progress`、`corgi_request_input`、`corgi_complete_task`、`corgi_list_workers`、`corgi_delegate_task`），嚴格隔離 Token 不洩漏至工具輸入輸出。
  - `a2a-proxy` 模式：將反向通道的標準 A2A 請求轉發至本機／內網 A2A v1.0 HTTP Server 並回傳 SSE。
- **W4.2 標準 Skill 套件（`skills/corgi-agent/SKILL.md`）**
  - 撰寫標準開源 Agent 可直接載入的 `SKILL.md`（涵蓋 Worker 接單回報流程、AI Manager 工頭查詢工班與派工策略、遇到不確定時觸發 `input-required` 補件規範）。

### Wave 5：管理台 UI 翻新與開源框架範例（`[可 2 線並行]`）
- **W5.1 管理台 UI 重整（`ui/admin`）**
  - 移除供應商 Provider 頁面與所有 LLM 模型／費率表單；重新生成 OpenAPI TypeScript 型別。
  - 修復 `ui/admin/src/form.tsx`：支援 OpenAPI 3.1 陣列型別（`["boolean", "null"]`）與顯式清空選填欄位。
  - 建立模組化上游管理元件（每檔 ≤ 400 行）：
    - `UpstreamAgentsPage`（統一清單、連線模式／角色／即時狀態／心跳／槽位 Badge）
    - `UpstreamAgentDetail`（基本設定、Direct AgentCard 即時探測預覽、即時工班與槽位檢視）
    - `AgentCredentialsTab`（憑證清單、核發／輪替／撤銷、一次性 Token 獨立卡片＋複製按鈕＋MCP/Skill 接入片段）
    - 跨資源下拉選擇器（Agent Group 成員選擇、專案選擇）。
- **W5.2 四大開源框架整合範例（`examples/`）**
  - 新增並驗證 4 套開源框架設定與啟動範例 + 1 份通用指南：
    - `examples/upstream-opencode/`（OpenCode + `corgi-bridge mcp` + `SKILL.md`）
    - `examples/upstream-pi/`（Pi + MCP/Skill 接入）
    - `examples/upstream-hermes/`（Hermes + MCP/Skill 接入）
    - `examples/upstream-freehand/`（Freehand + MCP/A2A 接入）
    - `docs/guides/upstream-agent-integration.md`（通用開源框架接入與工頭／工班部署指南）

### Wave 6：全庫驗收、下游零破壞回歸與文件收尾
- **W6.1 四大測試接縫與全庫回歸**
  - `go test -race ./...` 與 `go test -race ./contracts/...` 全綠。
  - 執行三語消費端 SDK（Go / Java / Node.js）測試，確認零破壞。
  - 執行 `ui/admin` 型別檢查、建置與瀏覽器實測（含無殘留 Provider 頁、憑證核發複製、探測 AgentCard、表單布林與清空修復）。
- **W6.2 規模紅線稽核與文件同步**
  - 掃描本次新增與修改檔案行數，確認無違反 `AGENTS.md` 規模紅線。
  - 同步更新 [SPEC.md](../../../SPEC.md)、[README.md](../../../README.zh-TW.md) 與 [execution.md](../../architecture/execution.md)，交付測試通過／略過／待實機驗收清單。

---

## 開始 Wave 0 前的確認清單

- [x] 領域術語已更新至 [GLOSSARY.md](../../../GLOSSARY.md)
- [x] 架構決策已記錄至 [ADR-0017](../../adr/0017-pure-agent-gateway-no-llm-proxy.md) 與 [ADR-0018](../../adr/0018-upstream-a2a-extensions-and-mcp-bridge.md)
- [x] 程式規模與品質紅線已寫入 [AGENTS.md](../../../AGENTS.md)
- [ ] 使用者確認 [spec.md](../../requirements/upstream-a2a-standardization/spec.md) 中的 **4 個測試接縫（Test Seams）** 與分波次計畫後，正式啟動 **Wave 0**
