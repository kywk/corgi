# Corgi Gateway

[English](README.md) | 繁體中文

先以 `scripts/flyway.sh migrate validate` 將 PostgreSQL 遷移至[所需版本](../../internal/platform/database/database.go)（目前 V5）。Gateway 只驗證版本，不執行 DDL。從專案根目錄執行 `go run ./cmd/corgi-gateway`。

| 模式 | 服務 |
| --- | --- |
| `all`（預設） | 控制面、資料面及背景工作 |
| `control-plane` | [REST API](../../contracts/openapi-v1.json)、管理台、專案探索、JWKS、子專案佈建，以及 Outbound 連線（`/v1/upstream/outbound/*`） |
| `data-plane` | Agent Card、A2A（HTTP+JSON、JSON-RPC、SSE）與專案 MCP |
| `worker` | 回收逾期任務與槽位、投遞事件、定期比對直連 Agent 的 Agent Card、處理監控事件與彙總。HTTP 只提供健康檢查 |

HTTP 預設監聽 `:8080`，同一台主機執行多個程序時，各自設定 `GATEWAY_LISTEN`。分角色部署時，三種職責都要有執行個體。

以 `GATEWAY_MODE` 或 `--mode` 選擇，命令列優先。每種模式都提供 `/healthz` 與 `/readyz`。

新環境先以 `corgi-gateway create-admin --user admin --workspace main` 建立第一位 `superadmin`，這個命令只需要資料庫設定。

## 設定

所有設定都由環境變數提供。變數、預設值與範圍只寫在 [gateway.env.example](../../deploy/gateway.env.example)，複製後填入環境的值即可。啟動時會一次列出全部錯誤，訊息只有變數名稱，沒有內容。

必填項目：

- PostgreSQL：`GATEWAY_DATABASE_URL`，或分別指定 `GATEWAY_DATABASE_HOST`、`GATEWAY_DATABASE_NAME`、`GATEWAY_DATABASE_USER`。兩者都有時，分開指定的欄位優先。
- Redis：`GATEWAY_REDIS_ADDRS`。
- 金鑰：`GATEWAY_ENCRYPTION_KEY` 與 `GATEWAY_SIGNING_SEED`，各為獨立隨機的 32 位元組，以標準 Base64 編碼。同一環境的所有執行個體使用相同的值。

多個環境共用基礎設施時，以 `GATEWAY_DATABASE_NAME` 或 `GATEWAY_DATABASE_SCHEMA` 區隔資料庫，以 `GATEWAY_REDIS_DB` 或 `GATEWAY_REDIS_KEY_PREFIX` 區隔 Redis。Redis Cluster 只能用前綴，同一前綴的資料會放在同一個節點。

請求本文 16 MiB、Outbound 帧 8 MiB 與單一成果 32 MiB 是契約上限，不能調整。

## 部署注意事項

- 拆分部署時，將 `/v1/projects/{projectId}/agents/{alias}/` 下的請求與 `/v1/projects/{projectId}/mcp` 送往資料面，其他路徑送往控制面。反向代理必須覆寫 `X-Forwarded-Proto`。
- 同一環境的 `GATEWAY_REDIS_KEY_PREFIX`、金鑰與任務期限在所有執行個體必須一致。更改前綴等同換一組空的 Redis，連線中的 Agent 會重新連線。
- 執行 `worker` 或 `all` 的主機須能連到直連 Agent，內網位址同樣受 `GATEWAY_UPSTREAM_ALLOWLIST` 限制。
- 沒有設定成果儲存時，只能讀取內嵌成果。

以 `bash integration/gateway-v1.sh` 在一次性容器驗證空庫、競態測試與四種模式的關閉流程。
