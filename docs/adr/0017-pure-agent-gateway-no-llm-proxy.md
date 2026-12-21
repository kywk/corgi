# 收斂為純粹的 Agent Gateway，移除 LLM Provider 與 Model Proxy

Corgi 不再管理上游 LLM Endpoint、模型目錄、費率或代理 LLM 推論請求；所有上游外部 Agent 直接連線至企業既有的獨立 LLM Gateway。Corgi 專注於企業級 Agent 治理（多租戶授權、雙人覆核、標準 A2A/MCP 路由、調度配額、稽核與回條），並保留任務層級的四層配額／預算骨架及選填用量對帳。

## Considered Options

- **在 Corgi 內維護 OpenAI 相容 LLM Proxy 與多供應商計費（原設計）**：曾設計 `billing_model_providers`、`internal/modelmeter` 與 `/attempts/{id}/model`，但與企業既有 LLM Gateway 職責重疊，導致兩套金鑰／模型／帳務系統並存，並迫使 Corgi 維護非核心的模型協定轉譯與多輪串流代理。
- **在 Corgi 內自研受管 Agent 執行期（`corgi-node`）**：自行維護 Agent 迴圈與工具呼叫無法跟上開源 Agent 框架（OpenCode、Pi、Hermes、Freehand 等）的演進速度。

## Consequences

- 移除 `billing_model_providers`、`billing_provider_models`、`billing_model_routes`、`cmd/corgi-gateway/model.go`、`internal/modelmeter/`、`runtime/model_direct.go`、`runtime/provider_session.go`，以及 OpenAPI 與管理台 UI 的所有 LLM Provider 設定。
- 實際 Token 費用化由外部 LLM Gateway 負責；Corgi 保留四層調度配額、並發／速率限制，以及透過上游 A2A Extension（`usage/v1`）選填回報的成本對帳紀錄。
- 下游消費端既有 A2A v1.0／MCP Data Plane、探索 API 與三語 SDK 維持零破壞。
