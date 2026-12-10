# 17: 瀏覽器子案例對齊單軌管理台

**對應需求：** ST-11、ST-12（ST-A8 驗收後發現）；[交接文件「尚待環境驗證」](../../../handoff/single-track.md#尚待環境驗證)

**What to build:** 安裝 Playwright 之前，瀏覽器子案例都被略過。2026-12-10 安裝 Playwright 1.65.2 與 Chromium、設定瀏覽器環境變數後，以下 13 項在 `aa8fa8d` 上穩定失敗，每項都單獨重跑重現：

| 套件 | 測試 | 失敗摘要 |
| --- | --- | --- |
| `internal/gateway` | `TestPostgresEnterpriseOIDCBrowser` | Workspace 清單斷言不符（只回 `notes-project`） |
| `internal/gateway` | `TestPostgresEA7WorkflowBrowser` | 預期網址 hash `workbench_workspace_id`，實際為 `#projects?workspace_id=…`；工作流程執行清單列數不符 |
| `internal/gateway` | `TestPostgresRudyBrowser`（模型排錯） | 找不到「詢問 Rudy」，對話框未關閉 |
| `internal/gateway` | `TestPostgresRudyApplyBrowser` | 找不到「尚未發布」 |
| `internal/gateway` | `TestPostgresRudyChatDraftBrowser` | 找不到「用 Rudy 詢問草稿」按鈕 |
| `internal/gateway` | `TestPostgresRudyChatHistoryBrowser` | Playwright 失敗 |
| `internal/gateway` | `TestPostgresRudySandboxBrowser` | Playwright 失敗 |
| `internal/gateway` | `TestPostgresRudySandboxTicketBrowser` | 找不到「隔離試跑」連結（30 秒逾時） |
| `integration` | `TestGA7ProjectStatusBrowser` | 以鍵盤從清單開啟 Project 失敗 |
| `integration` | `TestGA8KeyRequestBrowser` | 無法開啟申請表單 |
| `integration` | `TestGA10EventOutletBrowser` | 以標示的表單控制項建立失敗 |
| `integration` | `TestGA13KeyLifecycleBrowser` | 1440px 下以鍵盤篩選即將到期失敗 |
| `integration` | `TestGA14CostLineage` | 1440px 下開啟成本頁失敗 |

初步判斷是腳本過時：它們仍依重建前的管理台路由、hash 參數、按鈕與對話框操作。管理台本身的 ST-A8 smoke、390px 與鍵盤檢查都已通過。

**2026-12-10 拆票：** 首輪判定為 7 項改寫、6 項 Rudy 產品回歸。本票只做 7 項改寫：OIDC、EA7、GA7 Project 狀態、GA8、GA10、GA13、GA14。6 項 Rudy 案例與其背後 3 個管理台回歸移到 [18 號票](18-rudy-console-regressions.md)。

**Blocked by:** 無

**Status:** done（合併回 `develop`）

## 決策

- **逐項判定**：以 [產品](../../../../ui/admin/PRODUCT.md)、[新版規格](../../project-workbench/SPEC.md)、目前 `ui/admin` 原始碼為準，每項測試歸入以下三類之一：
  1. **功能仍在，操作路徑變了**：改寫腳本，對齊目前的路由、hash 參數、無障礙名稱與鍵盤流程。保留原本要驗的行為與跨範圍拒絕斷言。
  2. **只服務已刪除的舊行為**：依 AGENTS.md 直接刪除該測試、它專用的腳本與 fixture，並移除文件中的引用（例如 `integration/README.md` 的案例表）。
  3. **產品回歸**：功能應存在，但管理台確實壞了。這一類不自行修改產品程式，在 `pm-report.md` 列出重現步驟後停下回報。
- **不放寬斷言**：不刪除斷言、不加長逾時、不加 `t.Skip` 來讓測試通過。只能把斷言改成驗證同一個行為在新管理台上的對應操作。
- **Rudy 六項**：不在本票範圍，不修改 `rudy_*` 測試檔，由 18 號票處理。
- **瀏覽器環境**：沿用 `ui/.venv`（Playwright 1.65.2、`PLAYWRIGHT_BROWSERS_PATH=ui/.venv/browsers`）與 `ui/admin/dist`。環境變數清單見 `integration/README.md` 的瀏覽器案例章節，Gateway 套件另需 `GATEWAY_TEST_EA7_ADMIN_DIR`、`GATEWAY_TEST_RUDY_ADMIN_DIR`、`RUDY_BROWSER_PYTHON`、`GATEWAY_RUDY_HISTORY_PLAYWRIGHT`、`GATEWAY_RUDY_SANDBOX_PLAYWRIGHT`。

## 驗收條件

- [x] 13 項各自有判定（改寫、刪除或產品回歸），判定與依據列在 `pm-report.md`（首輪：7 改寫、6 Rudy 回歸移至 18 號票）。
- [x] 7 項改寫完成。
- [x] 改寫的測試在設定瀏覽器環境變數後通過；同一測試連跑兩次都通過。
- [x] 刪除的測試在 repo 中沒有殘留引用（本票無刪除項目）。
- [x] 設定全部瀏覽器環境變數後，`go test -count=1 -p 1 ./internal/gateway/ ./integration/` 除 18 號票的 6 項 Rudy 案例外沒有失敗；仍略過的測試逐項列出原因。
- [x] 未設定瀏覽器環境變數時，`go test -count=1 -p 1 ./...` 照常通過（OpenCode 以 `-race` 驗證；`integration/run.sh all` 28 通過、14 瀏覽器略過）。
- [x] `npm --prefix ui run test:e2e` 仍通過。
- [x] `go build ./...`、`go vet ./...` 通過。
- [x] 文件同步：`integration/README.md` 案例表與實際測試一致。
- [x] 文件同步：交接文件「尚待環境驗證」的瀏覽器子案例一項更新（由 PM 處理）。

## 寫入範圍

- `internal/gateway` 的 `enterprise_oidc_test.go`、`workflows_postgres_test.go` 中的瀏覽器測試函式，以及它們內嵌或引用的 Playwright 腳本。
- `integration/` 上列測試檔與其瀏覽器腳本、`integration/README.md`。
- 刪除時一併刪除只供該測試使用的 fixture 與 helper。
- 不改 `ui/admin`、`ui/scripts/smoke.py`、Gateway 正式程式與 `rudy_*` 測試檔。
- 交接文件由 PM 更新。
