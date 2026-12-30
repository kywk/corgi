![Corgi 驗證請求權限，將任務分派給獲授權的 Agent，並提供執行回條。](docs/assets/brand/hero.png)

# Corgi

Corgi 是可在地端高可用部署的企業級 Agent Gateway。服務先以 Workspace API Key 探索專案內可用的 Agent，再以標準 **A2A v1.0** 委派任務，或讓 AI Agent 透過 **MCP Streamable HTTP** 呼叫工具；所有多租戶授權、雙人覆核發布、任務級配額、排程與 `Execution Receipt` 稽核集中在 Gateway，**不代理或保存 LLM API Key**（上游外部 Agent 自行直連企業既有 LLM Gateway）。

開發主線為 `main`。v2 是架構版本，REST 路徑沿用 `/v1`。Gateway 與各 SDK 的發布狀態見[變更紀錄](CHANGELOG.md)。

| 需求 | 入口 |
| --- | --- |
| 準備 Workspace、Project、發布目標與金鑰 | [建立專案](docs/guides/new-project.md) |
| 從服務呼叫 Agent（A2A v1.0 與三語 SDK） | [串接指南](docs/guides/consumer-integration.md) · [Go、Node.js、Java](examples/consumer-a2a/README.md) · [消費端 CLI](cmd/corgi/README.md) |
| 從 AI Agent 呼叫工具 | [專案 MCP](examples/consumer-mcp/README.md) |
| 為不同租戶建立隔離的執行範圍 | [Subproject 佈建與驗證](examples/subproject-provisioning/README.md) |
| 接入上游 Direct／Outbound Agent 與工頭／工班 | [上游整合指南](docs/guides/upstream-agent-integration.md) · [SKILL.md](skills/corgi-agent/SKILL.md) |
| 開源 Agent 框架範例（`corgi-bridge`） | [OpenCode](examples/upstream-opencode/README.md) · [Pi](examples/upstream-pi/README.md) · [Hermes](examples/upstream-hermes/README.md) · [Freehand](examples/upstream-freehand/README.md) |

三語 SDK 支援 [A2A SSE 串流與自訂 HTTP 逾時](docs/guides/consumer-integration.md#三語-sdk-串流)。完成後可用 [receipt/v1 離線驗簽](contracts/a2a.md#離線驗證執行回條)。建立子案的 API Key 可立即探索母案已啟用且核准的目標，詳見[子案授權與隔離](docs/guides/subproject-consumer.md)。

## 管理與監控

[管理台建置及開發](ui/README.md)使用 Node.js 22.12 以上版本。以 Gateway 提供介面時，將 `GATEWAY_ADMIN_DIR` 指向建置後的 `ui/admin/dist`，預設入口為 `/admin/`。依[部署指南](deploy/README.md)建立第一位管理者，設定企業目錄或管理權杖登入。使用者可從總覽查看待覆核、即將到期的 Key、離線 Agent 和執行概況。

[執行監控](docs/requirements/agent-monitoring/spec.md)提供即時負載、Agent 效能、專案使用分析與任務歷程。先遷移至 V5，並保留至少一個 `worker` 或 `all` 執行個體處理背景彙總。升級與資料完整性限制見[監控部署計畫](docs/requirements/agent-monitoring/plan.md)。

## 從空庫啟動

準備 Go（版本見 [go.mod](go.mod)）、Flyway CLI 或 Docker、PostgreSQL、Redis 及 S3 相容儲存。資料庫從 [Flyway V1](db/migrations/V1__baseline.sql) 建立，後續版本以新的版本檔疊加，見[資料庫 schema](db/README.md)。`1.0.0-rc.1` 之前建立的資料庫需要重建，或做[一次性轉換](deploy/container/README.md#rc1-之前建立的站台)。各版變更見 [CHANGELOG](CHANGELOG.md)。

1. 以秘密管理工具注入 Flyway 的 JDBC 連線 `FLYWAY_URL`、`FLYWAY_USER`、`FLYWAY_PASSWORD`。Gateway 的 `GATEWAY_DATABASE_URL` 使用同一個資料庫的 PostgreSQL 連線字串。也可以只設定 `GATEWAY_DATABASE_HOST` 等分項變數，Flyway 與 Gateway 會共用。全部設定見 [gateway.env.example](deploy/gateway.env.example)。
2. 設定 `GATEWAY_REDIS_ADDRS`（逗號分隔的 `host:port`）、`GATEWAY_PUBLIC_URL`（對外網址含部署前綴，省略 `/v1`）。
3. 注入靜態加密金鑰與簽章種子：`GATEWAY_ENCRYPTION_KEYS`（逗號分隔 `<version>:<base64-32-byte-key>`，支援無停機輪替；或使用 `GATEWAY_ENCRYPTION_KEY` 作為 `v1`）與 `GATEWAY_SIGNING_SEED`（32 位元組標準 Base64 Ed25519 種子）。若須連入受信任內網 Direct Agent，另設 `GATEWAY_UPSTREAM_ALLOWLIST`（CIDR 或精確 Hostname）。
4. 為資料面與控制面成果寫入設定 `GATEWAY_S3_ENDPOINT`（必須是 `https`）、`GATEWAY_S3_REGION`、`GATEWAY_S3_BUCKET` 與 AWS SDK 可讀取的 MinIO 存取憑證。確認 bucket 已建立且可讀寫。

```sh
scripts/flyway.sh migrate
scripts/flyway.sh validate
go run ./cmd/corgi-gateway --mode=all
```

## 執行檔與部署角色

專案提供三個主要執行檔：[cmd/corgi-gateway](cmd/corgi-gateway/main.go)（核心 Gateway）、[cmd/corgi-bridge](cmd/corgi-bridge/main.go)（`mcp` 與 `a2a-proxy` 上游反向橋接器）與 [cmd/corgi](cmd/corgi/README.md)（消費端 CLI）。

`corgi-gateway` 以 `--mode` 選擇角色。HTTP 預設監聽 `:8080`，同機多程序請分別設定 `GATEWAY_LISTEN`。

| 參數 | 職責 |
| --- | --- |
| `--mode=all`（預設） | 同時執行控制面、資料面與背景工作 |
| `--mode=control-plane` | [單一 OpenAPI 3.1](contracts/openapi-v1.json) REST、管理台 UI、探索、佈建、上游 Agent 管理與 Outbound 反向連線通道（`/v1/upstream/outbound/*`） |
| `--mode=data-plane` | Agent Card、A2A HTTP+JSON／JSON-RPC／SSE、專案 MCP |
| `--mode=worker` | 執行 `ExpiryReaper`（回收逾時租約、釋放 Outbound 槽位與未結算預留）、投遞 Webhook、比對 Direct Agent 的 Agent Card 及處理監控事件與彙總，HTTP 僅提供 `/healthz` 和 `/readyz` |

地端 HA 使用負載平衡器與多個 Gateway，共享 PostgreSQL HA、Redis HA、MinIO 叢集及一致的簽章與版本化加密設定。分角色部署時三種職責都要有執行個體。詳見[通用部署](deploy/README.md)與[路由及故障驗收](docs/architecture/execution.md)。

[系統規格](SPEC.md) · [管理台設計](DESIGN.md) · [開發導覽](AGENTS.md) · [需求與計畫](docs/requirements/README.md)
