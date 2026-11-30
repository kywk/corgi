# Corgi

Corgi 是可獨立部署或內嵌的 Agent Gateway，為各 Project 管理任務、執行節點、工具授權與共享席位。外部 Agent 可透過 A2A 委派任務，受管 Worker 可透過領域 callback 或 MCP 使用工具。

- Gateway 管理與節點整合：[HTTP v1 契約](contracts/http-v1.md) · [OpenAPI 3.1](contracts/openapi-v1.json)
- 跨服務互通：[A2A 任務](contracts/a2a.md) · [MCP 工具](contracts/mcp.md)
- 升級現有部署或 Go 宿主：[升級指南](docs/migration-agent-interop.md)

## 啟動獨立服務

準備 Go 1.23 與一個專用 PostgreSQL 資料庫。Gateway 在啟動時套用遷移，連線帳號須能在其 schema 建立資料表。

| 環境變數 | 用途 |
| --- | --- |
| `GATEWAY_DATABASE_URL` | PostgreSQL 連線字串 |
| `GATEWAY_ADMIN_TOKEN` | 部署端配置的管理 Bearer，可用於取得管理 session |
| `GATEWAY_ENCRYPTION_KEY` | 32 bytes 的 base64 編碼，用於加密模型憑證 |
| `GATEWAY_ADMIN_DIR` | 管理前台建置輸出目錄；設定後同一執行檔提供管理頁及 API |
| `GATEWAY_ADDR` | 監聽地址，預設 `127.0.0.1:8080` |
| `GATEWAY_ADMIN_ORIGIN` | 管理前台的實際 origin，例如 `http://localhost:5174` |

從本目錄執行 `go run ./cmd/gateway`，或以 `go build ./cmd/gateway` 產生執行檔。資料庫可連線時 `GET /healthz` 回 200。設定管理前台的同源 `/v1` 代理指向 Gateway 監聽地址。管理前台使用瀏覽器實際 origin，即使代理轉送了不同的 Host。

安裝時可用 `openssl rand -hex 32` 產生管理憑證，並用 `openssl rand -base64 32` 產生加密金鑰。重啟使用原資料庫與加密金鑰。更換管理憑證會使舊的管理 session 失效。

以管理 API 建立 Project、綁定 Workspace、套用政策，再核發消費端及節點各自的憑證。節點報到後可領取能力、模型及資源池均符合的任務。模型設定包含指定的 Chat Completions URL、供應商模型名與憑證。管理 API 回傳憑證設定狀態。

## 自治宿主

宿主使用 `gateway.Open(ctx, gateway.Config{...})` 開啟資料庫與遷移，將 `app.Handler()` 掛到 `/v1/`，並於關閉時呼叫 `app.Close()`。透過 `gateway.IdentityProvider` 可將宿主驗證完成的使用者及 Workspace 傳給 Gateway。宿主可用平台管理角色做本地初始化，再接上自己的執行節點與領域工具。

## 驗證

提供 `GATEWAY_TEST_DATABASE_URL` 後執行 `go test -race ./...`。測試會在 PostgreSQL 建立與清理各自的測試 schema，透過 HTTP 驗證 Project 隔離、最新授權、節點對帳、配額結算及跨實例最後一席的競爭。

## 同源管理台與節點

在 `ui/` 執行 `npm ci` 與 `npm run build`，再從 Gateway 專案根目錄以 `GATEWAY_ADMIN_DIR=ui/admin/dist go run ./cmd/gateway` 啟動。開啟 Gateway 監聽網址即可登入管理台。正式部署可將建置好的前台目錄與 Go 執行檔一併搬移，啟動時指定該目錄。建立 Project 及節點後，依[獨立節點設定](runtime/README.md)啟動節點。若由宿主完全自主管理，可直接執行[自治範例](examples/embedded/README.md)。

## 選擇執行方式

| 需求 | 入口 |
| --- | --- |
| 在本機或 DMZ 啟動受管節點 | [Manager 快速部署](deploy/nodes/manager.md) · [Worker 快速部署](deploy/nodes/worker.md) |
| 用互動 Agent 領一件工作 | [MCP 安裝與接線](docs/guides/worker-mcp.md) · [Worker Skill](skills/corgi-worker/SKILL.md) |
| 自行整合 Pi、Hermes、dsh 等框架 | [Worker adapter 開發指南](docs/guides/worker-adapter.md) |
| 決定模型出口與 Manager 職責 | [執行架構](docs/architecture/execution.md) · [節點契約](contracts/agent-nodes-v1.md) |

內建的框架專用 Worker 暫停開發。通用 MCP 接單與內建 Go 節點各有自己的使用入口。需求、驗收與分工見[功能規格](docs/requirements/agent-nodes/spec.md)、[實作計畫](docs/tracking/implementation.md)與[分工任務](docs/tracking/delegation.md)。
