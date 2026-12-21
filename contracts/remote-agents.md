# Direct Agent（直連型上游 A2A）契約

在純粹 Agent Gateway（方案 B）架構下，舊版公司目錄（`/company-agents`）、`remote-agents`、`provider.grant.write` 與 `connector` 隧道已全面移除，統一收斂為 Project 範圍的 **Upstream Agent**（`connectionMode: "direct"`）。完整請求／回應 Schema 請以 [OpenAPI 3.1](openapi-v1.json) 為準。

## 註冊、探測與雙人覆核

管理員路徑位於 `/v1/admin/workspaces/{workspaceId}/projects/{projectId}/upstream-agents`。

| 操作 | `operationId` | 說明 |
| --- | --- | --- |
| `POST .../upstream-agents/probe` | `probeUpstreamAgentCard` | 即時探測遠端 `cardUrl`（含認證與 SSRF Allowlist 檢查），回傳 `valid`、`endpoint`、`agentCard`、`interfaces[]`、`extensions[]`。 |
| `POST .../upstream-agents` | `createUpstreamAgent` | 建立 `connectionMode: "direct"` 之上游 Agent（設定 `alias`、`role`、`endpoint`、`authType`、`authConfig`、`credential`、`capacity`）。 |
| `PUT .../upstream-agents/{agentId}` | `updateUpstreamAgent` | 樂觀鎖更新設定（`expectedRevision`）；傳入 `credential: ""` 或 `null` 可顯式清除已儲存憑證。 |
| `POST .../reviews` / `.../approve` | `requestReleaseReview` / `approveReleaseReview` | 提交與核准[雙人覆核](project-workbench-publication.md)（非原申請人核准），通過後立即啟用對應 `catalog_published_targets` 供消費端探索（`kind` 映射為 `"remote"`）。 |

## 上游認證、靜態加密與 SSRF 防護

- **上游認證（`authType`）**：支援 `none`、`bearer`、`api_key_header`（自訂 Header，禁止覆寫 `Host`／`Content-Length`／`Content-Type`）與 `oauth2_client_credentials`（記憶體 Token 快取，遇 401 重試一次）。
- **版本化靜態加密**：`credential_ref` 以 `GATEWAY_ENCRYPTION_KEYS` 現行最高版本金鑰進行 AES-256-GCM 加密，格式為 `v<N>:<base64>`，並以 `catalog_upstream_agents` 之 `(workspaceId, projectId, agentId, endpoint)` 作為 AAD 綁定；保留舊版金鑰可達成無停機輪替。
- **SSRF 防護與內網放行**：出站連線預設封鎖 RFC1918、Loopback、Link-Local、CGNAT 與 DNS Rebinding。僅當部署設定 `GATEWAY_UPSTREAM_ALLOWLIST`（逗號或空白分隔之 CIDR 或精確 Hostname）命中目標時，才允許連線內網或 `http://` Direct Agent；Webhook 事件投遞（`SafeDialContext`）永遠維持預設拒絕，不套用此清單。

## 即時串流、多模態與回條

- Gateway 以標準 A2A v1.0 `SendStreamingMessage`／`SubscribeToTask` 對接 Direct Agent，即時轉發 `TaskStatusUpdateEvent` 與 `TaskArtifactUpdateEvent` 至下游 SSE，並支援標準 `Text`、`File`（URL／Raw）與 `Data` Parts。
- 任務完成時建立 `scheduler_task_attempts`、`scheduler_task_artifacts` 並簽發 `https://corgi.internal/ext/receipt/v1` JWS 執行回條（`nodeId` 欄位維持填入 `agentId` 以保持三語 SDK 零破壞相容）。

## 任務費用與對帳

`GET /v1/admin/costs` 依可見範圍列出任務級配額與選填 `https://corgi.internal/ext/usage/v1` 對帳紀錄（寫入 `billing_cost_ledger`），詳見 [OpenAPI 3.1](openapi-v1.json) 與[上游整合指南](../docs/guides/upstream-agent-integration.md)。舊版 `POST P/remote-cost-reconciliations` 與 LLM 模型計價已移除。
