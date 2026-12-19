# Corgi Gateway

先以 `scripts/flyway.sh migrate validate` 建立 PostgreSQL V1。Gateway 只驗證版本。從專案根目錄執行 `go run ./cmd/corgi-gateway --mode=all`。

| 模式 | 服務 |
| --- | --- |
| `all`（預設） | 控制面、資料面及背景工作 |
| `control-plane` | 專案探索、JWKS、子專案、管理介面與節點 |
| `data-plane` | 專案下的 A2A 與 MCP |
| `worker` | 每秒回收逾期任務，並行處理最多八筆事件投遞，無 HTTP 監聽 |

## 必填設定

- `GATEWAY_DATABASE_URL` 指向已套用 V1 的 PostgreSQL。
- `GATEWAY_REDIS_ADDRS` 以逗號分隔。多個位址預設為 Cluster。使用 Sentinel 時指定 `GATEWAY_REDIS_MASTER`，並分別設定 `GATEWAY_REDIS_PASSWORD`、`GATEWAY_REDIS_SENTINEL_PASSWORD`。
- `GATEWAY_ENCRYPTION_KEY` 和 `GATEWAY_SIGNING_SEED` 分別使用獨立隨機的 32 位元組，以標準 Base64 編碼。前者用於 AES-256-GCM，後者產生 Ed25519 私鑰。所有角色共享相同設定。`GATEWAY_KEY_ID` 預設為 `gateway`。
- 資料庫 URL、密碼、金鑰、簽章種子及管理 token 可加上 `_FILE` 指向祕密檔。指定檔案後若讀取失敗，啟動會中止。

## HTTP 與選用服務

- `GATEWAY_LISTEN` 預設為 `:8080`，`GATEWAY_PUBLIC_URL` 預設為 `http://localhost:8080`。拆分部署時，將 `/v1/projects/{projectId}/agents/{alias}/` 下的請求與 `/v1/projects/{projectId}/mcp` 送往資料面，其他路徑送往控制面。反向代理必須覆寫 `X-Forwarded-Proto`。收到 SIGINT 或 SIGTERM 後最多等待 20 秒讓 HTTP 請求完成。
- `GATEWAY_ADMIN_DIR` 指定 SPA 目錄，`GATEWAY_ADMIN_BASE_PATH` 預設為 `/admin`。以 `GATEWAY_ADMIN_TOKEN` 登入時，`GATEWAY_ADMIN_USER` 必須是已有 Workspace 成員資格的管理者 ID。LDAP 使用 `GATEWAY_LDAP_URL`、`GATEWAY_LDAP_BASE_DN`、`GATEWAY_LDAP_BIND_DN` 和 `GATEWAY_LDAP_PASSWORD`。
- `GATEWAY_SUBPROJECT_CREATORS` 以空白分隔可建立子專案的 Client ID，預設不開放建立。仍須具備上層專案的有效 Key。節點憑證存放 SHA-256 十六進位摘要。
- `GATEWAY_REMOTE_ENDPOINTS` 以空白分隔允許的 HTTPS 執行網址。遠端發布限單一成員，支援 JSON Data 成果。混合遠端群組與帶本地預算預留的遠端發布會拒絕派送。
- 共享物件儲存使用 `GATEWAY_S3_BUCKET`、`GATEWAY_S3_REGION`、選填 `GATEWAY_S3_ENDPOINT` 及 AWS SDK 憑證鏈。開發用本機目錄須同時指定 `GATEWAY_DEVELOPMENT=true` 與 `GATEWAY_ARTIFACT_DIR`。未設定時只可讀取內嵌成果。物件驗證 SHA-256，每個物件上限 32 MiB。

以 `bash integration/gateway-v1.sh` 在一次性容器驗證空庫、競態測試與四種模式的關閉流程。
