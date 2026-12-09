# 13: 管理台收斂

**對應需求：** ST-11

**What to build:** 管理台只呼叫單軌 API。Workspace 於右上切換；Project 頁面涵蓋 Key 與治理、Agent 與發布、成本、任務。刪除只服務舊範圍的頁面與 API 封裝。

**Blocked by:** 開工需 [01](01-contract-freeze.md)（以 fixture 開發）；收尾需 05–12 合併

**Status:** done（92925cc）

- [x] `ui/admin/src/api.ts`、`scoped-client.ts`、`workbench-access.ts`、`workbench-console.tsx` 等改用新路徑；刪除 `projectPath` 舊封裝與舊角色判斷（`project_admin` 等）。
- [x] Key、申請單、複核、交接、外洩、流量、成本警示、事件訂閱、治理設定頁改用 `.../workspaces/{ws}/projects/{p}/...`。
- [x] 刪除 Agent 資源政策轉移頁（`agent-resource-upgrade.tsx` 若只服務轉移）與 legacy 模式顯示。
- [x] 公司 Agent 固定 Provider／Model。試跑使用 Project 發布版本與目標，任務比對顯示 Provider／Model 與 v2 清冊載入紀錄。
- [x] 資源預覽讀取 `policy_resolution`。覆寫與緊急停用使用完整 Workspace／Project，事件訂閱儲存並顯示 `workspace_id`。
- [x] 更新 `ui/scripts/smoke.py` 及瀏覽器腳本的單軌路徑。隔離 Gateway 的 Chrome smoke、390px 與鍵盤檢查通過。
- [x] 合併包含 Ticket 14 的基準後，`go build ./...`、`go vet ./...`、`npm --prefix ui run build -w @agent-gateway/admin` 與 `npm --prefix ui run test -w @agent-gateway/admin` 通過。
