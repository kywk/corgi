# 單軌重建交接

## 現況（2026-12-10）

- 單軌重建已完成並合併回 `develop`，整合分支與 ticket 分支都已刪除，沒有 push。
- 平台只剩 Workspace ⊃ Project 一種範圍模型。legacy 模式、舊版基線、升級重播、退回演練與轉移工具都已刪除。
- Schema 由 Flyway 管理，目前為 `V1__baseline.sql`、`V2__worker_pool_provider.sql` 與 `V3__platform_acceptance_cases.sql`。已合併的版本檔凍結，新的 schema 變更使用下一號版本檔（見 `AGENTS.md`）。
- 已完成的 ticket：單軌 01–18、03b、06b、10b、10c；對外常駐連線 01–03。狀態以各 ticket 檔案為準。
- 測試環境已依 `develop` 重建並常駐試行一個外部 Manager：Provider 在線、四個 Agent 發布、OIDC 具名覆核、消費端送件到回寫皆通過。上線時踩到的設定缺漏整理在[部署指南的外部 Manager 上線檢查](../guides/outbound-sessions-deploy.md#外部-manager-上線檢查)；環境實際資料只存於 Git 忽略的 `local/`。
- 消費端串接說明見[消費端串接指南](../guides/consumer-integration.md)。

## 驗證結果

| 項目 | 結果 |
| --- | --- |
| 空資料庫 `scripts/flyway.sh migrate`／`validate` | 通過，只套用 V1 |
| `go test -race -count=1 -p 1 ./...` | 13 套件全部通過 |
| `TestOpenAPIV1MatchesRoutes` 嚴格比對 | 通過 |
| 管理台 build、30 項單元測試 | 通過 |
| `integration/run.sh all` | 端到端與消費端治理案例通過，瀏覽器子案例略過 |
| 殘留檢查 | 只剩允許命中 |

ST-A8 已於 2026-12-10 以 Playwright 1.65.2／Chromium 驗收通過。

失敗數變化：W1 174 → W3 114 → W4 3 → W5–W7 0。ST-A1～ST-A10 的逐項結果見[驗收紀錄](../requirements/single-track/acceptance.md)。

## 尚待環境驗證

- **瀏覽器子案例**：已解決。[17 號票](../requirements/single-track/tickets/17-browser-subcases.md)改寫 7 項過時腳本，[18 號票](../requirements/single-track/tickets/18-rudy-console-regressions.md)修正 3 個 Rudy 管理台回歸並對齊 6 項案例。2026-12-10 於 `develop` 設定全部瀏覽器變數後，`internal/gateway` 239 項、`integration` 24 項通過，僅 `TestA2`、`TestA4` 因需 `integration/run.sh` 建置子程序 fixture 而略過。
- Compose 啟動獨立服務的全流程、網路故障注入、長時間負載。
- 事件接收服務、正式環境節點的部署流程。企業身分登入（OIDC 具名覆核）、真實模型與外部 Manager 已於測試環境通過；連續 72 小時運作仍在觀察。

## 已知限制與後續票

| 項目 | 說明 |
| --- | --- |
| 外部同名模型席位 | **已解決**：群組宣告 `model` 時必帶 `provider_id`，領件依 `(provider_id, model)` 配對，attempt 記錄 `worker_provider_id`（schema `V2__worker_pool_provider.sql`）。見[票](../requirements/outbound-sessions/tickets/01-worker-pool-provider-id.md)。 |
| 直連未送出自動回報 | **已解決**。內建直連 runtime 確認本次推論的路由全數結算為 `not_sent`，且至少一條記錄 `provider_connect_failed` 時，會在 `finish` 自動回報。Group 在 Gateway 核對證據後可換 Agent。 [02 號票](../requirements/outbound-sessions/tickets/02-direct-not-sent-outcome.md) |
| 外部 Manager 的 Provider 在線 | **已解決**：`external` 路由需要在線的 `mcp_manager` Provider，原本沒有程式維持 outbound Provider session。`worker-mcp serve` 的外部 Manager 設定 `model_provider` 後，以獨立 Provider 憑證維持 session，清冊與容量由綁定群組推導，收到 offer 一律回 `not_sent`。 [03 號票](../requirements/outbound-sessions/tickets/03-manager-provider-session.md) |
| `TestManagerPools` 失敗 | **已解決**：並非偶發，而是 Go 版本差異。`runtime.Assignment` 自訂 `UnmarshalJSON`，嵌入它的結構在 Go 1.27 下外層欄位不會被填入；測試改為分開解析領件位置欄位。之後 `go.mod` 以 `toolchain go1.27.5` 固定版本，`GOTOOLCHAIN=auto` 時各環境都會切到同一版本。 |
| GA12、GA13 測試時間 | 以 SQL 調整 API 核發 Key 的建立時間；Gateway 不提供跨元件時間注入入口。 |

## 派工慣例（本輪實測）

- **工具分派**：開發用 Codex `gpt-6.2-sol`（本輪 xhigh），測試用 OpenCode `opencode-go/muse-spark-1.3-contributor#xhigh`，備援用 Claude Sonnet 5.5、`agy -p` Gemini 4 Hydrogen。啟動指令見[開工說明](../requirements/single-track/kickoff.md)。開工前先確認使用者指定的工具與額度。
- **開發與測試分開**：開發 worker 只做必要驗證；完整驗收交給測試 worker，失敗時只記錄不修正，再由 PM 判定退回對象。
- **純測試不必派 agent**：每波結束由 PM 直接跑 `go test -count=1 -p 1 ./...`。
- **合併後通知**：ticket 合併後，通知仍在進行的 worker 執行 `git merge feature/single-track`。並行時指定一人負責共用測試 fixture。
- **`pm-report.md`**：根目錄有一個已追蹤的同名檔。worker 整份覆寫、不提交，PM 讀完後還原。
- **等待 worker**：`hc wait` 一次只能等一個終端，而且可能在 worker 仍在工作時返回；改用輪詢 `hc get` 的狀態。
- **互動式工具**：資料夾信任確認不代為按下。Claude worker 不加 `--add-dir`，並以 Edit／Write 修改檔案（macOS 的 `sed -i` 會失敗）。

## 環境

- 隔離測試資料庫在 OrbStack 容器 `corgi-st-testdb`（`127.0.0.1:55432`，資料庫 `corgi_test`，具 CREATEDB 權限）。測試範本資料庫 `corgi_tpl_<hash>` 會留在容器裡，可手動刪除。
- `local/` 的本地環境資料庫需要清空再以 Flyway 重建；實機操作前依 `local/AGENTS.md` 確認。
- 不暫停 Dropbox 同步。
