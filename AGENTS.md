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

| 開始的工作 | 先讀 |
| --- | --- |
| Access Client、消費端註冊、Agent 配給、SDK 握手與心跳、Manifest 或註冊審核中心 | [目標規格](docs/requirements/consumer-registration/spec.md)、[開工說明](docs/requirements/consumer-registration/kickoff.md)、[分工](docs/requirements/consumer-registration/tasks.md)。此範圍以 Q1–Q74 為最新設計，現行功能依實作與契約核對。 |
| Subproject、子專案繼承、外部專案識別碼或跨 Workspace 移轉 | [目標規格](docs/requirements/subproject/spec.md)、[開工說明](docs/requirements/subproject/kickoff.md)、[分工](docs/requirements/subproject/tasks.md)。承接 PA51／B5，依 Q1–Q41 設計。現行行為仍須核對實作與契約。 |
| 多專案 API Key、Project Slug、Project／Agent／Group 獨立啟停 | [目標規格](docs/requirements/project-availability/spec.md)、[開工說明](docs/requirements/project-availability/kickoff.md)、[分工](docs/requirements/project-availability/tasks.md)。本功能依此設計取代舊工作包的單專案 Key 與全域發布別名假設。 |
| 企業級 Agent Gateway 重構、上游登錄、Web 後端與 AI Agent 串接 | [目標規格](docs/requirements/agent-gateway/spec.md)、[開工說明](docs/requirements/agent-gateway/kickoff.md)、[分批任務](docs/requirements/agent-gateway/tasks.md)。以該規格決定重構方向，現行介面依實作與契約判定。 |
| 決定需求、角色、作用範圍或下游調用行為 | [產品](ui/admin/PRODUCT.md)、[新版規格](docs/requirements/project-workbench/SPEC.md) |
| 修改登入、導覽、表單、工作清單或手機版 | [設計](ui/admin/DESIGN.md)、[可操作原型](docs/design/agent-platform/index.html)。正式 React 前台位於 `ui/admin`，共用元件位於 `ui/packages/design-system`。 |
| 對接端點、憑證、角色或排程 | [HTTP v1](contracts/http-v1.md)、[OpenAPI](contracts/openapi-v1.json)、[消費端串接指南](docs/guides/consumer-integration.md)。核對 handler、儲存層及契約測試，再變更呼叫端。 |
| 維護 Web 後端消費端三語 SDK（Go / Java / Node.js） | [ADR-0007](docs/adr/0007-web-consumer-sdks.md)、[Go SDK](sdks/go/README.md)、[Java SDK](sdks/java/README.md)、[Node.js SDK](sdks/node/README.md)。執行面與 `admin` 管理面嚴格分離，變更契約時同步驗證三語測試。 |
| 單軌重建的決策、驗收結果與已知限制 | [單軌重建交接](docs/handoff/single-track.md)、[驗收紀錄](docs/requirements/single-track/acceptance.md) |
| 修改節點連線、session、WebSocket／長輪詢、Manager／Worker 常駐服務或推論供應服務 | [對外常駐連線規格](docs/requirements/outbound-sessions/spec.md)、[介面設計](docs/requirements/outbound-sessions/interfaces.md)、[開工說明](docs/requirements/outbound-sessions/kickoff.md) |
| 修改消費端 Key 的歸屬、核發審核、輪替、暫停、離職交接、複核、外洩通報、Key 層級成本或流量、事件出口 | [消費端治理規格](docs/requirements/consumer-governance/spec.md)、[介面設計](docs/requirements/consumer-governance/interfaces.md)、[開工說明](docs/requirements/consumer-governance/kickoff.md) |
| 拆工、選擇可並行任務或回報進度 | [實作計畫](docs/requirements/project-workbench/plan.md)、[分工任務](docs/requirements/project-workbench/tasks.md)。先確認相依契約及檔案所有權，再依領域分工。 |

若根目錄已有 `.codegraph/`，查找程式優先使用 CodeGraph；其餘情況使用 `rg`。需要的專案知識依任務載入。

原型的 sessionStorage、角色切換、模擬模型清單與費率只供互動驗證。正式讀寫由 Gateway 驗證身分、動作與範圍。交付時附相對應的契約、跨範圍拒絕、schema 或瀏覽器驗證結果，並區分已驗證項目與尚待環境驗證項目。
