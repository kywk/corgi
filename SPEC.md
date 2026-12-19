# Corgi v2 系統規格

v2 是架構版本。REST 路徑使用 /v1，A2A 使用 1.0，資料庫從 Flyway V1 建立。三者各自定義版本。

## 授權邊界

Workspace 管理 Access Client、API Key 與 Project 授權。Gateway 解析 Bearer API Key 後核對目標 Project、操作、發布別名與啟用狀態。別名在專案內解析，受管 Agent、遠端 Agent 和 Group 都能成為發布目標。知道 URL 或 Task ID 不授予存取權。

Subproject 是具正式 Project ID 的單層子專案。外部識別碼供業務系統查找，執行時使用子專案 ID。建立權、執行權與管理權分開檢查。即使同一個 Client 有兩案授權，也必須拒絕在乙案讀取或取消甲案任務。

## 控制面

[OpenAPI 3.1](contracts/openapi-v1.json) 是 REST 唯一契約。欄位採 camelCase，錯誤採 RFC 9457 Problem Details。管理操作位於 `/v1/admin/`，工作階段寫入須核對 Origin 與 CSRF。部署可用的操作依[組裝清單](internal/controlplane/README.md)核對，未接線的管理操作可能回 503。

- 唯讀探索以 `GET /v1/projects/{projectIdOrSlug}/agents` 取得授權目錄，支援 ETag。追加 `/{alias}` 查單筆。簽章公鑰由 `GET /v1/.well-known/jwks.json` 提供。
- 佈建以 `/v1/projects/{projectId}/subprojects` 列出或建立子專案。建立帶 Idempotency-Key，改名與封存核對 revision。
- 節點以獨立憑證向控制面建立連線。租約與任務領件由排程器負責。

## 資料面

依[協定決策](docs/adr/0015-standard-data-plane-and-control-plane-split.md)，消費端從探索結果選用以下入口。

| 入口 | 行為 |
| --- | --- |
| `cardUrl` | 取得簽章 Agent Card，確認介面及 Extension |
| `a2aHttpUrl` | 加上 `/v1/message:send` 或 `/v1/message:stream`，以 `/v1/tasks/{taskId}` 追蹤 |
| `a2aJsonRpcUrl` | A2A v1.0 JSON-RPC 2.0 |
| `mcpUrl` | 專案層級 MCP Streamable HTTP，依 tools/list 的 schema 執行 tools/call |

A2A 只擴充執行回條與資源快照。標準任務狀態決定是否完成、需要補件或已失敗。消費端須保留原始輸出供回條驗證。詳見[呼叫與錯誤處理](docs/guides/consumer-integration.md)。

## 執行與持久化

[Gateway](cmd/corgi-gateway/main.go) 為模組化單體，支援 `all`、`control-plane`、`data-plane`、`worker`。PostgreSQL HA 保存授權、任務、租約、帳務與事件。Redis HA 協調跨實例工作階段與限流，MinIO 儲存共享成果。只有 Flyway 可執行 [V1 DDL](db/migrations/V1__baseline.sql)。不保留舊協定、舊 schema 或資料遷移路徑。

驗收須包含[跨租戶拒絕](examples/subproject-provisioning/README.md)、[節點接入](examples/managed-node/README.md)與[多實例故障情境](docs/architecture/execution.md)。
