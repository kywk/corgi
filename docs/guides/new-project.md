# 建立可供服務呼叫的專案

[English](../en/guides/new-project.md) | 繁體中文

先按[啟動說明](../../deploy/README.zh-TW.md#從原始碼啟動單一-gateway)從空庫建立 Flyway V1，準備 PostgreSQL、Redis、MinIO 與管理員帳號。開發環境可用 `all`，分開部署時確認 `control-plane`、`data-plane` 與 `worker` 都已啟動。

## 管理員準備

以[單一 OpenAPI 3.1](../../contracts/openapi-v1.json) 核對欄位與權限。以下管理路徑相對於 `/v1/admin/workspaces/{workspaceId}`。使用有權限的管理工作階段，寫入帶相同 Origin 與登入取得的 `X-CSRF-Token`。新環境的第一位管理者依[部署說明](../../deploy/README.zh-TW.md#3-啟動-gateway)建立。

1. 需要新的 Workspace 時，由任一 Workspace 的 superadmin 以 `POST /v1/admin/workspaces` 建立。建立者是唯一成員。發布需要另一位管理者覆核，先由 superadmin 以 `POST /v1/admin/users` 建立帳號，再以 `PUT /members/{userId}` 指定角色。封存 Workspace 前要先封存所有 Project。
2. 在 Workspace 的 `/projects` 建立 Project，保存正式 ID 與 slug。確定目標專案已啟用。
3. 在 `/projects/{projectId}/upstream-agents` 下設定 **Upstream Agent**（`direct` 或 `outbound`，角色為 `worker` 或 `manager`），或在 `/projects/{projectId}/groups` 建立 **Agent Group**。
   - **Outbound Agent**：核發獨立憑證（`.../credentials`），並依[上游整合指南](upstream-agent-integration.md)以 `corgi-bridge` 連線註冊能力與容量。
   - **Direct Agent**：設定標準 A2A v1.0 端點與上游認證（`none` / `bearer` / `api_key_header` / `oauth2_client_credentials`），可用 `/upstream-agents/probe` 探測 AgentCard。以 `cardUrl` 建立的 Agent 發布後會[定期比對 Card](../../contracts/remote-agents.md#agent-card-比對)；若位於受信任內網，須納入部署的 `GATEWAY_UPSTREAM_ALLOWLIST`。
4. [設定專案內的發布](agent-publication.md) alias、輸入輸出契約、資源版本與任務預算。由另一位具權限的人員在 `/projects/{projectId}/reviews` 核對發布版本並核准。確認目標已啟用。
5. 在 `/access-clients` [建立服務身分](consumer-registration.md)，於 `/api-keys` 核發僅授權必要專案的金鑰。將秘密交給後端，保留金鑰識別與輪替責任人。管理員、Upstream Agent 與消費端憑證分開保管。

## 交付驗收

依[串接指南](consumer-integration.md)用服務金鑰查詢目錄。確認預期 alias 可用、Card 與 MCP 網址保留部署前綴。送出一筆測試任務並核對成果，再以未授權的專案確認請求被拒絕。[輪替](consumer-key-governance.md)後以新金鑰重做探索，撤銷舊金鑰後確認無法存取。

多租戶服務可在母專案的子專案頁面逐一設定 Access Client 建立權。未設定時沿用 `GATEWAY_SUBPROJECT_CREATORS`（逗號分隔的 Access Client ID），以母專案正式 ID [建立子專案並驗證任務隔離](../../examples/subproject-provisioning/README.zh-TW.md)。建立子案後，建立時使用的 API Key 可立即用回傳的子案 ID 探索及呼叫母案已核准、啟用的目標。子案任務沿用發布來源的 Upstream Agent 資格。詳見[子案授權與隔離](subproject-consumer.md)。
