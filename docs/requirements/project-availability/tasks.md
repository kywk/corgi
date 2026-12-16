# 分工、寫入範圍與交接

> B5／PA51 已由[子專案 Q1–Q41](../subproject/spec.md) 接手。實作與驗收依[新工作包](../subproject/kickoff.md)，本頁其餘批次維持原範圍。

依[分批計畫](plan.md)與[清冊](inventory.md)核對維護範圍。PA 編號供追溯原分工，CR4 實作及共享檔案依[註冊分工](../consumer-registration/tasks.md)。PA51 另案處理。Go 檔名相對於 `internal/gateway/`。

| 任務 | 主責與寫入範圍 | 前置任務 | 交付與退出條件 |
| --- | --- | --- | --- |
| PA01 | 整合者，需求文件與契約變更清單 | 無 | 核對專案授權、配給快照與管理入口。交付欄位、錯誤、權限及狀態對照 |
| PA02 | QA，`integration/testdata/` 共用樣本 | PA01 | 核對跨 Workspace 拒絕、同名配給隔離與開關樣本，三語 HTTP 另驗 |
| PA11 · B1 | 資料工程，`db/`、`internal/testdb/` | PA02 | 重整 Flyway 初始結構。驗證空庫、唯一性、複合關聯及交易，核對版本與測試範本 |
| PA12 · B1 | 身分工程，`consumer_identity*.go`、`key_*.go` | PA11 | Workspace Key 核發及生命週期、每專案授權、遮罩與撤權，拒絕跨 Workspace |
| PA13 · B1 | 專案工程，`projects.go`、`project_status.go`、`publication_store.go`、`workbench_publications.go` | PA11 | ID、Slug、專案內別名、三種獨立開關，權限與稽核測試 |
| PA21 · B2 | 消費端 API，握手與狀態 handler、`publication_directory.go` | PA12、PA13 | 驗證指定專案、有效狀態及可見範圍，停用目標可判定，隱藏未授權資料 |
| PA22 · B2 | 執行工程，`invocation.go`、派工及群組選員 | PA12、PA13 | 依專案解析目標，重新檢查新請求，證明跨專案、過期快取及群組不能繞過停用 |
| PA31 · B3 | Go SDK，`sdks/go/` | PA02，串接需 PA21、PA22 | 共通 SDK 驗收，另驗證併發讀寫與取消 |
| PA32 · B3 | Java SDK，`sdks/java/` | 同 PA31 | 共通 SDK 驗收，另驗證排程器及關閉後的回呼 |
| PA33 · B3 | Node.js SDK，`sdks/node/` | 同 PA31 | 共通 SDK 驗收，另驗證計時器與事件監聽清理 |
| PA34 · B3 | 前端，`ui/admin/src/` 的 keys、projects、publication、consumer-grants 及共用導覽與 API | PA02，串接需 PA12、PA13、PA21 | 授權摘要與展開、搜尋、權限控制、專案及目標開關、雙瀏覽器證據 |
| PA41 · B4 | QA，`integration/`、`examples/` | PA21、PA22、PA31–PA34 | 在每個受影響批次同步維護案例，最終跑真實 Gateway、三語及範例，核對[驗收矩陣](acceptance.md) |
| PA42 · B4 | 整合者，正式契約、組裝及串接指南 | PA41 | 彙整各批證據，查核舊介面與文件引用已清除，回報可放行範圍 |
| PA51 · B5 | [子專案工作包](../subproject/tasks.md) | PA42 | SP0–SP5 核心交付，SP6 另驗預算與報表 |

**共通 SDK 驗收**依[三語規格](../consumer-registration/sdk.md)與[心跳](../consumer-registration/heartbeat.md)核對等待、取消、通知、失效、重載與固定版本送件。

**共享檔案**由 PA01 整合者統一維護 `contracts/`、`docs/guides/consumer-integration.md`、`protocol_routes.go`、`http.go` 與 `gateway.go`。各主責交付 handler、契約差異與測試給整合者。PA12 與 PA13 可並行，PA21 與 PA22 共用同一份授權判定，PA31–PA34 按目錄平行。若需要共寫同一檔案，先由整合者分配唯一寫入者。

## Wave 4 回歸與整合

| 工作 | 驗收範圍 | 提交 |
| --- | --- | --- |
| PA43、PA44 | 營運台與角色測資、撤權後複核清單與任務追蹤 | `af6ca43`、`f62a081` |
| PA45、PA46 | 成果下載專案綁定、Rudy 建立專案衝突與正式 ID 回執 | `83c84a7`、`1d77878` |
| PA47～PA50 | A4 工具授權、GA3～16 金鑰治理與專案狀態瀏覽器回歸 | `3d7f4bf`、`616fb67`、`5db1391`、`26e79de` |
| PA34 | 唯讀遮罩、選單欄位與雙瀏覽器驗證 | `5629017`、`122d61b`、`fd30fb1` |
| PA41 | 三語核發與交接、A2A 原因碼、跨專案結果、真實 Gateway 驗證 | `66307c0`、`6b741d3`、`bac3d1c`、`1df0924`、`4bfef99` |
