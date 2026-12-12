# Corgi

企業級 Agent Gateway 目標架構（規劃中）：[需求與文件索引](docs/requirements/agent-gateway/spec.md) · [架構流程圖](docs/requirements/agent-gateway/architecture.md) · [Web 後端串接設計](docs/requirements/agent-gateway/downstream.md) · [分批交付](docs/requirements/agent-gateway/plan.md) · [開工說明](docs/requirements/agent-gateway/kickoff.md)。

新版企業工作台開發入口：[產品](PRODUCT.md) · [規格與既有功能對接](SPEC.md) · [設計](DESIGN.md) · [分工與驗收](docs/requirements/project-workbench/tasks.md)。

維運工作台改版：[操作規格](docs/requirements/operations-workbench/spec.md) · [分批交付](docs/requirements/operations-workbench/plan.md) · [開工與派工](docs/requirements/operations-workbench/kickoff.md)。

Corgi 是可獨立部署或內嵌的 Agent Gateway。平台管理者在公司 Agent 目錄管理執行設定，並將 Agent 分配給各 Project 的 Workspace。宿主以穩定的 Agent ID 送件，Gateway 負責排程、工具授權、模型額度與任務費率。外部 Agent 可透過 A2A 委派任務，Worker 可透過領域 callback 或 MCP 使用工具。

- Gateway 管理與節點整合：[HTTP v1 契約](contracts/http-v1.md) · [OpenAPI 3.1](contracts/openapi-v1.json)
- 跨服務互通：[A2A 任務](contracts/a2a.md) · [MCP 工具](contracts/mcp.md)
- Schema 與遷移：只由 Flyway 管理，見 [AGENTS.md](AGENTS.md#資料庫-schemaflyway) 與 `db/migrations/`

## 原始碼導覽

| 目錄或檔案 | 內容 |
| --- | --- |
| `gateway.go` | 宿主內嵌用的公開 Go API |
| `internal/gateway/` | Gateway HTTP 路由、排程、資料存取、與套件測試；不含 DDL，schema 在 `db/migrations/` |
| `cmd/` | 可執行程式入口：`gateway`、`node`、`worker-mcp` |
| `runtime/` | 節點、Manager、Worker 與 MCP 用戶端共用的 Go 套件 |
| `ui/` | 管理前台、Starter 與共用設計元件 |
| `contracts/`、`integration/` | 對外協定與 OpenAPI 契約測試、跨程序整合測試 |
| `docs/`、`deploy/` | 設計與操作文件、部署設定與腳本 |
| `examples/`、`skills/` | 宿主與 Worker 整合範例、Worker 技能 |

維護 A2A 參數格式時，從 [a2aparams](internal/gateway/a2aparams/) 查看欄位別名、重複欄位與 metadata 規則；Gateway 負責將解析錯誤轉為 JSON-RPC 回應。節點回報的模型就緒規則集中在 [node_readiness.go](internal/gateway/node_readiness.go)，任務領取與指派則在 [nodes.go](internal/gateway/nodes.go)。

## 消費端快速入門

先由平台管理者建立 Workspace 與 Project，建立 `notes-summary` 並發布到該 Project，再為 Project 核發 Project key。受管 Agent 另需完成 Provider 模型授權及節點報到。[目錄與分配範例](contracts/http-v1.md#公司-agent-目錄與-project-agent)

在宿主後端設定 `CORGI_PROJECT_KEY` 與已驗證的原使用者 `CORGI_USER_ID`。從探索回應的 `targets[]` 取得送件用的目標。

```sh
CORGI_URL='http://127.0.0.1:8080'
corgi_api() {
  curl -fsS -H "Authorization: Bearer $CORGI_PROJECT_KEY" \
    -H "X-Gateway-User-ID: $CORGI_USER_ID" "$@"
}

corgi_api "$CORGI_URL/v1/targets"
corgi_api "$CORGI_URL/v1/tasks" -H 'Content-Type: application/json' \
  --data '{"target":{"type":"agent","id":"notes-summary"},"input":{"text":"請摘要這則筆記。"},"idempotency_key":"notes-1"}'
```

從 `202 Accepted` 回應取得 `task_id`，代入下列指令。送件回應若遺失，以同一使用者和原內容重送即可取回原 `task_id`。每筆新工作使用新的 `idempotency_key`。平台可以在維持同一 Agent ID 的情況下更換模型或節點。

```sh
corgi_api "$CORGI_URL/v1/tasks/TASK_ID"
```

任務成功後，宿主依原使用者權限用 `result_ref` 讀取領域結果。需要 A2A 時，由部署者在 Gateway 設定相同的 Agent ID。[HTTP 消費契約](contracts/http-v1.md#消費端) · [A2A 設定](contracts/a2a.md#設定)

## 啟動獨立服務

準備 Go 1.21 以上（`go.mod` 以 `toolchain go1.27.5` 固定版本，`GOTOOLCHAIN=auto` 時會自動切換到該版本）與一個專用 PostgreSQL 資料庫。先以 `scripts/flyway.sh migrate` 建立 schema（連線設定見 `db/flyway.toml`）；Gateway 不執行 DDL，啟動時只檢查 Flyway 版本與預期一致。

| 環境變數 | 用途 |
| --- | --- |
| `GATEWAY_DATABASE_URL` | PostgreSQL 連線字串 |
| `GATEWAY_BOOTSTRAP_TOKEN` | 部署端配置的管理 Bearer，可用於取得管理 session |
| `GATEWAY_ENCRYPTION_KEY` | 32 bytes 的 base64 編碼，用於加密模型憑證 |
| `GATEWAY_ADMIN_CONFIG` | [LDAP 登入設定](contracts/http-v1.md#ldap-登入設定)，含 LDAPS 位址、查詢帳號與目錄屬性 |
| `GATEWAY_ADMIN_DIR` | 管理前台建置輸出目錄；設定後同一執行檔提供管理頁及 API |
| `GATEWAY_ADDR` | 監聽地址，預設 `127.0.0.1:8080` |
| `GATEWAY_ADMIN_ORIGIN` | 管理前台的實際 origin，例如 `http://localhost:5174` |

從本目錄執行 `go run ./cmd/gateway`，或以 `go build ./cmd/gateway` 產生執行檔。資料庫可連線時 `GET /healthz` 回 200。設定管理前台的同源 `/v1` 代理指向 Gateway 監聽地址。管理前台使用瀏覽器實際 origin，即使代理轉送了不同的 Host。

安裝時可用 `openssl rand -hex 32` 產生管理憑證，並用 `openssl rand -base64 32` 產生加密金鑰。重啟使用原資料庫與加密金鑰。更換管理憑證會使舊的管理 session 失效。

以管理 API 建立 Workspace 與 Project、套用政策、授權 Provider 並分配公司 Agent，再核發消費端 Key 及節點各自的憑證。節點報到後可領取能力、模型及資源池均符合的任務。`gateway` 路由的模型設定包含指定的 Chat Completions URL、供應商模型名與憑證。管理 API 回傳憑證設定狀態。

## 自治宿主

宿主使用 `gateway.Open(ctx, gateway.Config{...})` 開啟資料庫（schema 須已由 Flyway 建立），將 `app.Handler()` 掛到 `/v1/`，並於關閉時呼叫 `app.Close()`。宿主可透過 `gateway.IdentityProvider` 傳入驗證後的身分。內嵌範例透過平台管理身分完成本地初始化，再以 Workspace 的 Project key 與原使用者送件並查詢。[自治範例](examples/embedded/README.md)

## 驗證

提供 `GATEWAY_TEST_DATABASE_URL`（專用測試資料庫）後執行 `go test -race -p 1 ./...`。測試資料庫由 Flyway 建立的範本複製並於結束後清理，透過 HTTP 驗證 Project 隔離、最新授權、節點對帳、配額結算及跨實例最後一席的競爭。

Bloodhound、Charlotte 與 LADDI 的合成租戶驗收可用 `./integration/run.sh PT` 重播。 [合成配置、驗收與站點交接](docs/guides/product-tenant-acceptance.md)

Rudy 的模型排錯、首個 Gateway 接入與首版 Skill 試跑可用 `./integration/rudy.sh all` 重播。 [工作台操作指南](docs/guides/rudy-assistant.md) · [三旅程驗收](integration/README.md#rudy-正式三旅程)

## 同源管理台與節點

在 `ui/` 執行 `npm ci` 與 `npm run build`，再從 Gateway 專案根目錄以 `GATEWAY_ADMIN_DIR=ui/admin/dist go run ./cmd/gateway` 啟動。開啟 Gateway 監聽網址即可登入管理台。正式部署可將建置好的前台目錄與 Go 執行檔一併搬移，啟動時指定該目錄。建立 Workspace、Project 及節點後，依[獨立節點設定](runtime/README.md)啟動節點。若由宿主完全自主管理，可直接執行[自治範例](examples/embedded/README.md)。

## 選擇執行方式

| 需求 | 入口 |
| --- | --- |
| 在本機或 DMZ 啟動受管節點 | [Manager 快速部署](deploy/nodes/manager.md) · [Worker 快速部署](deploy/nodes/worker.md) |
| 用互動 Agent 領一件工作 | [MCP 安裝與接線](docs/guides/worker-mcp.md) · [Worker Skill](skills/corgi-worker/SKILL.md) |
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
