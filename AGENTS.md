# Corgi 開發導覽

使用繁體中文與台灣常用詞彙。新工作台採已選定的 A 專案工作台，唯一範圍模型是 Workspace ⊃ Project。整個專案仍在開發、測試與規格釐清階段。API、三語 SDK 與資料庫結構皆可直接調整，不保留向下相容層，不保存或轉移舊資料。只服務舊行為的程式、測試與文件直接刪除。

## SDK、範例與整合測試維護

任何修改（含錯誤修正）只要涉及 API 或改變消費端可觀察到的行為，即使 OpenAPI 定義未變，也要檢查 Go、Java、Node.js 三套 SDK 的影響範圍。在同一變更中同步更新受影響的 SDK 實作、測試、README、使用範例與[消費端串接指南](docs/guides/consumer-integration.md)，並說明呼叫方式、預設值或錯誤處理有何改變。若影響 SDK 行為，執行三套 SDK 的對應測試。

變更 API、授權範圍、節點連線、執行限制或部署預設時，在同一變更中更新受影響的 `examples/` 程式、設定與操作說明，並執行對應範例或契約測試。保留有明確整合用途的範例；移除用途已消失的範例及其引用。

變更上述契約時，同步檢查 `integration/` 的驗收入口、測試資料、斷言及說明，更新受影響項目並執行對應案例。不建立舊版基線、升級重播或退回演練；移除已無驗收用途的工具及引用。交付時列出通過、略過與尚待環境驗證的項目。

## 資料庫 schema（Flyway）

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，以 `scripts/flyway.sh` 執行（設定見 `db/flyway.toml`）。

- 直接更新 Flyway 初始結構，可修改或整併已合併的版本檔，無須為舊結構另建升級遷移。同步核對相依 SQL、版本檢查、測試與文件，從空庫執行 `migrate` 和 `validate`。舊工作包的版本凍結與追加編號規則不再適用。
- Gateway 與其他 Go 程式不執行 DDL，也不內嵌遷移；Gateway 只檢查 Flyway 版本與預期一致。
- 不寫資料轉換或回填遷移；需要重建時清空資料庫後重跑 `migrate`。`flyway clean` 只能在本地或測試資料庫執行。
- 測試資料庫由 Flyway 建立的範本複製，不在測試中手寫建表。

## 本地部署

實際本地部署的名稱、主機、端點、路徑、憑證、設定、操作步驟與驗收紀錄一律存放於 Git 忽略的 `local/<環境>/` 或該入口引用的工作樹外私人目錄。Git 追蹤的檔名、內容、打包資產與提交訊息中的部署範例使用中性名稱與佔位值。提交前檢查暫存差異和打包內容，確認只包含通用資料。

登入、部署、驗測、查核或復原本地環境時，依序載入 `local/AGENTS.md`、選定環境的入口、該入口為本次工作指定的說明或 Skill。缺少本地入口時，可先依通用文件準備，執行實機操作前再確認環境資料。

## v2 開發入口

先讀[系統規格](SPEC.md)與[重構計畫](docs/requirements/v2-refactor/plan.md)。計畫描述目標，現行行為要核對 handler、儲存層與測試。若根目錄有 `.codegraph/`，查找程式先用 CodeGraph，否則用 rg。

| 工作 | 先讀與驗證 |
| --- | --- |
| 控制面、身分、發布、子專案 | [唯一 OpenAPI 3.1](contracts/openapi-v1.json)、[控制面](internal/controlplane/README.md)、[新專案](docs/guides/new-project.md)。維持 camelCase、RFC 9457。改契約後執行 `go generate ./internal/controlplane`，測試授權及跨範圍拒絕。 |
| REST 探索與標準 A2A v1.0／MCP | [協定邊界](docs/adr/0015-standard-data-plane-and-control-plane-split.md)、[三語 SDK](docs/adr/0007-web-consumer-sdks.md)、[消費端指南](docs/guides/consumer-integration.md)。執行 `go test ./internal/controlplane/... ./internal/dataplane/...`。 |
| 節點、排程與部署 | [接入設定](examples/managed-node/README.md)、[HA 驗收](docs/architecture/execution.md)。核對 PostgreSQL、Redis、MinIO 共用狀態，以及 `cmd/corgi-gateway` 的 all、control-plane、data-plane、worker 四模式。 |
| 管理台 | [前端](ui/admin)、[設計系統](ui/packages/design-system)。由 Gateway 驗證身分、動作與範圍，附瀏覽器驗證結果。 |

核對資料面時，涵蓋[三語 SSE 與逾時](docs/guides/consumer-integration.md#三語-sdk-串流)、[子案授權與節點資格](docs/guides/subproject-consumer.md)、[領件與完成](contracts/agent-nodes-v1.md)及 [canonical JSON 回條驗簽](contracts/a2a.md#離線驗證執行回條)。契約檢查執行 `go test -race ./contracts/...`。

直接修改 [Flyway V1](db/migrations/V1__baseline.sql)，維持單一基線。交付時區分已通過的編譯、模擬、契約與實機測試，列出略過或尚待環境驗證的項目。
