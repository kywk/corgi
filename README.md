# Corgi

**部署與接入**　[建置、空庫及換版腳本](deploy/README.md) · [新專案設定指南](docs/guides/new-project.md) · [三語 SDK 安裝](docs/guides/subproject-consumer.md) · [可執行範例](examples/consumer-registration/README.md) · [雙消費端交接](docs/handoff/subproject.md)

Corgi 是可分角色部署的 Agent Gateway。公司目錄支援遠端 A2A 服務與受管 Agent。管理者授權 Workspace、分配到 Project，再以穩定別名發布 Agent 或 Group。Web 後端與 AI Agent 依業務契約呼叫，Gateway 依授權處理派工、成果、費用與稽核。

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
| [cmd/corgi-gateway](cmd/corgi-gateway/) | 獨立 Gateway 程序與部署設定 |
| `internal/controlplane/`、`internal/dataplane/`、`internal/scheduler/` | Gateway HTTP 路由、排程、資料存取、與套件測試；不含 DDL，schema 在 `db/migrations/` |
| `cmd/` | 可執行程式入口含 `corgi-gateway`、`corgi-node`、`corgi-worker-mcp` 與[消費端 CLI](cmd/corgi/README.md) |
| `runtime/` | 節點、Manager、Worker 與 MCP 用戶端共用的 Go 套件 |
| `ui/` | 管理前台、Starter 與共用設計元件 |
| `contracts/`、`integration/` | 對外協定與 OpenAPI 契約測試、跨程序整合測試 |
| `docs/`、`deploy/` | 設計與操作文件、部署設定與腳本 |
| `examples/`、`plugins/` | 宿主與 Worker 整合範例、Worker 技能 |
| `sdks/` | Web 後端三語消費端 SDK（[Go](sdks/go/README.md)、[Java](sdks/java/README.md)、[Node.js](sdks/node/README.md)），含獨立 `admin` 消費端註冊模組 |

[A2A](internal/dataplane/a2a/) 與 [MCP](internal/dataplane/mcp/) 共用專案授權與任務分派。節點領件與過期回收見[排程器](internal/scheduler/)。

## 消費端快速入門

使用 Workspace API Key 探索 `GET /v1/projects/{projectIdOrSlug}/agents`，依回傳的正式專案網址呼叫 A2A 或 MCP。詳見[串接指南](docs/guides/consumer-integration.md)。

## 啟動獨立服務

依[Gateway 設定](cmd/corgi-gateway/README.md)準備 PostgreSQL V1、Redis 與金鑰，執行 `go run ./cmd/corgi-gateway --mode=all`。可分開啟動 `control-plane`、`data-plane` 與 `worker`。

## 驗證

執行 `go build ./cmd/...` 和 `go test -race ./internal/... ./cmd/... ./runtime/...`。在具備 Docker 的環境執行 `bash integration/gateway-v1.sh` 可一併驗證 Flyway 與各模式的啟停。

## 同源管理台與節點

在 `ui/` 執行 `npm ci` 與 `npm run build`，再從根目錄執行 `GATEWAY_ADMIN_DIR=ui/admin/dist go run ./cmd/corgi-gateway`。管理台預設掛載於 `/admin`。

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
