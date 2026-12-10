# 18: Rudy 管理台回歸修正

**對應需求：** ST-11（17 號票判定時發現）；[產品](../../../../ui/admin/PRODUCT.md) 的撤權清除規則；Rudy 私人歷程與隔離試跑契約

**What to build:** 17 號票逐項判定時，6 項 Rudy 瀏覽器案例的失敗背後是 3 個管理台產品回歸。本票修正這 3 個回歸，並讓 6 項 Rudy 瀏覽器案例對齊單軌管理台後通過。

| 回歸 | 現象 | 線索 |
| --- | --- | --- |
| 一、撤權後 Rudy 對話框不關閉 | 讀者同時持有兩個 Workspace 的角色。撤銷其中一個後，Gateway 對原 Workspace 已回 404，但已開啟的「Rudy 模型排錯」對話框仍在。 | `rudy-model-diagnosis.tsx` 依 hash 判定是否保留對話框；`main.tsx` 的會話輪詢與 `workbench-console.tsx` 的範圍重檢沒有關閉它。 |
| 二、Project 私人對話建在 Workspace 範圍 | 從任務明細或 Project 資源草稿開啟 Rudy 送出第一問時，私人對話建立請求沒帶 Project，之後的 Project 問答、歷程讀取與交接查不到對話。 | `rudy-chat.tsx` 送出前自動建立對話；`rudy-history-api.ts` 的建立、讀取與交接沒傳 `project_id`；Gateway 端 `rudy_history.go` 依請求的 `project_id` 查找，`rudy_handoff_evidence.go` 拒絕範圍不符的 Project 證據。 |
| 三、隔離試跑仍用舊模型欄位 | 試跑表單讀模型選項的 `id`，但 Gateway 的 `sandboxModelOption` 只回 `provider_id`、`model_id`；提交只送 `model_id`，也漏送 Gateway 必驗的 `input_kind: "synthetic"`，預檢無法成功。 | `ui/admin/src/rudy-sandbox.tsx`；`internal/gateway/rudy_sandbox_options.go`、`rudy_sandbox.go`。 |

受影響的 6 項瀏覽器案例：`TestPostgresRudyBrowser`（模型排錯）、`TestPostgresRudyApplyBrowser`、`TestPostgresRudyChatDraftBrowser`、`TestPostgresRudyChatHistoryBrowser`、`TestPostgresRudySandboxBrowser`、`TestPostgresRudySandboxTicketBrowser`。腳本本身也有舊 hash 與單欄範圍深連結，需一併對齊。

**Blocked by:** 無（與 17 號票並行，寫入範圍不重疊）

**Status:** done（合併回 `develop`）

## 決策

- **以契約與 Gateway 為準修 UI**：Gateway 的 Rudy 契約（選項欄位、`input_kind`、Project 範圍查找與證據檢查）是單軌定案，管理台配合修正。只有在 Gateway 本身與契約不一致時才改 Gateway，先在 `pm-report.md` 註明再改。
- **模型一律以 `(provider_id, model_id)` 配對**：隔離試跑的模型選取、提交與必要案例方案儲存都帶兩個欄位，不以單一 `id` 或只有 `model_id` 識別模型。
- **撤權清除**：任何已開啟的 Rudy 對話框（模型排錯、私人歷程、草稿問答、隔離試跑）在其範圍失去授權時關閉，底層頁面顯示無法存取。依產品規則，不保留先前可見的資料。
- **私人對話範圍**：從 Project 情境開啟的對話，建立、讀取、追問、交接都帶同一個 `workspace_id`＋`project_id`；只有 Workspace 情境的對話維持 Workspace 範圍。
- **不放寬斷言**：不刪除斷言、不加長逾時、不加 `t.Skip`。腳本只對齊新的路由與深連結，原本要驗的行為保留。
- **不做相容處理**：開發階段，不保留舊欄位或舊 hash 的相容路徑。

## 驗收條件

- [x] 回歸一：撤權後已開啟的 Rudy 對話框關閉，底層頁面顯示無法存取；管理台單元測試涵蓋。
- [x] 回歸二：Project 情境的私人對話建立、讀取、追問、交接都帶 Project 範圍；管理台單元測試與 Gateway PostgreSQL 測例（如需）涵蓋。
- [x] 回歸三：隔離試跑以 `(provider_id, model_id)` 選模型，提交帶 `input_kind: "synthetic"`，預檢與必要案例方案儲存成功；管理台單元測試涵蓋。
- [x] 6 項 Rudy 瀏覽器案例在設定瀏覽器環境變數後通過，各連跑兩次都通過。
- [x] `npm --prefix ui run build`、管理台單元測試、`npm --prefix ui run test:e2e` 通過。
- [x] 未設定瀏覽器環境變數時，`go test -count=1 -p 1 ./...` 照常通過（OpenCode 以 `-race` 驗證，`integration/run.sh all` 通過）。
- [x] `go build ./...`、`go vet ./...` 通過。
- [x] 契約若有修正，`contracts/` 與 `TestOpenAPIV1MatchesRoutes` 同步（本票無契約變更）。

## 寫入範圍

- `ui/admin/src` 的 Rudy 相關元件與 API 模組（`rudy-*.tsx`、`rudy-*-api.ts`）、必要時 `main.tsx`、`workbench-console.tsx`，以及對應單元測試。
- `internal/gateway` 的 `rudy_*_test.go` 瀏覽器測試函式與其 Playwright 腳本；Gateway 正式程式只在與契約不一致時修改。
- 不改 17 號票範圍內的測試檔（`enterprise_oidc_test.go`、`workflows_postgres_test.go`、`integration/`）。
- 交接文件由 PM 更新。
