# 單軌重建交接

## 現況（2026-12-09）

- 整合分支 `feature/single-track`，以 `develop` 的 `97832e1` 為基準，領先約 95 個提交，尚未合併回 `develop`，也沒有 push。主工作樹以外沒有其他 worktree，也沒有其他 ticket 分支。
- 已合併：01–12、10b、13 第一階段，以及修正票 W3-fix（共用測試 fixture 收斂）。
- Schema 只剩 `db/migrations/V1__baseline.sql`，由 Flyway 管理，映像為 `flyway/flyway:13.13.0`。Gateway 不再自行遷移，只在啟動時檢查版本。
- 依使用者指示，**暫停派工**：各 sub-agent 額度不足，進行中的工作已全部收尾，沒有在執行的 worker。

## 驗證結果

在 `164ada4` 以 `go test -count=1 -p 1 ./...` 全 repo 跑完，使用隔離 PostgreSQL。

| 套件 | 結果 |
| --- | --- |
| `contracts`、`integration`、`runtime`、`cmd/gateway`、`cmd/node`、`examples/*`（4 個）、`osctl`、`a2aparams` | 通過 |
| `internal/gateway` | 2 項失敗：`TestPostgresEA6NodeDirectFallback`、`TestPostgresManagedMCPTool` |
| `cmd/worker-mcp` | 1 項失敗：`TestLiveGatewayNodeSessions` |

- 失敗數變化：W1 174 → W3 114 → W4 3。
- 這 3 項都是節點 session 的產品回歸，已開 ticket 10c。
- 略過的測試是瀏覽器與部署環境案例，屬於尚待環境驗證。
- `TestOpenAPIV1MatchesRoutes` 依計畫暫時跳過，由 16 恢復嚴格比對。

## 進度

| Ticket | 狀態 |
| --- | --- |
| 01–09、10b、11、12 | done |
| 10 | done（剩餘的回歸歸 10c） |
| 13 | done（第二階段 `92925cc`） |
| 03b 共用範圍過濾統一套用 Project 層撤銷 | done（`2a2b7ca`） |
| 10c 節點 session 回歸 | done（`c5da566`） |
| 14 examples | done（`63f2e16`） |
| 15 integration | done（`22cac91`） |
| 06b 消費端調度支援全部模型路由 | done（`caf1e98`） |
| 16 文件與完整驗收 | in-progress（`feature/single-track-t16`） |

## 下一步（恢復派工後）

1. ~~先派 03b 與 10c~~：已於 W5 合併（`c5da566`、`2a2b7ca`），全 repo 測試 0 失敗。
2. 同時派 13 第二階段、14、15。這三張與上面兩張的寫入範圍不重疊，可以並行。
3. 01–15、03b、10c 全部完成後派 16：
   - 文件清理、契約對齊清單、恢復 OpenAPI 嚴格比對、殘留檢查。
   - 完整驗收，合併回 `develop`，清理分支。
   - 合併回 `develop` 後，`V1__baseline.sql` 就凍結。

各 ticket 的跨票後續項目已逐條記在[驗收紀錄](../requirements/single-track/acceptance.md)的裁決表，「落實 ticket」欄標明負責的 ticket。給 16 的契約對齊項目最多，16 開工前先篩出標記 16 的列。

## 派工慣例（本輪實測）

- **工具分派**：
  - 開發：Codex `gpt-6.2-sol` max。
  - 測試：OpenCode `opencode-go/muse-spark-1.3-contributor#xhigh`。
  - 備援：`agy -p` Gemini 4 Hydrogen、Claude Sonnet 5.5。
  - 啟動指令見[開工說明](../requirements/single-track/kickoff.md)。
  - 本輪 Claude、Gemini、OpenCode Go 先後碰到額度上限；恢復前先確認使用者指定的工具。
- **純測試不必派 agent**：用 `hc run --bg` 直接跑 `go test`，再由 PM 整理失敗清單。這樣可以省下 agent 額度。
- **合併順序與共用介面**：worker 互相改到對方檔案時，以後合併者解衝突為原則。ticket 合併後，PM 要通知仍在進行的 worker 執行 `git merge feature/single-track`。
- **共用測試 fixture**：多張 ticket 並行時，共用的測試輔助函式容易沒人負責，導致合併後大量失敗。下一輪有並行 ticket 時，指定一人負責共用 fixture。
- **互動式工具**：互動式 `agy`、`claude` 進入新資料夾時會跳出信任確認，PM 不代為按下；改用 `agy -p`，或 Claude 不加 `--add-dir`。

## 環境

- 隔離測試資料庫在 OrbStack 容器 `corgi-st-testdb`（`127.0.0.1:55432`，資料庫 `corgi_test`，具 CREATEDB 權限）。連線字串見[開工說明](../requirements/single-track/kickoff.md)的任務範本。
- 測試範本資料庫 `corgi_tpl_<hash>` 會留在容器裡；遷移檔內容變更後會產生新的範本，舊範本可以手動刪除。
- 不暫停 Dropbox 同步。

## 風險

- **A4 驗收 fixture**：10c 回報 A4 建立 Agent 時仍用舊欄位與路徑，由 15 在 integration 範圍內修正並執行。
- **管理台**：13 第二階段未完成，管理台尚未對接真實 API。`ui/scripts` 等瀏覽器腳本仍有舊路徑。
- **本地環境**：`local/` 的本地環境資料庫需要清空，再以 Flyway 重建；實機操作前依 `local/AGENTS.md` 確認。
