# Corgi 開發與驗證

[English](../en/guides/development.md) | 繁體中文

[開發入口](../../AGENTS.md) · [系統規格](../../SPEC.md)

## v1 凍結

凍結範圍是 REST、A2A Extension、Outbound 訊框、事件、三語 SDK 的公開介面、`GATEWAY_` 環境變數名稱，以及已發布的 Flyway 版本檔。原因與取捨見 [ADR-0021](../adr/0021-freeze-v1-contract-at-rc1.md)。

- **疊加**：新增操作、選填的請求欄位、回應欄位、列舉值或環境變數。
- **其他變更另開新介面**：改名、移除、改為必填、縮小允許值、改變預設值或錯誤碼的意義，都走 `/v2` 路徑、新的 Extension URI 或新的變數名稱，並保留 v1。
- `go test ./contracts/... ./internal/platform/config` 比對 `contracts/baseline/`，紅燈時修改程式或契約來恢復相容。
- `contracts/baseline/` 只在發布新版本時更新，用來納入該版新增的內容。同時在 [CHANGELOG](../../CHANGELOG.md) 記錄變更。

內部實作不受凍結限制。確認沒有呼叫端的內部程式、測試與文件直接刪除。

## SDK、範例與整合測試維護

任何修改（含錯誤修正）只要涉及 API 或改變消費端可觀察到的行為，即使 OpenAPI 定義未變，也要檢查 Go、Java、Node.js 三套 SDK 的影響範圍。在同一變更中同步更新受影響的 SDK 實作、測試、README、使用範例與[消費端串接指南](consumer-integration.md)，並說明呼叫方式、預設值或錯誤處理有何改變。若影響 SDK 行為，執行三套 SDK 的對應測試。

變更 API、授權範圍、節點連線、執行限制或部署預設時，在同一變更中更新受影響的 `examples/` 程式、設定與操作說明，並執行對應範例或契約測試。保留有明確整合用途的範例；移除用途已消失的範例及其引用。

變更上述契約時，同步檢查 `integration/` 的驗收入口、測試資料、斷言及說明，更新受影響項目並執行對應案例。移除已無驗收用途的工具及引用。交付時列出通過、略過與尚待環境驗證的項目。

## 程式規模與品質

所有新開發與重構皆須遵守以下門檻（參考 `code-refactor` 異味與安全原則），避免再度出現數萬行巨型單檔或失控的單體模組：

- **檔案規模**：單一實作檔案目標 **≤ 400 行**，軟上限 **500 行**，硬上限 **800 行**（自動生成檔如 OpenAPI codegen、Flyway SQL 基線除外）。接近上限前必須依職責與資料分群拆檔，禁止把多個 handler、store 或流程塞進同一檔。
- **函式與複雜度**：單一函式目標 **≤ 40 行**（上限 60 行）、巢狀深度 **≤ 3 層**、參數 **≤ 4 個**（超過改用參數物件／struct）。環狀複雜度目標 **≤ 10**、硬上限 **15**，認知複雜度目標 **≤ 15**、硬上限 **20**。複雜分支優先採守衛子句（Guard Clauses）、拆分階段（Split Phase）或查表／策略模式。
  - CI 以 `scripts/check-complexity.sh` 檢查 Go 實作的硬上限，測試檔除外。提交前可在本機執行。
  - 介於目標與硬上限之間時，若是同一筆交易內依序執行並檢查錯誤，保留直線流程，讓交易順序一眼可見。其他情況先拆分。
- **關注點分離與模組邊界**：
  - HTTP／WebSocket 適配層只處理參數解析、驗證、授權與回應編碼，**嚴禁直接撰寫 SQL**。
  - 跨領域模組嚴禁循環依賴，也不得直接讀寫其他領域的資料表；所有外部依賴透過建構子／介面注入，禁止可變全域狀態。
  - 同一份知識維護單一來源（DRY），但遵守三次法則（≥ 3 處重複或已排定需求才抽象，避免過度泛化 YAGNI）。
- **小步驗證與即時清理**：
  - 每次修改維持可編譯、小步提交，動手前先有測試安全網，修改後立即執行對應測試與 lint／format；紅燈不疊加修補。
  - 確認無呼叫端的無用程式碼直接刪除，不留註解掉的舊碼或過渡相容層。

## 文件

- 每份 `README.md` 使用英文，旁邊放 `README.zh-TW.md`。兩份在開頭互相連結，內容一致。
- 給使用者、部署者、串接者與貢獻者的文件，英文版放在 `docs/en/`，路徑與檔名對應中文版。修改其中一份時，同一次更新另一份。
- `AGENTS.md`、ADR、設計規範、需求追蹤、變更紀錄與 `docs/history/` 不翻譯。英文文件連到這些內容時標示為中文。
- 提交前執行 `node scripts/check-docs.mjs`，檢查相對連結、段落錨點、中英對應，以及隨套件散布的授權檔。CI 執行相同檢查。

## 資料庫 schema（Flyway）

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，以 `scripts/flyway.sh` 執行（設定見 `db/flyway.toml`）。

- 已發布的版本檔（列在 `contracts/baseline/migrations.sha256`）保持原樣，連註解也不改，因為 Flyway 會核對校驗碼。調整結構一律新增下一個 `V<n>__<說明>.sql`，並更新 `database.SchemaVersion`。
- **每個新版本檔都要讓上一版 Gateway 照常運作**：先新增表或可為空的欄位，程式改用之後，再於後續版本移除舊欄位。這讓滾動升級和退回舊映像都不需要還原資料庫。需要回填的資料寫在同一個版本檔。
- 新版本檔要從空庫與上一版資料庫各執行一次 `migrate`、`validate`。
- DDL 只由 Flyway 執行。Gateway 啟動時檢查版本：比程式舊就拒絕啟動，比程式新則記錄警告並繼續。
- `flyway clean` 只能在本地或測試資料庫執行。
- 測試資料庫由 Flyway 建立的範本複製，不在測試中手寫建表。一律用 `testdb.New(t)`，不另設連線變數，否則 CI 會略過該測試。

## 依變更範圍驗證

| 工作 | 先讀與驗證 |
| --- | --- |
| 控制面、身分、發布、子專案 | [唯一 OpenAPI 3.1](../../contracts/openapi-v1.json)、[控制面](../../internal/controlplane/README.zh-TW.md)、[新專案](new-project.md)。維持 camelCase、RFC 9457。改契約後執行 `go generate ./internal/controlplane`，測試授權及跨範圍拒絕。 |
| REST 探索與標準 A2A v1.0／MCP | [協定邊界](../adr/0015-standard-data-plane-and-control-plane-split.md)、[三語 SDK](../adr/0007-web-consumer-sdks.md)、[消費端指南](consumer-integration.md)。執行 `go test ./internal/controlplane/... ./internal/dataplane/...`。 |
| 資料面效能 | [熱路徑的成本](../../SPEC.md#熱路徑的成本)。執行 `go test ./cmd/corgi-gateway -run TestHotPathCost`。SQL 次數上限只能調低，確需調高時在提交說明寫出原因。 |
| 節點、排程與部署 | [Outbound 連線](outbound-sessions-deploy.md)、[HA 驗收](../architecture/execution.md)。核對 PostgreSQL、Redis、MinIO 共用狀態，以及 `cmd/corgi-gateway` 的 all、control-plane、data-plane、worker 四模式。 |
| 管理台 | [前端](../../ui/admin)、[設計系統](../../ui/packages/design-system)。由 Gateway 驗證身分、動作與範圍，附瀏覽器驗證結果。 |

核對資料面時，涵蓋[三語 SSE 與逾時](consumer-integration.md#三語-sdk-串流)、[子案授權與節點資格](subproject-consumer.md)、[領件與完成](upstream-agent-integration.md)及 [canonical JSON 回條驗簽](../../contracts/a2a.md#離線驗證執行回條)。契約檢查執行 `go test -race ./contracts/...`。

交付時區分已通過的編譯、模擬、契約與實機測試，列出略過或尚待環境驗證的項目。
