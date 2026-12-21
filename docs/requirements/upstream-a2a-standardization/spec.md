# 上游 Agent 標準化與純粹 Agent Gateway 規格書

> 領域術語依循 [GLOSSARY.md](../../../GLOSSARY.md)；架構決策依循 [ADR-0015](../../adr/0015-standard-data-plane-and-control-plane-split.md)、[ADR-0017](../../adr/0017-pure-agent-gateway-no-llm-proxy.md) 與 [ADR-0018](../../adr/0018-upstream-a2a-extensions-and-mcp-bridge.md)。

## Problem Statement

Corgi 下游消費端已完成收斂，全面採用標準 **A2A v1.0** 與 **MCP** 進行任務委派與探索；但上游側仍存在嚴重的架構分裂、私有協定負擔與實作缺口：

1. **職責重疊與死碼累積**：Corgi 同時試圖充當 LLM Proxy 與自研受管 Agent Runtime，但企業已有獨立的 LLM Gateway，且現行 LLM Provider 管理 API 全部未接線、單次 Model Proxy 鎖死多輪工具呼叫、錯誤處理與內網連線皆受阻。
2. **上游 Agent 協定分裂且漂移**：`Managed Agent`／`Node`／`Connector`／`mcp_manager` 使用多套彼此不相容的私有協定（`/register`、`/claim`、`/finish`、`corgi.session.v1`、`/tool-grants`、`/v1/connectors/*`），導致節點端與 Gateway 端漂移無法互通；而既有的直連型遠端 Agent 則缺少上游認證、即時 A2A SSE 串流與內網放行能力。
3. **開源 Agent 框架難以低成本接入**：企業團隊希望直接採用 OpenCode、Pi、Hermes、Freehand 等開源 Agent 框架（直連既有 LLM Gateway）來提供 **AI Manager**（工頭）與 **Worker Agent**（工班），但目前缺乏標準化的 MCP／Skill 橋接工具與工頭調度擴充能力。
4. **管理台 UI 與實際領域脫節**：管理台仍暴露未接線的 LLM 供應商與費率表單、將查詢包裝成 raw JSON 確認彈窗、缺少憑證管理與即時狀態視覺化，且存在 OpenAPI 3.1 布林聯合型別與清空欄位缺陷。

## Solution

將 Corgi 收斂為**純粹的企業級 Agent Gateway**，徹底移除 LLM Provider／Model Proxy 與自研 Agent Runtime，並將上游執行面全面標準化為 **A2A v1.0 + 3 個上游 A2A Extensions + 單一 `Corgi Bridge`（MCP／Skill）**：

- 所有上游執行目標統一抽象為 **Upstream Agent**，僅區分 **Direct Agent**（Gateway 主動連入標準 A2A Endpoint）與 **Outbound Agent**（外部開源框架持 Token 主動建立反向長連線）。
- 透過 `agent-runtime/v1`、`manager-dispatch/v1`、`usage/v1` 三個 **A2A Extension** 承載角色（`AI Manager`／`Worker Agent`）、Skill、自報外部 LLM 模型配置、即時可用工班槽位、工頭條件派工與選填用量對帳，同時為未來 AI Workflow 編輯與 Human-in-the-Loop（`input-required`）預留一致底座。
- 提供開箱即用的 **Corgi Bridge**（支援 `mcp` 與 `a2a-proxy` 模式）、標準 `SKILL.md` 與四大開源框架（OpenCode、Pi、Hermes、Freehand）可執行範例，並重整管理台 UI 為專注於外部 Agent 與憑證治理的專屬工作流。
- 嚴格維持**下游消費端零破壞**：既有消費端探索 API、Data Plane A2A v1.0／MCP URL、**Execution Receipt** 離線驗簽與三語 SDK 維持完全相容。

## User Stories

### 一、純粹 Agent Gateway 與職責邊界

1. As a platform administrator, I want all LLM Provider, Model Catalog, Model Route, and Model Pricing endpoints and UI pages removed from Corgi, so that all LLM credentials and inference governance stay centralized in our enterprise LLM Gateway without dual maintenance.
2. As a workspace administrator, I want every **Upstream Agent** to connect directly to our enterprise LLM Gateway on its own, so that Corgi never handles or proxies raw LLM API keys.
3. As a platform operator, I want Corgi to enforce task-level rate limits, concurrency limits, and four-layer budget/quota policies (Workspace, Parent Project, Subproject, Access Client + API Key), so that runaway agent usage is still bounded at the gateway layer even without proxying LLM tokens.
4. As a finance or operations reviewer, I want **Upstream Agents** to optionally report token/cost summaries via the `usage/v1` **A2A Extension**, so that Corgi can record task-level reconciliation entries in its cost ledger without intercepting LLM traffic.

### 二、統一上游 Agent 模型與直連型（Direct Agent）

5. As a project administrator, I want to register a **Direct Agent** with its standard A2A v1.0 endpoint URL and probe/preview its live AgentCard in the Admin UI before submitting for **Dual Review**, so that misconfigured endpoints are caught early.
6. As a project administrator, I want to configure upstream authentication for a **Direct Agent** using Bearer Token, custom API Key header, or OAuth2 Client Credentials, so that enterprise internal A2A services are properly protected.
7. As a security engineer, I want stored upstream credentials encrypted with versioned keys (`keyVersion:ciphertext`), so that we can rotate the gateway encryption key with zero downtime.
8. As an infrastructure operator, I want to configure a deployment-level SSRF allowlist of private CIDRs or hostnames while keeping default-deny SSRF protection for everything else, so that Corgi can reach on-premises internal **Direct Agents** safely without opening arbitrary internal network scanning.
9. As a **Consumer**, I want tasks dispatched to a **Direct Agent** to stream real-time updates via upstream A2A SSE (`SendStreamingMessage` / `SubscribeToTask`) instead of 1-second polling, so that latency and upstream load are dramatically reduced.
10. As a **Consumer**, I want **Direct Agents** to support standard A2A text, file, and structured data parts (not only `Data` parts), so that multimodal and conversational tasks work seamlessly.
11. As a **Consumer**, I want completed tasks executed by any **Upstream Agent** (Direct or Outbound) to produce a verifiable **Execution Receipt** (`receipt/v1`), so that downstream auditability is uniform regardless of upstream connection mode.

### 三、外連型（Outbound Agent）與標準化反向連線

12. As a project administrator, I want to register an **Outbound Agent** and issue a scoped, revocable, rotatable agent token, so that external open-source agents behind NAT or firewalls can securely connect into Corgi.
13. As an **Outbound Agent** operator, I want to connect to Corgi using a single authenticated WebSocket channel (with automatic HTTP Long-Poll fallback in strict proxy environments), so that no inbound firewall ports need to be opened on my host.
14. As an **Outbound Agent**, I want to register my capabilities on connect by sending a standard A2A AgentCard enriched with the `agent-runtime/v1` **A2A Extension** (declaring role, skills, self-reported `modelProfile`, `maxSlots`, `availableSlots`, and optional local `crew`), so that I do not have to implement proprietary registration payloads.
15. As a gateway operator, I want task dispatch, streaming status/artifact updates, `input-required` follow-ups, and cancellations over the outbound channel to carry standard A2A v1.0 messages, so that Direct and Outbound agents share one unified scheduling and streaming engine.
16. As a gateway operator, I want disconnected **Outbound Agents** to seamlessly reconnect across HA gateway replicas via Redis session state, with uncompleted attempts automatically reaped and transitioned cleanly upon lease expiry, so that single-node crashes do not strand tasks.

### 四、工頭（AI Manager）與工班（Worker Agent）調度擴充

17. As a **Worker Agent** (e.g., a specialist coding, writing, or review agent), I want to declare my specialized skills, external LLM `modelProfile`, and live available concurrency slots via `agent-runtime/v1`, so that both administrators and **AI Managers** know my real-time capacity and specialty.
18. As an **AI Manager** (foreman agent), I want to query the live roster of approved, online **Worker Agents** in my **Project** (including their skills, `modelProfile`, and `availableSlots`) via the `manager-dispatch/v1` **A2A Extension**, so that I can decide how to break down and assign work.
19. As an **AI Manager**, I want to dispatch sub-tasks to specific **Worker Agents** or by capability constraints (`requiredSkills`, `preferredModel`) via standard A2A `SendMessage` / `SendStreamingMessage` carrying `manager-dispatch/v1` metadata (`parentTaskId`), so that Corgi enforces project authorization, quota checks, concurrency slots, and sub-task audit lineage.
20. As an **AI Manager** that manages its own local pool of workers inside an open-source framework, I want to advertise my local `crew` roster (`name`, `skills`, `modelProfile`, `maxSlots`, `availableSlots`) via `agent-runtime/v1`, so that Corgi's Admin UI and scheduler have visibility into my real worker capacity and models.
21. As a platform architect, I want parent-child task lineage (`parentTaskId`) and standard A2A `input-required` state transitions preserved across **AI Manager** and **Worker Agent** delegations, so that a future AI Workflow editor with Human-in-the-Loop approval can be layered on top without breaking the upstream protocol.

### 五、開源框架橋接（Corgi Bridge、MCP Server、Skill 與範例）

22. As a developer using OpenCode, Pi, Hermes, or Freehand, I want a single lightweight **Corgi Bridge** binary (`mcp` mode) plus a standard `SKILL.md`, so that my open-source agent can connect to Corgi as an **AI Manager** or **Worker Agent** with zero framework source modifications.
23. As a security engineer, I want the **Corgi Bridge** to hold the Corgi agent token strictly inside the bridge process and never expose it to the LLM prompt or tool context, so that prompt injection cannot exfiltrate gateway credentials.
24. As an open-source agent developer using **Corgi Bridge** in `mcp` mode, I want clean MCP tools (`corgi_wait_task`, `corgi_report_progress`, `corgi_request_input`, `corgi_complete_task`, and for managers `corgi_list_workers`, `corgi_delegate_task`), so that the agent can participate in full A2A task lifecycles and foreman crew dispatch natively.
25. As a developer running a native A2A v1.0 server behind a corporate firewall, I want **Corgi Bridge** in `a2a-proxy` mode to tunnel standard A2A traffic from Corgi to my local A2A HTTP endpoint over the authenticated outbound channel, so that I do not have to write any reverse-connect code.
26. As an adopting team, I want runnable, documented integration examples in the repository for OpenCode, Pi, Hermes, and Freehand (plus a generic MCP/A2A guide), so that we can onboard any of these frameworks within minutes.

### 六、管理台 UI 重整

27. As an administrator, I want the Admin UI to present a unified **Upstream Agent** workspace showing connection mode (`direct` / `outbound`), role (`manager` / `worker`), live online/busy/offline status badges, heartbeat freshness, `modelProfile`, and available worker slots, so that I can monitor fleet health at a glance.
28. As an administrator, I want a dedicated Credentials sub-tab for **Outbound Agents** (list, issue, rotate, revoke) that displays newly issued one-time tokens with a copy button and ready-to-paste MCP / Skill / `corgi-bridge` configuration snippets, so that I never have to copy IDs out of raw JSON modals.
29. As an administrator, I want cross-resource dropdown selectors (for selecting agents into **Agent Groups**, assigning projects, etc.) instead of raw text fields, so that configuration errors are eliminated.
30. As an administrator, I want schema-driven forms in the Admin UI to properly handle OpenAPI 3.1 nullable union types (e.g., `["boolean", "null"]`) and allow explicitly clearing optional fields (e.g., credentials), so that editing resources never fails with type mismatches.

### 七、下游消費端零破壞保障

31. As a downstream **Consumer** using the Go, Java, or Node.js SDK, I want `GET /v1/projects/{projectIdOrSlug}/agents` (including `kind` mapping), A2A v1.0 / MCP Data Plane URLs, and offline **Execution Receipt** verification to continue working without code changes, so that our recently refactored consumer services require zero re-integration.

## Implementation Decisions

### 1. 模組裁剪與收斂邊界
- **完全移除 LLM Proxy 層**：刪除供應商／模型／模型路由資料表、模型計量封裝、Gateway 模型代理處理器、直連模型記帳端點與外連 Provider Session；`billing` 模組收斂為純任務層級的四層配額／預算（Workspace / Parent Project / Subproject / Client+Key）與選填用量對帳記錄。
- **完全移除舊自研節點與私有隧道**：刪除舊受管節點執行期、私有連接器隧道與舊 `/register`、`/claim`、`/finish`、`corgi.session.v1`、`/tool-grants` 端點；收斂為單一 **Corgi Bridge** 可執行檔（`mcp` 與 `a2a-proxy` 雙模式）與標準 `SKILL.md`。
- **嚴守程式碼規模與模組邊界**：依專案 `AGENTS.md` 紅線，所有新增／重構模組按職責切分（單檔 ≤ 400–500 行、硬上限 800 行；HTTP/WS 適配層不寫 SQL；跨領域零循環依賴）。

### 2. 上游 A2A Extensions 契約（Decision-Rich Shapes）

以下三個擴充皆依 A2A v1.0 規格宣告於 `AgentCard.capabilities.extensions` 並以 URI 為命名空間承載於標準 `metadata`：

- **`https://corgi.internal/ext/agent-runtime/v1`**（附掛於 AgentCard 註冊與心跳更新）：
  ```json
  {
    "role": "manager | worker",
    "modelProfile": "gpt-5 | claude-sonnet-4 | local-qwen-coder",
    "skills": ["masonry", "code-review"],
    "maxSlots": 4,
    "availableSlots": 3,
    "crew": [
      {
        "name": "electrician",
        "skills": ["wiring", "diagnostics"],
        "modelProfile": "fast-mini",
        "maxSlots": 2,
        "availableSlots": 2
      }
    ]
  }
  ```
- **`https://corgi.internal/ext/manager-dispatch/v1`**（工頭查詢工班與委派子任務）：
  - 查詢請求／回應承載同 **Project** 下已核准在線 **Worker Agent** 的即時花名冊（`agentId`、`alias`、`skills`、`modelProfile`、`maxSlots`、`availableSlots`）。
  - 委派子任務直接送出標準 A2A `SendMessage`／`SendStreamingMessage`，於 `metadata["https://corgi.internal/ext/manager-dispatch/v1"]` 附帶：
    ```json
    {
      "parentTaskId": "task_123",
      "targetAgentId": "optional-explicit-worker-id",
      "requiredSkills": ["plumbing"],
      "preferredModel": "claude-sonnet-4"
    }
    ```
- **`https://corgi.internal/ext/usage/v1`**（選填，附掛於終態 Task / Artifact `metadata`）：
  ```json
  {
    "modelProfile": "claude-sonnet-4",
    "inputTokens": 1200,
    "outputTokens": 450,
    "estimatedCost": "0.0125",
    "currency": "USD"
  }
  ```

### 3. Outbound 反向連線傳輸協議（唯一私有傳輸殼）
- 端點採單一認證入口，連線時以 `Authorization: Bearer <agent_token>`（SHA-256 雜湊比對、檢查啟用／到期／撤銷狀態）驗證並解析 Workspace 與 Agent 身分。
- 預設升級為 **WebSocket**（單連線多工承載多筆並發 A2A 任務與串流事件），不支援 WS 時自動降級為 **HTTP Long-Poll**。
- 通道訊息信封僅含最小必要路由欄位：`frameType`（`register`、`heartbeat`、`a2a.request`、`a2a.event`、`a2a.response`、`dispatch.roster`、`ack`）、`correlationId` 與標準 A2A JSON `payload`。
- 跨副本狀態以 Redis HA 保存 `agentKey -> gatewayInstance` 與即時 `availableSlots`；任務租約逾時由背景 Worker 回收，不阻塞 HTTP 請求。

### 4. Direct Agent 強化與安全性
- 啟用上游認證設定：支援 `none`、`bearer`、`api_key_header`（自訂 Header 名稱）、`oauth2_client_credentials`。
- 憑證靜態加密格式升級為 `v<N>:<base64-aes-gcm-ciphertext>`，支援設定多組加密金鑰（現行寫入版本 + 舊版解密清單）達成無停機輪替。
- SSRF 防護維持預設拒絕 RFC1918／Loopback／Link-Local／CGNAT，新增部署環境變數 `GATEWAY_UPSTREAM_ALLOWLIST`（支援 CIDR 與精確 Hostname），僅對命中清單的目標放行內網連線。
- 上游 A2A 呼叫全面支援 `SendStreamingMessage`／`SubscribeToTask` 即時 SSE 轉發，以及文字／檔案／結構化資料 Part。

### 5. 資料庫 Schema（Flyway V1 單一基線）與 OpenAPI SSOT
- 直接修改單一 Flyway V1 基線：移除三張 LLM 模型表，整併上游 Agent 表（`catalog_upstream_agents` 含 `connection_mode`、`role`、`endpoint`、`auth_type`、`credential_ref`、`agent_card`、`runtime_meta` 等）、保留憑證表（支援多把金鑰輪替與撤銷）、於任務表新增可空 `parent_task_id` 以支援工頭子任務譜系與未來 Workflow。
- 同步更新唯一 OpenAPI 3.1 契約（維持 `camelCase` 與 RFC 9457），刪除所有 `/v1/admin/providers*` 路徑，新增並完整接線 `/v1/admin/upstream-agents*`（含即時 Card 探測與憑證管理）與 Outbound 連線端點。
- **下游探索相容映射**：`GET /v1/projects/{projectIdOrSlug}/agents` 的 `kind` 欄位維持既有名稱映射（`outbound` 對應既有 `managed`、`direct` 對應 `remote`、群組維持 `group`），確保三語消費端 SDK 零改動即可無縫運作。

### 6. 管理台 UI 重整
- 移除供應商與模型費率頁面；為「外部 Agent（Direct／Outbound）」建立專屬清單、詳細頁與子分頁（基本設定與 Card 預覽、即時工班與槽位狀態、憑證管理與一次性 Token＋MCP／Skill 接入片段複製）。
- 修復通用表單引擎對 OpenAPI 3.1 陣列型別（`["boolean", "null"]`）的解析與顯式清空欄位（送出空字串或 `null`）能力，並為跨資源關聯提供下拉選單。

## Testing Decisions

### 測試原則
- 僅驗證**外部可觀察行為與契約邊界**（HTTP／SSE／WebSocket／MCP 輸出、授權拒絕、狀態轉移、簽章驗簽），不綁定內部函式或私有資料結構。
- 資料庫測試一律複製 Flyway V1 空庫遷移範本，不手寫建表。

### 關鍵測試接縫（Test Seams）

我們刻意收斂到**最少、最高層級的 4 個整合接縫**（優先複用現有契約與資料面測試接縫）：

1. **Seam 1 — Downstream Consumer Data Plane & Discovery Contract Seam（既有接縫，零破壞守門員）**：
   - 直接透過現有 Consumer Discovery REST、A2A v1.0（HTTP+JSON / JSON-RPC / SSE）與 MCP 入口，以及三語 SDK（Go / Java / Node.js）契約測試，驗證在底層切換為新 Upstream Agent（Direct 與 Outbound）後，消費端呼叫、串流、跨租戶隔離與離線 `Execution Receipt` 驗簽 100% 通過且無破壞性變更。
2. **Seam 2 — Upstream Outbound Channel & Manager Dispatch Seam（核心新接縫）**：
   - 在 Gateway 的 Outbound WebSocket／Long-Poll 邊界接上測試用 Worker Agent 與 Manager Agent，端到端驗證：AgentCard + `agent-runtime/v1` 註冊、即時工班花名冊查詢（`manager-dispatch/v1`）、依 `requiredSkills`／`preferredModel` 委派子任務、`input-required` 多輪補件、斷線重連與租約過期回收、以及 `usage/v1` 對帳寫入。
3. **Seam 3 — Upstream Direct A2A & Security Boundary Seam（既有上游接縫強化）**：
   - 對接本地測試 A2A v1.0 Mock Server，端到端驗證 Bearer／API Key Header／OAuth2 認證、金鑰版本輪替解密、SSRF 預設阻擋私網 vs Allowlist 放行、真實 SSE 串流轉發與多模態 Part 傳遞。
4. **Seam 4 — Corgi Bridge MCP & Admin UI E2E Seam**：
   - 透過標準 MCP Client 呼叫 `corgi-bridge`（驗證工具生命週期與 Token 不洩漏至工具輸出），並對管理台 UI 執行關鍵操作驗證（新增 Direct Agent 探測、新增 Outbound Agent 核發／輪替／撤銷 Token、編輯 nullable boolean 與清空欄位、確認無殘留 LLM Provider 頁面）。

## Out of Scope

- **AI Workflow 視覺化編輯器與編排引擎**（例如多 Agent 編審流程圖、條件分支、Human-in-the-Loop 專屬審批工作台）：本次僅透過 `parent_task_id`、`Agent Group` 與 A2A `input-required` 預留底座，不實作編排器與編輯 UI。
- **LLM Gateway 功能**：不提供 LLM Endpoint 設定、模型路由、Prompt/Token 代理、Anthropic/Gemini 協定轉譯或 LLM 備援熔斷。
- **舊資料遷移或向下相容層**：不保留舊 `corgi-node`、`connector`、`modelmeter` 或舊表資料轉移腳本。
- **消費端三語 SDK 公開 API 改版**：除非修復明確相容問題，否則不變更 `sdks/go`、`sdks/java`、`sdks/node` 公開介面。

## Further Notes

- 實作期將嚴格分波次（Wave 0 ～ Wave 6）推進，每波結束均執行對應契約測試、Race 檢測與檔案規模檢查。
- 四大開源框架整合範例（OpenCode、Pi、Hermes、Freehand）統一共用 `corgi-bridge` 與 `skills/corgi-agent/SKILL.md`，後續新增任何支援 MCP 或 A2A 的框架僅需補充設定檔範例即可。
