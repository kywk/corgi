# Corgi

**部署與接入**　[建置、空庫及換版腳本](deploy/README.md) · [新專案設定指南](docs/guides/new-project.md) · [三語 SDK 安裝](docs/guides/subproject-consumer.md) · [可執行範例](examples/consumer-registration/README.md) · [雙消費端交接](docs/handoff/subproject.md)

Corgi 是可獨立部署或內嵌的 Agent Gateway。公司目錄支援遠端 A2A 服務與受管 Agent。管理者授權 Workspace、分配到 Project，再以穩定別名發布 Agent 或 Group。Web 後端與 AI Agent 依業務契約呼叫，Gateway 依授權處理派工、成果、費用與稽核。

- [消費端註冊與握手進度](docs/requirements/consumer-registration/kickoff.md) · [消費端設定指南](docs/guides/consumer-registration.md) · [三語註冊範例](examples/consumer-registration/README.md)
- [上游登錄、分配與雙人覆核發布](docs/guides/agent-publication.md) · [下游 OAuth、Key、HTTP+JSON 與 MCP](docs/guides/consumer-integration.md)
- [架構與任務流程](docs/requirements/agent-gateway/architecture.md) · [驗收矩陣](docs/requirements/agent-gateway/acceptance.md) · [驗收紀錄](docs/requirements/agent-gateway/verification.md) · [整合入口](integration/README.md)

新版企業工作台開發入口：[產品](ui/admin/PRODUCT.md) · [規格與既有功能對接](SPEC.md) · [設計](ui/admin/DESIGN.md) · [分工與驗收](docs/requirements/project-workbench/tasks.md)。

維運工作台改版：[操作規格](docs/requirements/operations-workbench/spec.md) · [分批交付](docs/requirements/operations-workbench/plan.md) · [開工與派工](docs/requirements/operations-workbench/kickoff.md)。

- Gateway 管理與節點整合：[HTTP v1 契約](contracts/http-v1.md) · [OpenAPI 3.1](contracts/openapi-v1.json)
- 跨服務互通：[A2A 任務](contracts/a2a.md) · [受管 Worker 上游 MCP 工具](contracts/mcp.md)
- Schema 與遷移：只由 Flyway 管理，見 [AGENTS.md](AGENTS.md#資料庫-schemaflyway) 與 `db/migrations/`

## 原始碼導覽

| 目錄或檔案 | 內容 |
| --- | --- |
| `gateway.go` | 宿主內嵌用的公開 Go API |
| `internal/gateway/` | Gateway HTTP 路由、排程、資料存取、與套件測試；不含 DDL，schema 在 `db/migrations/` |
| `cmd/` | 可執行程式入口含 `gateway`、`node`、`worker-mcp` 與[消費端 CLI](cmd/corgi/README.md) |
| `runtime/` | 節點、Manager、Worker 與 MCP 用戶端共用的 Go 套件 |
| `ui/` | 管理前台、Starter 與共用設計元件 |
| `contracts/`、`integration/` | 對外協定與 OpenAPI 契約測試、跨程序整合測試 |
| `docs/`、`deploy/` | 設計與操作文件、部署設定與腳本 |
| `examples/`、`plugins/` | 宿主與 Worker 整合範例、Worker 技能 |
| `sdks/` | Web 後端三語消費端 SDK（[Go](sdks/go/README.md)、[Java](sdks/java/README.md)、[Node.js](sdks/node/README.md)），含獨立 `admin` 消費端註冊模組 |

[A2A](internal/protocol/a2a/) 與[消費端 MCP](internal/protocol/mcp/) 共用 [Gateway 協議服務](internal/gateway/protocol_service.go)。節點就緒規則見 [node_readiness.go](internal/gateway/node_readiness.go)，領件與指派見 [nodes.go](internal/gateway/nodes.go)。

## 消費端快速入門

1. 向管理者取得已授權的發布網址、輸入輸出範例與後端憑證。使用企業 IdP 存取權杖或 Workspace API Key，瀏覽器只連產品後端。

   使用 [Corgi SDK](docs/guides/consumer-integration.md) 時提供 Workspace API Key 與 Manifest，或以具 discover 權限的 Key 指定專案 ID 或 Slug。新需求由管理者試跑、核准及啟用，SDK 依需求名稱取得固定配給版本。每個專案獨立握手，解析後使用正式 ID。同名目標不跨專案改送。[執行架構](docs/architecture/execution.md) · [驗收證據](docs/requirements/project-availability/verification.md)
2. 使用標準協定時，管理者須先為 Access Client、Project 與發布別名指定已啟用的預設配給。Web 後端從名片選取 A2A 1.0 HTTP+JSON 網址，或使用已知的完整 HTTP 基底。送 `POST /message:send`，依 `task.id` 在同一基底 `GET /tasks/{id}`，完成後驗證 `artifacts`。[可直接執行的 curl 範例](docs/guides/consumer-integration.md#web-後端用-httpjson)，或直接使用官方三語 SDK（[Go](sdks/go/README.md)、[Java](sdks/java/README.md)、[Node.js](sdks/node/README.md)，設計邊界見 [ADR-0007](docs/adr/0007-web-consumer-sdks.md)）。
3. AI Agent 可選名片中的 JSON-RPC 介面委派，或在專案的 `/v1/projects/{project}/mcp` 以 Streamable HTTP 探索並呼叫工具。另行登錄消費端，驗證同一 Project 的兩個主體不能互讀任務。[消費端身分](contracts/agent-consumers.md)

## 啟動獨立服務

標準部署使用[版本包與分階段命令](deploy/README.md)。以下供從原始碼啟動時查閱。

準備 Go 1.26.0 以上（`go.mod` 以 `toolchain go1.27.5` 固定版本，`GOTOOLCHAIN=auto` 時會自動切換到該版本）與一個專用 PostgreSQL 資料庫。先設定 `FLYWAY_URL`（JDBC）、`FLYWAY_USER` 與 `FLYWAY_PASSWORD`，從空庫依序執行 `scripts/flyway.sh migrate` 及 `scripts/flyway.sh validate`（連線設定見 `db/flyway.toml`）；Gateway 不執行 DDL，啟動時只檢查 Flyway 版本與預期一致。

| 環境變數 | 用途 |
| --- | --- |
| `GATEWAY_DATABASE_URL` | PostgreSQL 連線字串 |
| `GATEWAY_BOOTSTRAP_TOKEN` | 初始管理憑證，雙人覆核使用不同具名帳號 |
| `GATEWAY_PUBLIC_BASE_URL` | 發布服務的 HTTPS 基底，例如 `https://gateway.example.invalid/corgi`，不含查詢參數與片段 |
| `GATEWAY_ARTIFACT_DIR` | 單機用可讀寫成果目錄，與 S3 擇一 |
| `GATEWAY_ARTIFACT_BUCKET`、`AWS_REGION`、`GATEWAY_ARTIFACT_ENDPOINT` | 多實例共用 S3 bucket 與區域，按需指定相容服務端點，透過 AWS SDK 配置存取權 |
| `GATEWAY_OAUTH_CONFIG` | [企業 IdP 設定](contracts/agent-consumers.md)，未配置時仍可使用 Workspace API Key |
| `GATEWAY_REMOTE_TARGETS`、`GATEWAY_REMOTE_TOKEN_<參照>` | [遠端目的地與直連憑證](docs/guides/agent-publication.md)，憑證與下游分開 |
| `GATEWAY_CONNECTORS` | [隔離路由與連線環境變數](deploy/outbound-sessions/connector.md) |
| `GATEWAY_ENCRYPTION_KEY` | 32 bytes 的 base64 編碼，用於加密模型憑證 |
| `GATEWAY_ADMIN_CONFIG` | [LDAP 登入設定](contracts/http-v1.md#ldap-登入設定)，含 LDAPS 位址、查詢帳號與目錄屬性 |
| `GATEWAY_ADMIN_DIR` | 管理前台建置輸出目錄；設定後同一執行檔提供管理頁及 API |
| `GATEWAY_ADDR` | 監聽地址，預設 `127.0.0.1:8080` |
| `GATEWAY_ADMIN_ORIGIN` | 管理前台的實際 origin，例如 `http://localhost:5174` |

**提供發布服務須同時配置公開基底及一種成果儲存。** 兩者都省略時不掛載名片、A2A、MCP 與消費端目錄。反向代理需轉送 `/v1/`（含專案的名片、A2A 與 MCP）、`/.well-known/oauth-protected-resource/v1/projects/{project}/mcp` 與 `/artifacts/download`（保留完整查詢字串），保留 Authorization，串流停用緩衝。對外網址保留部署前綴，抵達 Gateway 路由時只移除一次。

從本目錄執行 `go run ./cmd/gateway`，或以 `go build ./cmd/gateway` 產生執行檔。資料庫可連線時 `GET /healthz` 回 200。設定管理前台的同源 `/v1` 代理指向 Gateway 監聽地址。管理前台使用瀏覽器實際 origin，即使代理轉送了不同的 Host。

安裝時可用 `openssl rand -hex 32` 產生管理憑證，並用 `openssl rand -base64 32` 產生加密金鑰。重啟使用原資料庫與加密金鑰。更換管理憑證會使舊的管理 session 失效。

遠端服務使用已核准的名片與上游認證。受管服務另需 Provider、模型與節點授權。兩者皆須完成 Project 分配、清冊覆核發布及消費端授權。

## 自治宿主

先由 Flyway 建立 schema。以 `gateway.Open` 或 `gateway.OpenWithAdmin` 開啟服務，`gateway.Config` 設定 `PublicBaseURL`、`Artifacts` 及所需的 `OAuth`、`RemoteConfig`、`Connectors`。將部署前綴下的完整請求交給 `app.Handler()`，結束時呼叫 `app.Close()`。[Go 內嵌範例](examples/embedded/README.md) 使用已發布的別名與 Workspace API Key 送件及查詢。

## 驗證

提供 `GATEWAY_TEST_DATABASE_URL`（專用測試資料庫）後執行 `go test -race -p 1 ./...`。測試資料庫由 Flyway 建立的範本複製並於結束後清理，透過 HTTP 驗證 Project 隔離、最新授權、節點對帳、配額結算及跨實例最後一席的競爭。

執行 `./integration/run.sh workbench` 驗證共用發布流程。Bloodhound、Charlotte 與 LADDI 另依[站點交接清單](docs/guides/product-tenant-acceptance.md)驗證。

Rudy 的模型排錯、首個 Gateway 接入與首版 Skill 試跑可用 `./integration/rudy.sh all` 重播。 [工作台操作指南](docs/guides/rudy-assistant.md) · [三旅程驗收](integration/rudy.sh)

[消費端設定與使用指南](docs/guides/consumer-registration.md)涵蓋 Manifest、審核、指定版本送件與心跳。預設每 10 秒更新。等待可送件使用 Available，等待當下具執行容量使用 Ready。詳見[實連驗證](integration/README.md#消費端註冊與生命週期)。

命令列使用 [corgi](cmd/corgi/README.md) 驗證、比對、提交 Manifest 或等待指定 Agent。工作台實例觀測可用 `GATEWAY_INSTANCE_RETENTION` 調整保留時間，預設 24h、最短 90s。

三語消費端 SDK 可各自獨立驗證：`cd sdks/go && go test -race ./...`、`cd sdks/node && npm run typecheck && npm test`、`cd sdks/java && mvn test`。

## 同源管理台與節點

在 `ui/` 執行 `npm ci` 與 `npm run build`，再從 Gateway 專案根目錄以 `GATEWAY_ADMIN_DIR=ui/admin/dist go run ./cmd/gateway` 啟動。開啟 Gateway 監聽網址即可登入管理台。正式部署可將建置好的前台目錄與 Go 執行檔一併搬移，啟動時指定該目錄。建立 Workspace、Project 及節點後，依[獨立節點設定](runtime/README.md)啟動節點。若由宿主完全自主管理，可直接執行[自治範例](examples/embedded/README.md)。

## 選擇執行方式

| 需求 | 入口 |
| --- | --- |
| 在本機或 DMZ 啟動受管節點 | [Manager 快速部署](deploy/nodes/manager.md) · [Worker 快速部署](deploy/nodes/worker.md) |
| 用互動 Agent 領一件工作 | [MCP 安裝與接線](docs/guides/worker-mcp.md) · [Worker Skill](plugins/worker/skills/corgi-worker/SKILL.md) |
| 自行配置外部 AI 宿主 | [Manager／Worker Skill 指引](docs/guides/worker-adapter.md) |
| 決定模型出口與 Manager 職責 | [執行架構](docs/architecture/execution.md) · [節點契約](contracts/agent-nodes-v1.md) |

內建的框架專用 Worker 暫停開發。通用 MCP 接單與內建 Go 節點各有自己的使用入口。需求、驗收與分工見[功能規格](docs/requirements/agent-nodes/spec.md)、[實作計畫](docs/tracking/implementation.md)與[分工任務](docs/tracking/delegation.md)。

[數學與理化教室](examples/stem-demo/README.md)提供可在工作站啟動的示範網站，包含學生問答頁、送件後端與獨立 Worker。

## 企業 Agent Gateway

獨立服務可接企業 LDAP，Go 宿主可提供具名身分與範圍。管理台支援 Agent 版本發布、任務追查、稽核與成本明細。受管模型支援預算預留、對帳及核准備援，宿主可使用固定兩步工作流試點。正式目錄、門檻與宿主試點需實機簽認。[企業規格](docs/requirements/enterprise-agent-gateway/spec.md) · [本機驗收](docs/tracking/implementation.md#各波合併與驗收) · [維運演練](deploy/enterprise-e4.md) · [工作流試點](examples/workflow-pilot/README.md)

平台及 Project 資源庫管理 Harness 與 Skill。Agent 以固定版本引用資源，任務可追查實際下發及宿主載入狀態。[操作指南](docs/guides/agent-resources.md) · [契約](contracts/agent-resources-v1.md) · [分批驗收](docs/requirements/agent-resources/acceptance.md)

平台管理者可以按 Project 開放、預設套用或強制套用 Harness 與 Skill。Project 保有自有資源，任務會保存生效的固定版本及執行限制。 [平台政策操作指南](docs/guides/agent-resource-policy.md) · [分批驗收](docs/requirements/agent-resource-policy/acceptance.md)

### AI Worker 與 Manager 外掛

Claude Code 可從本機 checkout 以 `claude --plugin-dir ./plugins/worker` 或 `claude --plugin-dir ./plugins/manager` 載入。Worker Skill 隨附 Go 轉接器原始碼與離線啟動器。備妥 Go 1.26 以上、節點設定、憑證與 `CORGI_WORKER_CONFIG` 後即可領件。Manager 外掛含兩個 Skill：`corgi-manager-mode`（Manager 模式／工頭：由常駐的 `worker-mcp serve` 依群組、模型與數量替每個名額領件並啟動宿主）；`corgi-manager`（推論供應服務：確認連線、開放模型、Workspace 與同時推論數，再啟動隨附的 Python 3 服務，支援 inbound 與 outbound）。Worker 外掛的 `corgi-worker` 為 Worker 模式（預設常駐）。連線架構見[對外常駐連線](docs/architecture/execution.md#對外常駐連線)。[Manager 模式](plugins/manager/skills/corgi-manager-mode/SKILL.md) · [推論供應服務](plugins/manager/skills/corgi-manager/SKILL.md)

從 GitHub 安裝可在 Claude Code 執行 `/plugin marketplace add kywk/corgi`，再執行 `/plugin install corgi-worker@corgi` 或 `/plugin install corgi-manager@corgi`（後者含 `corgi-manager-mode` 與 `corgi-manager`）。有既有模型端點的部署也可以只複製 Manager Skill 目錄，以 Python 3 直接執行其中的 scripts/manager.py；設定與 Gateway 授權步驟見該目錄的 SKILL.md。
