# 消費端治理驗收紀錄

本文件記錄決策與各批驗收結果。案例對應[規格](spec.md)的需求編號；執行環境見[實作計畫](implementation.md#驗收環境)。不得把 token、Authorization 標頭、webhook secret、使用者任務輸入或實際環境資料寫入紀錄。

## 決策紀錄

EG18 依[消費端授權](../../../contracts/agent-consumers.md)更新 GA1、GA2 的身分與去重案例。GA4、GA6、GA14 依現行核發及成本規則驗收。下方批次結果保留當時測試脈絡，現行版本需另依[整合入口](../../../integration/README.md)重驗。

| 日期 | 決策 | 受影響任務 |
| --- | --- | --- |
| 2026-12-08 | Ticket 16 可在 Project 限制新增 `limits.rate_limit_rps`，由既有 Project 政策更新路由讀寫。預設與明示 `0` 都代表不限，舊請求省略欄位沿用已儲存的上限。 | 16 |
| 2026-12-09 | 暫停 Key 數指標採 `gateway_keys_suspended{project,reason}`，保留原 `reason` 並附加 `project`。429 指標維持 `gateway_rate_limited_total{project}`，兩者皆省略 Key 與譜系識別標籤。 | 16 |
| 2026-12-08 | `key.leak.report` 比照 `audit.export`，可由 audit 角色指派的 `permissions` 個別授予；superadmin 預設擁有（依凍結契約既有文字實作）。 | 10 |

## 驗收案例

| 案例 | 規格 | 正例 | 反例 |
| --- | --- | --- | --- |
| GA1 譜系可見範圍 | CG-01 | 輪替後授權內可讀原任務、成果及租約。 | 不同譜系、委派主體或任務別名不可互讀。 |
| GA2 冪等範圍 | CG-01 | 同一主體、消費端及別名以原訊息跨 A2A 綁定重送，取得原任務。 | 改內容拒絕，不同主體不得命中原任務。 |
| GA3 輪替重疊期 | CG-03 | 重疊期內新舊 Key 都可送件；到期後舊 Key 撤銷且有稽核。 | `overlap_days` 超過上限回 400；對已有後繼者的 Key 再輪替回 409。 |
| GA4 期限 | CG-04 | 核發時有期限及到期提醒。 | 超出期限上限拒絕。 |
| GA5 過期與撤銷 | CG-05 | 過期後執行中任務成功提交。 | 撤銷後執行中任務取消，原因 `policy_revoked`；過期 Key 送新任務回 401。 |
| GA6 中繼資料與治理設定 | CG-06、CG-23 | 核發必填資料完整，治理設定變更有稽核。 | 缺少必填資料拒絕。 |
| GA7 暫停與 Project 狀態 | CG-07、CG-08 | 暫停後執行中任務完成；恢復後可送件；Project 暫停時可讀既有任務。 | 暫停 Key 回 401 `credential_suspended`；暫停 Project 送件回 403 `project_suspended`；封存後恢復 Project 回 409。 |
| GA8 分級核發與審核 | CG-09、CG-10 | `non_prod` 直接核發；`prod` 申請、他人核准、申請人領取一次 token；同範圍輪替免審。 | `prod` 直接核發 403；自己核准 403；非申請人領取 404；重複領取 409；7 天後申請單 `expired`。 |
| GA9 外洩與格式 | CG-14、CG-15 | 通報命中後 Key 撤銷、任務取消、`key.leaked` 送達；新 token 檢查碼可離線驗證。 | 不符 token 回 `matched:false`；無權限回 403；稽核與日誌查不到原始 token。 |
| GA10 事件出口 | CG-19 | 收端驗章成功；停機 10 分鐘後恢復收到積壓；secret 輪替期間新舊 secret 皆可驗。 | 交易回滾無事件；兩實例同時投遞無重複事件 ID；竄改 body 驗章失敗。 |
| GA11 離職交接 | CG-11 | 離職後 Key 待交接；接手後負責人更新並有稽核。 | 14 天未接手暫停；再 30 天撤銷；未接手前恢復回 409。 |
| GA12 定期複核 | CG-12 | 到期前收到 `review.due`；確認 `keep` 後重新計算下次到期；匯出含複核紀錄。 | 逾期寬限後暫停；`revoke` 撤銷整個譜系；跨範圍確認回 404。 |
| GA13 閒置 | CG-13 | 達通知門檻收到 `key.idle` 一次；再次使用後重置。 | 達暫停門檻自動暫停；dry-run 不寫入任何狀態。 |
| GA14 成本歸屬 | CG-16 | 同一譜系輪替前後的 Key 費用可對帳。 | OAuth 不歸入 Key 譜系。 |
| GA15 軟性警示與預算事件 | CG-17、CG-20 | 超過門檻發一次事件、請求成功；Project 預算警示與用盡各發一次。 | 同週期不重複發送。 |
| GA16 流量 | CG-18 | 超過每秒請求數回 429 與 `Retry-After`；並行額滿排隊原因 `key_concurrency_exhausted`。 | Key 上限高於 Project 上限回 400；未設定的 Key 不受影響。 |
| GA17 觀測 | CG-22 | 新指標輸出正確。 | 指標輸出沒有 `key_id`、`lineage_id` 標籤。 |
| GA18 管理台 | CG-21 | 鍵盤與 390px 完成核發、申請、核准、領取、暫停、恢復、接手、確認複核、訂閱設定。 | token 與 secret 離開頁面後無法再查看。 |

### Ticket 16 雙實例負載（2026-12-09）

隔離 PostgreSQL 由兩個 Gateway 共用。Key 上限為每秒 1 次，`GATEWAY_INSTANCE_COUNT=2`，各實例的初始容量為 1，補充速度為每秒 0.5 次。兩個實例各收到 24 筆並行的 Agent 清單請求。

| 實例 | HTTP 200 | HTTP 429 | Retry-After |
| --- | ---: | ---: | --- |
| Gateway 1 | 1 | 23 | 2 秒 |
| Gateway 2 | 1 | 23 | 2 秒 |

合入整合基準 `07eb70d` 後，48 筆請求在 151 毫秒內完成。46 筆 429 均回傳 `rate_limited`，各實例的 `gateway_rate_limited_total{project}` 為 23。從另一實例暫停 Key 後，兩端都依 `project`、`reason` 回報共用資料庫中的 1 支暫停 Key。

```sh
go test -race -count=1 -v ./integration -run '^TestGA16KeyRateLimitsTwoInstances$'
```

## Ticket 17 整合驗收

從儲存庫根目錄執行。先將 `GATEWAY_TEST_DATABASE_URL` 指向一次性的隔離 PostgreSQL。下表 `cg` 為 race 模式的重跑指令。Compose 的 PostgreSQL 與測試 schema 各次重新建立。

```sh
cg() { go test -race -count=1 -p 1 "$@"; }
```

瀏覽器案例先安裝、建置管理台並載入環境變數。既有 Chromium 也可透過 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指定。

```sh
npm --prefix ui ci
npm --prefix ui run build
npm --prefix ui run e2e:install
export PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers"
export GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python"
for area in COST EVENT EXPIRY KEY_HANDOVER KEY_LIFECYCLE KEY_METADATA KEY_REQUEST KEY_REVIEW KEY_SUSPEND LEAK PROJECT_STATUS RATE_LIMIT ROTATION; do
  export "GATEWAY_TEST_${area}_ADMIN_DIR=$PWD/ui/admin/dist"
done
```

| 案例 | 隔離結果 | 重跑指令 |
| --- | --- | --- |
| GA3 輪替重疊期 | 通過，期限、拒絕條件與手機鍵盤操作 | `cg ./internal/gateway ./integration -run '^Test(PostgresKeyRotation\|GA3KeyRotationBrowser)'` |
| GA5 過期與撤銷 | 通過，舊租約可完工，撤銷走取消及回收 | `cg ./integration -run '^TestGA5ConsumerKey'` |
| GA7 暫停與 Project 狀態 | 通過，暫停、恢復、唯讀與封存拒絕 | `cg ./internal/gateway ./integration -run '^Test(Postgres(KeySuspension\|GA7ProjectStatus\|ProjectStatusMigration054)\|GA7)'` |
| GA8 分級核發與審核 | 通過，雙人審核、一次領取、兩段期限與跨範圍拒絕 | `cg ./internal/gateway ./integration -run '^Test(PostgresKeyRequest\|GA8KeyRequest)'` |
| GA9 外洩與格式 | 通過，通報、撤銷、事件與離線檢查碼 | `cg ./internal/gateway ./contracts ./integration -run '^Test(PostgresGA9\|PostgresProjectKeyFormat\|ConsumerKeyFormatFixture\|GA9)'` · `python3 examples/key-scanner/verify.py --fixture contracts/fixtures/consumer-governance/key-format.json` |
| GA10 事件出口 | 通過，雙實例投遞、驗章、回滾、重送與模擬收端停機 10 分鐘 | `cg ./internal/gateway ./integration -run '^Test(PostgresEvent(Outlet\|Delivery)\|GA10EventOutlet)'` · `./integration/consumer-events.sh` |
| GA11 離職交接 | 通過，撤權、交接、逾期暫停及撤銷 | `cg ./internal/gateway ./integration -run '^Test(PostgresGA11\|GA11ConsumerKeyHandover)'` |
| GA12 定期複核 | 通過，通知、確認、撤銷、跨範圍拒絕與匯出 | `cg ./internal/gateway ./integration -run '^Test(Postgres(GA12KeyReview\|KeyReviewMigration058)\|GA12PeriodicKeyReview)'` |
| GA13 閒置 | 通過，雙實例去重、再次使用重置與唯讀試跑 | `cg ./internal/gateway ./integration -run '^Test(PostgresKeyLifecycleGA13\|GA13KeyLifecycle)'` |
| GA15 軟性警示與預算事件 | 通過，單週期去重、警示及硬限觸發 | `cg ./internal/gateway ./integration -run '^Test(Postgres(KeyCostAlertMigration052\|BudgetAlertModeChange)\|GA15CostAlerts)'` |
| GA16 流量 | 通過，雙實例 429、退避標頭、Key 並行額滿與 Project 上限 | `cg ./internal/gateway ./integration -run '^Test(Postgres(KeyLimitsAndMigration056\|KeyConcurrencyAcrossGatewayInstances)\|GA16KeyRateLimits)'` |
| GA17 觀測 | 通過，指標數值及標籤符合 fixture | `cg ./integration -run '^TestGA16KeyRateLimitsTwoInstances$'` |
| GA18 管理台 | 通過，390px 鍵盤操作核發、審核、領取、暫停、恢復、接手、複核及訂閱 | `cg ./integration -run '^TestGA(6ConsumerKeyAdminBrowser\|7ConsumerKeySuspensionBrowser\|8KeyRequestBrowser\|10EventOutletBrowser\|11ConsumerKeyHandoverBrowser\|12PeriodicKeyReview)$'` |

GA13 原情境把 Key 建立時間回推 121 天，超過票 12 預設的 90 天複核期限與 14 天寬限。延後檢查 outbox 的診斷重播兩次均得到 `key.idle`、`key.expiring`、`key.suspended`（`idle`）各一筆，以及同譜系複核項目的一筆 `review.overdue`。事件來自複核排程，符合逾期規則。測試延長合成情境的複核期限，並限定計數為該 Project 的三種生命週期事件。 [GA13 整合案例](../../../integration/consumer_key_idle_test.go) · [複核規格](spec.md#需求與驗收)

PW09 在兩次正式工作狀態快照之間，可能遇到背景掃描取消已撤銷 Key 的排隊任務。演練案例延長測試實例的掃描間隔，讓兩次快照能獨立檢查演練流程是否改動正式工作。單次低並行全套中，`TestPostgresPW09WorkbenchRehearsal`、`TestPostgresManagedMCPTool`、`TestPostgresEA5GatewayCostLedger` 均通過。 [PW09 測試](../../../internal/gateway/workbench_rehearsal_postgres_test.go)

### 執行紀錄

| 指令 | 結果 |
| --- | --- |
| `go vet ./...` | 通過 |
| `go test -race -count=1 -p 1 -json ./...` | 單次執行，退出 1。沙箱拒絕 Chromium 啟動，影響整合瀏覽器案例與 Gateway 的 OIDC 瀏覽器案例。其餘失敗計數為受影響的父測試及套件。 |
| 逐案重跑瀏覽器案例，另以 `cg ./internal/gateway -run '^TestPostgresEnterpriseOIDCBrowser$'` 重跑 OIDC | 在可啟動 Chromium 的本機終端通過，含 14 個治理瀏覽器情境與 OIDC 的兩種路徑。 |
| `cg ./internal/gateway -run '^TestPostgresEventDeliveryTenMinuteOutage$'` | 通過。時鐘推進 10 分鐘恢復收端，下一次退避到期後送達原事件。 |
| `./integration/consumer-events.sh all` | 通過，11 個隔離跨元件案例，含 GA10 收端實際驗章及 GA13 雙實例排程。Compose 內略過 3 個瀏覽器子案例，三案另在本機通過。 |
| `npm --prefix ui run build` · `npm --prefix ui test -w @agent-gateway/admin` · `npm --prefix ui run test:e2e` | 通過，管理台測試 26 項。Smoke 使用現行核發必填欄位、重疊期對話框及譜系列。 |

## 批次結果

| 批次 | 日期 | 版本 | 通過 | 略過 | 尚待環境驗證 | 備註 |
| --- | --- | --- | --- | --- | --- | --- |
| G0 | 2026-12-09 | `f784508` 整合基準 | HTTP、OpenAPI、事件及 fixture 契約 | — | — | 本機契約測試 |
| G1 | 2026-12-09 | `f784508` 整合基準 | GA1–GA5、PT、PW10 | — | 實際宿主 | 隔離資料驗證輪替與期限 |
| G2 | 2026-12-09 | `f784508` 整合基準 | GA6–GA13、簽章收端 | Compose 的瀏覽器子案例另在本機通過 | 部署環境的暫停清單、排程試跑與 HTTPS 收端 | GA13 額外事件來自複核排程 |
| G3 | 2026-12-09 | `f784508` 整合基準 | GA14–GA18，包含雙實例 429 與正式管理台建置 | Compose 的瀏覽器子案例另在本機通過 | 部署拓撲下的流量與指標 | 隔離工作量與 390px 鍵盤操作 |
| 整合驗收 | 2026-12-09 | `f784508` 整合基準加 Ticket 17 | GA1–GA18、PT、PW10、管理台 build／test／smoke | 全套外的選用環境案例 | 依部署環境執行清單、宿主及 webhook 站點驗收 | 單次 Go 全套的 Chromium 啟動失敗已定向重跑通過 |
