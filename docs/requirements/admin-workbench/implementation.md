# 管理工作台實作與交付計畫

定案於 2026-12-01。本文件供 PM 分派工作、開發者交付變更、QA 核對證據。階段完成以交付證據判定。 [功能規格](spec.md)

## 交付順序與責任

第一個可操作版本走完「選取 Agent → 檢視設定與版本 → 預檢 → 核准 → 發布 → Workspace 分配」。全程沿用 B 的桌機導覽、字體與色彩；A 提供公司統計的閱讀順序，C 提供發布的差異比對與核准次序。新增統計與生命週期功能接在此流程之後，可獨立交付。

| 任務／主責 | 可開始條件 | 檔案與交付 | 完成證據 |
|---|---|---|---|
| W1 · 設計系統與導覽／前端整合 | 設計定案 | 負責 ui/admin/src/styles.css、routes.ts、main.tsx、enterprise/console.tsx。實作共用外框、角色入口、選取狀態、桌機雙欄與手機詳情頁。共用套件異動須同步檢查 Starter。 | 四角色與 legacy 憑證入口矩陣；1440px、1280px 和 390px 導覽截圖；未授權深連結與重新整理結果。 |
| W2 · Agent 工作台／治理前端 | W1 確認選取 Agent 與範圍在 URL 的表示方式 | 接手公司目錄、company-agents.tsx 與 assignment-form.tsx。沿用既有欄位驗證，顯示設定來源、選取 Agent 與 Workspace 的上下文；草稿入口交給 W3。 | 同一 Agent 在兩個 Workspace 有不同覆寫的 fixture；切換、返回、重新載入結果；長名稱與唯讀狀態。 |
| W3 · 發布審閱／發布前端 | W1 路由契約；可與 W2 並行 | 負責 enterprise/releases.tsx 的發布工作區與 release-api.ts。以後端預檢、基準版本、核准條件及結果驅動 C；公司版本與分配各自發布。若 W2 需調整同檔目錄，由 W3 整合其新目錄入口。 | 雙人核准、修改草稿後核准失效、基準版本衝突、異步失敗後重讀、分配獨立生效的操作紀錄。 |
| W4 · 公司統計契約／Gateway 與資料工程 | 指標定義與可見範圍確認，可與 W1–W3 並行 | `GET /v1/admin/statistics`、任務與成本下鑽、HTTP／OpenAPI 契約及共用回應 fixture。 | 用有重試、取消、缺歷史、跨 Workspace 與雙幣別的資料核對預期值，並檢查角色隔離與代表性資料量的查詢計畫。 |
| W5 · 公司統計頁／分析前端 | W1 外框與 W4 fixture 可用即起工，真實資料接線依賴 W4 | 建立統計頁，與 enterprise/costs.tsx 共用期間、幣別與成本口徑。圖表下鑽傳遞上下文；獨立顯示延遲、無資料、無權限與錯誤。 | fixture 與真實 Gateway 使用相同契約通過驗收；金額和圖表總計可追溯；下鑽返回後期間與篩選一致。 |
| W6 · Agent 治理擴充／產品與治理工程 | W2 就位；各能力先有獨立資料契約 | 責任人與用途、停用影響清單、版本試跑分批開單。設計方提供含範例值的展示；後端方分別定義權限、版本化、保存與稽核，再由治理前端接線。 | 每一能力獨立標示「展示／已接線」。測試未支援、已支援、越權三種狀態；試跑與正式執行資料可區分。 |
| W7 · 整合與驗收／QA、發布負責人 | 每批接線後執行，先跑 W1–W3，再跑 W4–W6 各批 | 維護 ui/scripts/ 互動案例與跨角色驗收紀錄；發布負責人保留通過測試的前一版產物。 | 版本、環境、資料集、指令結果、截圖與殘留問題可重現。以該批次的測試清單決定試行或退回。 |

W1 是導覽與共用樣式的單一整合窗口。W4 管理新增統計資料型別；W5 以該型別接收 fixture 或真實回應。開發單需註明依賴任務、修改路徑、測試帳號角色及預期結果。發現共用檔案衝突時由其主責整合。角色與交易規則依 Gateway 契約執行，正式環境連線能力須經授權才能顯示內容。

## W4　資料來源與查詢效能

| 項目 | 實作與檢查 |
|---|---|
| 任務與首次等待 | 以日期及有效 grant 先限縮 `gateway_tasks`，使用 `(task_id, lease_version)` 唯一索引對應第一個 attempt。遷移 `011` 前的 `claimed_at` 可能為空。任務保留政策會保存任務、首次領取時間與帳務中繼資料。 |
| 成本與預算 | 沿用成本明細的列集合及金額聚合。使用 `charged_at`、`reserved_at` 或歷史參考時間，獨立於任務建立期間。查詢一次涵蓋兩期成本，依同一分界分組。Project 當期預算使用原預算查詢。 |
| 查詢邊界 | 以唯讀的 `REPEATABLE READ` 快照完成統計。憑證驗證後釋放排程交易鎖，長查詢不占用該鎖。請求逾時 5 秒，每期上限 90 日，Agent 每頁最多 200 列。完整任務總計、日趨勢及成本彙總獨立於排行分頁。 |
| 查詢計畫 | `TestPostgresAdminStatisticsPlan` 在兩個 Project、各兩個 Workspace 產生 24,000 筆跨期任務，以 `EXPLAIN (ANALYZE, BUFFERS)` 檢查全域 7 日及單一 Workspace 90 日的任務與成本查詢。試行時核對日期篩選、授權後筆數、暫存區磁碟使用與資料庫讀取量。 |

任務區間可使用既有建立時間與 Project／建立時間索引。首次等待精確排序與 Workspace 去重需要處理期間內的全數樣本，排行分頁只限制回傳筆數。帳務的歷史備援時間跨任務與 attempt 欄位，會增加長歷史部署的掃描量。試行以 7 日與 90 日分別評估。若限域主要成本是掃描同 Project 的其他 Workspace，評估 `(project_id, workspace_id, created_at)` 索引。若全域帳務主要成本是掃描受管模型帳本，再量測 `reserved_at` 索引的效益與寫入成本。

W5 使用與正式 API 同形的回應 fixture。對照下鑽時以回應的 `from`、`before` 及選定分組組裝請求，分頁沿用原篩選。規格列出零成功分母、歷史缺樣本與異幣別的顯示方式。 [回應 fixture](../../../contracts/fixtures/admin-workbench/statistics.json) · [HTTP v1 下鑽參數](../../../contracts/http-v1.md#公司營運統計)

## 驗收環境與指令

以下由 repo 根目錄執行。Node.js 至少 22.12，Python 瀏覽器環境與安裝方式見[前端說明](../../../ui/README.md)。GATEWAY_TEST_DATABASE_URL 與 GATEWAY_DATABASE_URL 分別提供 Go 整合測試與 EA8 專用的本機 PostgreSQL 測試連線。

| 驗證用途 | 執行方式 |
|---|---|
| 套件、型別及兩個前端的正式建置 | 首次執行 `npm --prefix ui ci`，再執行 `npm --prefix ui run build`。 |
| fixture 流程 | 首次執行 `npm --prefix ui run e2e:install`。執行 `VITE_ENTERPRISE_FIXTURES=1 npm --prefix ui run dev:admin`，另開終端執行 `PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" ui/.venv/bin/python ui/scripts/enterprise_fixture.py --url http://127.0.0.1:5174/`。把新增流程納入同一套瀏覽器驗證。 |
| 資料契約、治理及統計真實資料 | 設定測試資料庫後執行 `go test ./contracts ./internal/gateway -count=1`。檢查 PostgreSQL 案例實際執行；無測試資料庫的結果僅計為單元測試。 |
| W4 聚焦驗證 | 設定 `GATEWAY_TEST_DATABASE_URL` 後執行 `go test ./contracts ./internal/gateway -run '^(TestOpenAPIV1MatchesRoutes|TestAdminTaskQuery|TestAdminStatistics(Query|Fixture)|TestPostgresAdminStatistics(Plan)?)$' -count=1 -v`。查看 `TestPostgresAdminStatisticsPlan` 的查詢計畫。 |
| LDAP 與部署路徑驗收 | 建置前端後執行 `go build -o /tmp/corgi-workbench-gateway ./cmd/gateway`。設定 EA8 資料庫後執行 `PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" ui/.venv/bin/python ui/scripts/enterprise_ea8.py --gateway-bin /tmp/corgi-workbench-gateway --auditor`。 |
| 舊版登入與 Agent 管理 | 啟動專用測試 Gateway 後，沿用[同源管理台 smoke 說明](../../../ui/README.md)執行 smoke.py、company_agents.py。保留既有管理憑證、深連結及掛載子路徑的案例。 |

每批視覺驗收留存桌面與手機的相同示例資料。至少驗證鍵盤選取與返回、載入中切換範圍、未授權回應清除舊資料、長字串、空資料與網路中斷。公司統計另以相同期間與同一幣別對帳；發布另驗證重送與競爭修改。手機優先驗證能查清楚目標範圍、差異及結果。正式環境缺乏新契約時使用明確的不可用狀態，合成數字與模擬發布限定在開發預覽。

## 整合驗收紀錄

| 範圍 | 驗收結果 |
|---|---|
| 桌機與窄版 | Chrome 1440、1280、390 px 通過。各尺寸均驗證公司概況期間與授權範圍下鑽、返回時的鍵盤焦點、目錄搜尋、Agent 設定與版本深連結，並輸出概況及工作台截圖。啟動上述 fixture 後，執行 `ui/.venv/bin/python ui/scripts/workbench_acceptance.py --url http://127.0.0.1:5174/` 可重現。 |
| 統計 | PostgreSQL 17 完成跨範圍統計、前期比較、帳務與 24,000 筆資料的查詢計畫測試。實際部署的查詢延遲仍需試行量測。 |
| 企業治理 | EA8 在 /corgi/ 子路徑透過 LDAP、Gateway 與 PostgreSQL 驗證公司統計讀取、平台發布與分配、Project 限域、值班撤權及稽核查詢。 |
| 相容性 | Admin 與 Starter 正式建置通過。獨立資料庫的既有憑證登入與公司 Agent 管理 smoke 通過。 |
| 生命週期 | 責任人與用途通過下方驗收。停用影響讀取發布預檢。版本試跑的案例、隔離執行、比較與獨立帳務見[試跑驗收](evaluation-evidence.md)。 |

### WB-05 責任人與用途驗收

2026-12-01 在隔離 PostgreSQL 17.11、Gateway 與測試 OIDC 身分來源驗證。瀏覽器使用正式管理台建置與 `/corgi/` 路徑，畫面資料來自測試帳戶及資料庫。

| 驗證 | 結果 |
|---|---|
| 草稿與生效版本 | 建立草稿時繼承生效值，舊請求更新時保留草稿值，`null` 只清除指定欄位。舊草稿版本回 409。Gateway 重開後讀得相同生效值，相容目錄 PATCH 保留兩欄。歷史版本 2 回復成新版本 5，稽核保存回復來源。 |
| 欄位與範圍授權 | 無編輯權的具名平台管理者回 403，限 Project 的平台 grant 查公司目標回 404。讀權決定公司單筆、草稿、預檢、歷史、稽核與匯出的欄位投影。核對稽核含操作者、時間、原因、實際使用的授權範圍、基準與發布版本，以及原值與新值。 |
| 瀏覽器 | 具名平台管理者在 1280 px 建立草稿，預檢顯示兩欄差異並發布版本 2。另一管理者從發布工作區回到 Agent 詳情即讀到新版。原發布者登出後以 390 px 重登，畫面與 Gateway 都讀回同一組值。唯讀身分看得到欄位且無編輯控制，撤回讀權清除畫面與回應，撤回編輯權後寫入回 403。稽核頁顯示發布版本 2、基準 1 及兩欄前後值。 |

契約與 Gateway 六項聚焦測試均通過。使用專用 `GATEWAY_TEST_DATABASE_URL` 可重現。

```sh
go test ./contracts ./internal/gateway -count=1 -v -run '^(TestOpenAPIV1MatchesRoutes|TestDecodeAgentLifecycle|TestPostgresAgentLifecycle|TestPostgresEA2ReleaseLifecycle|TestPostgresEA2WorkspaceReleaseAuthorization|TestPostgresEA3PublishedReleaseProjection)$'
```

Admin 正式建置通過。依上方說明建置 Gateway 並設定專用 `GATEWAY_DATABASE_URL` 後，執行下列測試可重現瀏覽器驗收及三張畫面 `lifecycle-draft.png`、`lifecycle-published-mobile.png`、`lifecycle-audit.png`。

```sh
ui/.venv/bin/python ui/scripts/enterprise_ea8.py --gateway-bin /tmp/corgi-workbench-gateway \
  --lifecycle --evidence-dir ui/.venv/wb-owner-evidence
```

正式啟用欄位寫入前，處理公司草稿、預檢與版本讀取的所有 Gateway 實例須具欄位投影能力。舊 Gateway 會依原有完整設定權限回傳其讀到的設定 JSON。

## 試行與回復

1. **合成資料預覽**：PM 以一筆 Agent 變更走完發布與分配；QA 核對角色、數據標示與差異閱讀順序。
2. **真實契約試行**：先部署向下相容的 Gateway 讀取能力，再在隔離試行環境更新管理台靜態資產。記錄查詢延遲、授權錯誤、發布失敗與既有成本報表差額。
3. **擴大使用**：試行紀錄經產品、QA 與 Gateway 負責人核對後，依環境分批更新管理台。只開放已完成契約與權限驗收的能力。
4. **回復**：遇到越權顯示、錯誤核准或錯誤的成本合計時，停用受影響入口，回復同一部署路徑的前一版管理台產物，重跑登入及深連結。保留已發布版本與稽核資料；有需撤回的設定，循既有治理流程建立回復版本。
