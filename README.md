# Corgi v2

Corgi 是可在地端部署的 Agent Gateway。服務先用 Workspace API Key 探索專案內可用的 Agent，再以 A2A v1.0 委派任務，或讓 AI Agent 透過 MCP Streamable HTTP 呼叫工具。專案授權、發布與稽核集中在 Gateway。

| 需求 | 入口 |
| --- | --- |
| 準備 Workspace、Project、發布目標與金鑰 | [建立專案](docs/guides/new-project.md) |
| 從服務呼叫 Agent | [串接指南](docs/guides/consumer-integration.md) · [Go、Node.js、Java](examples/consumer-a2a/README.md) |
| 從 AI Agent 呼叫工具 | [專案 MCP](examples/consumer-mcp/README.md) |
| 為不同租戶建立隔離的執行範圍 | [Subproject 佈建與驗證](examples/subproject-provisioning/README.md) |
| 接入地端執行資源 | [受管 Node 與 worker-mcp](examples/managed-node/README.md) |

三語 SDK 支援 [A2A SSE 串流與自訂 HTTP 逾時](docs/guides/consumer-integration.md#三語-sdk-串流)。完成後可用 [receipt/v1 離線驗簽](contracts/a2a.md#離線驗證執行回條)。建立子案的 API Key 可立即探索母案已啟用且核准的目標，詳見[授權與節點資格](docs/guides/subproject-consumer.md)。

## 從空庫啟動

準備 Go（版本見 [go.mod](go.mod)）、Flyway CLI 或 Docker、PostgreSQL、Redis 及 S3 相容儲存。v2 採單一 [Flyway V1](db/migrations/V1__baseline.sql)，僅支援從空庫建立，不提供舊資料升級或回填。

1. 以秘密管理工具注入 Flyway 的 JDBC 連線 `FLYWAY_URL`、`FLYWAY_USER`、`FLYWAY_PASSWORD`。Gateway 的 `GATEWAY_DATABASE_URL` 使用同一個資料庫的 PostgreSQL 連線字串。
2. 設定 `GATEWAY_REDIS_ADDRS`（逗號分隔的 host:port）、`GATEWAY_PUBLIC_URL`（對外網址含部署前綴，省略 /v1）。分別注入 `GATEWAY_ENCRYPTION_KEY` 與 `GATEWAY_SIGNING_SEED`，各自為 32 個隨機位元組的標準 Base64。
3. 為資料面設定 `GATEWAY_S3_ENDPOINT`、`GATEWAY_S3_REGION`、`GATEWAY_S3_BUCKET` 與 AWS SDK 可讀取的 MinIO 存取憑證。確認 bucket 已建立且可讀寫。

```sh
scripts/flyway.sh migrate
scripts/flyway.sh validate
go run ./cmd/corgi-gateway --mode=all
```

## 部署角色

同一個 [cmd/corgi-gateway](cmd/corgi-gateway/main.go) 以 `--mode` 選擇角色。HTTP 預設監聽 `:8080`，同機多程序請分別設定 `GATEWAY_LISTEN`。

| 參數 | 職責 |
| --- | --- |
| `--mode=all`（預設） | 同時執行控制面、資料面與背景工作 |
| `--mode=control-plane` | [單一 OpenAPI 3.1](contracts/openapi-v1.json) REST、管理台、探索、佈建、節點服務 |
| `--mode=data-plane` | Agent Card、A2A HTTP+JSON／JSON-RPC、專案 MCP |
| `--mode=worker` | 回收過期任務與投遞 Webhook，不開 HTTP 監聽 |

地端 HA 使用負載平衡器與多個 Gateway，共享 PostgreSQL HA、Redis HA、MinIO 叢集及一致的簽章與加密設定。分角色部署時三種職責都要有執行個體。詳見[通用部署](deploy/README.md)與[路由及故障驗收](docs/architecture/execution.md)。

[系統規格](SPEC.md) · [開發導覽](AGENTS.md) · [需求與計畫](docs/requirements/README.md)
