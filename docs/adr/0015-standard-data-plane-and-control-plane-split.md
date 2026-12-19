# Data Plane 收斂至標準 A2A/MCP 與 Control Plane 獨立 REST API

Corgi 將系統嚴格切分為 **Data Plane** 與 **Control Plane**：Data Plane 100% 收斂至標準 A2A v1.0（HTTP+JSON／JSON-RPC）與 MCP（Streamable HTTP），僅透過 A2A v1.0 官方 Extension（URI namespace `https://corgi.internal/ext/receipt/v1` 與 `resources/v1`）承載執行回條與資源版本快照；Control Plane 則精簡為單一 `contracts/openapi-v1.json` 定義的獨立 REST API（全站統一 `camelCase` 與 RFC 9457 Problem Details），提供管理操作、子專案佈建與無狀態唯讀探索目錄（`GET /v1/projects/{projectId}/agents`）。

## Considered Options

- **維持私有原生任務協定與執行期 Handshake／10 秒心跳／Manifest 註冊（舊 ADR-0008／0011／0012）**：我們曾實作私有 `/v1/handshake`、`/availability` 輪詢、`/messages:send`、`/registrations` 與三語共 2.1 萬行重量級 SDK。決定廢除此路線，因為它導致四套任務入口並存、高昂的跨語言維護與行為漂移成本，且將消費端鎖死在 Corgi 私有狀態機。
- **將專案管理與審核流程強塞進 A2A 或 MCP**：A2A 與 MCP 專注於任務委派與工具呼叫，缺乏多租戶專案建立、雙人覆核、預算與金鑰治理語意；強行塞入會扭曲標準且無法與現有管理台及自動化工具整合。
- **在 Gateway 內建工作流引擎（`linear-runs`／`workflow-runs`）與專屬產品助理（Rudy）**：決定從核心移除，避免特定業務與編排邏輯污染通用 Gateway 底座。

## Consequences

- 業務微服務呼叫 Agent 時可直接採用社群標準 A2A／MCP SDK，Corgi 僅需由單一 OpenAPI 生成薄層 Control Plane／探索 Client，大幅降低串接門檻與三語維護成本。
- 舊有 `ADR-0008`、`ADR-0011`、`ADR-0012`、`docs/design/agent-platform/`、`gateway.go` 內嵌模式、Rudy 與雙工作流引擎將於重構時一併刪除，不保留向下相容層。
