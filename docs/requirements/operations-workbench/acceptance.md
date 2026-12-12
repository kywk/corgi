# 維運工作台分批驗收

以下分列驗收目標和本次實測範圍。前期走查、既有測試與設計稿可協助找出回歸風險，不能替代各批的完成證據。每批由 QA 記錄實際結果，整合者核對需求、權限、資料與瀏覽器證據後放行。

## 測試資料與共同斷言

- 隔離環境建立兩個同名 Workspace。A 內有 P、Q，B 內也有 P，名稱與識別碼的碰撞不得混淆授權。準備空專案、已有成功及失敗任務的專案、同名模型的兩個 Provider、停用模型、斷線 Manager 與待覆核版本。
- 以具名身分分別測試 `superadmin`、`ai manager`、`workspace admin`、`workspace manager`、`business manager`、`audit`。依[動作與範圍契約](../../../contracts/http-v1.md)逐案核對可見入口、可操作控制項及直接 API。未登入回 401、缺動作回 403、具動作但超出範圍回 404。權限撤銷後重送、重新整理與切回舊分頁均不得取得受限資料。
- 每批至少對一個成功情境重跑空白、慢速、局部失敗與重試。切換範圍後故意延遲回傳上一範圍的結果，檢查頁面、快取、搜尋、待辦及 Rudy 都不顯示舊資料。登出後按上一頁也不得還原敏感內容。
- 有寫入時，核對變更預覽、取消、確認、重送、兩分頁版本衝突及結果未知。成功須讀回後端生效值，核對具名稽核與範圍。拒絕、取消或過期不得改動目標。回應遺失先查狀態，再依領域冪等契約恢復，不重複建立、發布或計費。
- 正式管理台建置在 Chromium、WebKit 覆蓋 1366、1100、390、320 CSS px。測試滑鼠、純鍵盤、窄螢幕觸控替代流程、焦點返回、錯誤提示及捲動。一般單選採原生 select，等字級、同列同尺寸的控制項用 `getBoundingClientRect().height` 留存兩引擎實測值並斷言一致。畫布可局部平移，整頁不得橫向溢出。

## 驗收案例與狀態

| 批次／需求 | 案例 | 操作與預期 | 狀態 |
| --- | --- | --- | --- |
| B0／UX-00 | AC00 | 將每個入口對到角色、動作、範圍、handler、資料來源、測試與主責。對同名跨域資料各跑允許及拒絕。列出契約缺口，未接線能力不可顯示可用。 | 通過，見下列基線證據 |
| B1／UX-01 | AC01a | 分別從根入口及 Project 深連結企業登入。首頁依有效權限決定，登入後原授權目標與篩選可復原。模擬登入逾時，能讀懂原因並重試。用搜尋及鍵盤定位功能，確認無權項目不可達。 | 企業登入逾時、重試與鍵盤搜尋通過，待企業 IdP 實測 |
| B1／UX-01 | AC01b | 改治理設定至超過上限，應定位到欄位並禁止送出。修正後核對前後值、還原與離頁提醒。確認後再改任一欄位須重新預覽。 | 欄位阻擋、還原及版本衝突通過 |
| B2／UX-02 | AC02 | 讓一個服務斷線並產生已知失敗任務與待審項目。核對摘要、待辦去重、排序、範圍與明細一致。從待辦處理後重新整理，確認不再待辦。某來源逾時須標示未知或過期，不能顯示零異常。 | 五類來源、範圍、撤權與瀏覽器入口通過 |
| B3／UX-03 | AC03a | 分跑 OpenAI 相容服務與 MCP Manager。驗證連線、取得清冊、選模型、檢查結果並確認啟用。辨識同名模型來源，分清已連線、已授權與實測成功。確認憑證未進入 URL、紀錄或 Rudy。 | 隔離清冊與批次啟停讀回通過，待外部供應商驗證 |
| B3／UX-03 | AC03b | 同步失敗保留最近成功清冊及時間。部分模型停用或授權被撤時重新檢查影響，顯示失敗項及修正入口。重連後不得覆蓋原停用決定。 | 影響預檢、版本、重送與兩種傳輸重連通過 |
| B4／UX-04 | AC04 | 從範本建立 Project，完成一半後離開再續作。讀回已完成項，撤銷其中一項模型授權後阻擋下一步並可改選。完成首次測試後核對執行證據。另以空白專案驗證缺項提示與待覆核狀態，測試成功不會自動發布。 | 文件範本建立、重新載入及進度讀回通過，待五種範本完整走查 |
| B5／UX-05 | AC05a | 從異常任務開 Rudy，詢問原因並跟隨連結到設定頁。核對引用來源、相同範圍對話和未送出文字。跨 Workspace 驗證對話隔離。模型離線仍有固定排錯引導。 | 側欄跨頁與範圍測試通過，待實際模型診斷品質驗證 |
| B5／UX-05 | AC05b | 對支援的設定分別執行取消、確認後重送、預覽後切範圍、撤權及版本過期。僅有效確認產生一次變更。令模型產生任意網址或未核准動作，驗證不送出寫入。需第二人覆核時只進入原有待審程序。 | 工作區、專案側欄通過，預算與客服排序以 API 驗證 |
| B6／UX-06 | AC06 | 滑鼠拖放與鍵盤／按鈕各完成同一組 Agent 模型綁定、資源掛載、Group 排序，讀回設定應一致。Agent 保持單一模型，跨專案成員與被封鎖資源不可加入。以演練核對備援次序、有效版本與覆寫來源。 | 拖曳與鍵盤元件、資源邊界及演練分別通過，待端到端組合走查 |
| B7／UX-07 | AC07 | 由宿主建立固定兩步工作流，追查摘要、待核准與交接草稿。錯誤核准者、過期與舊版不得放行第二步。核准後重送派工不產生第三筆子任務。未有相應契約的節點、分支及任意連線不可發布或執行。 | 固定兩步執行限制及瀏覽器追查通過 |

AC07 僅驗證 B7a 的[固定兩步試點](../../../examples/workflow-pilot/README.md)。B7b 單獨驗收。

| 批次／需求 | 案例 | 操作與預期 | 狀態 |
| --- | --- | --- | --- |
| B7b／UX-07 | AC07b | 以拖曳及鍵盤各建立相同單線圖。斷線、成環、跨專案、輸出型別不符及超額須擋下發布。試跑後覆核發布，宿主以固定版本執行，修改新草稿不得改動在途版本。模擬核准過期、取消、重送與結果未知，核對派工、預留、收據及稽核各一次。 | 單線契約、宿主範例與編輯元件通過，待跨人員全流程走查 |

### T18 分批整合紀錄

正式管理台連接隔離 Gateway 與 Flyway V8 PostgreSQL。下列結果只涵蓋列出的情境，表中其餘操作仍列為人工抽驗。

| 批次 | 自動化證據 |
| --- | --- |
| B1、B2 | OperationsBrowser 在 Chromium、WebKit 驗證登入錯誤、搜尋、治理設定和待辦，涵蓋 1366、1100、390、320 px。治理寫入另驗證舊版本拒絕。OperationsInbox 核對授權投影。 |
| B3、B4 | ProviderModelChangeImpact、ProviderModelChangeBatch、ProjectSetup 核對依賴、預檢、修訂與範圍。SA9 使用模擬上游，WebSocket 與長輪詢均驗證重送取回原收據與重連保留停用。瀏覽器實際切換模型並讀回，從文件範本建立後重新整理。自動化範本仍須人工核對宿主證據。 |
| B5 | OperationsBrowser 由 Rudy 預檢後建立 Workspace，確認建立專案後導向啟用設定。RudyActions 與 RudyActionReorder 驗證並發確認、撤權及排序。 |
| B6 | PW07ResourceFences、PW09WorkbenchRehearsal 驗證資源與選路。兩引擎元件測試涵蓋拖曳及鍵盤替代，同列控制項實測38 px，另有 44 px 配置。 |
| B7a、B7b | EA7WorkflowBrowser、EA7WorkflowStopsAndLimits 驗證兩步流程。LinearWorkflow 與 Python 宿主測試涵蓋單線版本和執行。設計器試跑只模擬派工與覆核，不呼叫模型或工具。 |

### 整合結果

- 管理台、設計系統及 starter 建置成功。管理台 83 項測試與 AC00 的 19 項檢查通過。Python 單線宿主範例通過。
- 全套 Go race 首輪有 414 項頂層測試通過、2 項失敗、6 項略過。RudyApplyBrowser 和 RudyGatewayBrowser 缺少費用確認操作，修正腳本後兩項均以 race 補跑通過。OperationsBrowser 已在兩個引擎驗證設計器透過 Gateway 讀取專案流程。
- A2、A4 由整合腳本建立獨立程序後另跑通過。剩餘略過為兩個僅供子程序使用的輔助測試及兩個需外部 Claude Code 宿主的案例。未重跑整套。企業身分供應商、實際模型回覆及正式宿主仍需環境驗證。

真人操作時間、求助率與技術 ID 手動輸入數尚未量測。流程 ID 可自動產生，指定覆核者仍需提供識別碼。

### 各批補充檢查

- AC01a、AC02 驗證收藏、版面重排及重設不跨帳號，異常不可隱藏。已處理的待審項退出待辦，歷史失敗仍可回查。
- AC03a 分測 inbound 及 outbound。後者等待外部宣告，驗證無主動同步。AC03b 加入部分成功、只重試失敗項及已過期預檢。
- AC04 五個範本逐一核對必要資源。另測建立成功但進度保存失敗，續作不產生第二個專案。
- AC05b 分別測 Workspace、Project、預算及客服排序。預算覆蓋幣別、日／月、影子／硬上限及整數 micros。不同 actor 不能使用彼此的預覽，舊對話不會沿用到新範圍。

## B0 契約基線

T00 [入口矩陣](baseline.md) 以第一階段交付版本為準。T01 [測資](../../../contracts/fixtures/operations-workbench/ac00.json) 涵蓋六角色與兩個 Workspace 下的三個 Project。T18-B0 整合通過，以下命令從根目錄執行。資料與身分是合成測資，PostgreSQL 由 Flyway 建立。供應商及真人操作不在這個測試的驗證範圍。

- `node ui/scripts/operations-ac00.mjs` 的 19 項權限及入口檢查通過。
- `go test -count=1 -v ./internal/gateway -run '^Test(Postgres)?OperationsAC00$'` 含實際 Gateway 回應、16 個 PostgreSQL 子案例及撤權後同團隊另一專案仍可讀。須設定隔離測試資料庫。

## 操作量測

QA 先以同一組資料走查，再請維運人員和開發人員分開操作，使用相同題目與權限。記錄每組人數、首次獨立完成數、求助與放棄次數、各次耗時與中位數，列出超標個案。計時包含實際請求等待，另記錄外部等待時間。無受試者時保留「待使用者驗證」，自動化耗時不能代表真人結果。

| 對應案例 | 起點至終點 | 目標 |
| --- | --- | --- |
| AC01a | 首頁可操作至指定授權設定頁出現 | 最多 3 次點擊，另記鍵盤步數 |
| AC02 | 登入完成至正確指出異常服務與下一步 | 10 秒內 |
| AC03a | 備妥憑證及可用服務，按新增至讀回啟用結果 | 5 分鐘內 |
| AC04 | 已有授權模型與可用範本，按建立至首次基本測試成功 | 3 分鐘內 |
| AC05a | 開啟失敗任務至指出與測試資料一致的原因及證據 | 1 分鐘內 |
| AC01b、AC05b | 進入 Rudy 模型設定至讀回新備援順序 | 30 秒內 |

逐項盤點一般維運路徑需手打的技術 ID，目標為零。重要設定具變更預覽、拖放具等效非拖放操作，兩者目標各為 100%，分別列出通過數與應驗總數。沒有適用項目時標「不適用」。

## 重跑入口

以下由儲存庫根目錄執行。先依[前台說明](../../../ui/README.md)安裝依賴，依[整合說明](../../../integration/README.md)準備 Flyway 管理的隔離 PostgreSQL 並設定 `GATEWAY_TEST_DATABASE_URL`。正式包不啟用 fixture。既有回歸僅涵蓋部分行為，每批另補本表案例的自動化或人工操作證據。

```sh
npm --prefix ui ci
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
npm --prefix ui run test -w @agent-gateway/admin
go test -count=1 ./contracts/...
npm --prefix ui run e2e:install
export PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers"
export GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python"
"$GATEWAY_TEST_BROWSER_PYTHON" -m playwright install webkit
export GATEWAY_TEST_OPERATIONS_ADMIN_DIR="$PWD/ui/admin/dist"
export GATEWAY_TEST_EA7_ADMIN_DIR="$PWD/ui/admin/dist"
export GATEWAY_TEST_RUDY_ADMIN_DIR="$PWD/ui/admin/dist"
export GATEWAY_RUDY_HISTORY_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export GATEWAY_RUDY_SANDBOX_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
go test -count=1 -v ./internal/gateway -run '^TestPostgres(OperationsBrowser|EnterpriseOIDCBrowser|EA7WorkflowBrowser|RudyApplyBrowser|RudyChatHistoryBrowser)$'
node ui/scripts/operations-ac00.mjs
python3 -B integration/linear_workflow_host.py
./integration/rudy.sh all
```

變更 Gateway、資料庫、派工或下游契約時再跑 `go test -race -count=1 -p 1 ./...`，依[整合案例](../../../integration/README.md)跑受影響入口與範例。檢查實際測試名稱、略過項與失敗輸出。建置成功、零案例、全部略過或合成模型回覆均無法證明真實供應商已連線。

獨立程序案例用 `bash integration/run.sh A2` 與 `bash integration/run.sh A4` 建置並執行。另依[對外連線測試](../../../integration/outbound-sessions/README.md)準備有、無 websockets 的 Python，以 `provider.sh -c sa9_nows,sa9_ws` 執行重連案例。

## 交接紀錄模板

每批附一筆去識別摘要。實際本機操作方式、主機、帳號、截圖、錄影、資料識別碼及查核紀錄僅存於 Git 忽略的 `local/<環境>/` 或其指定私人目錄。不得收錄憑證、密鑰、任務原文或對話內容。

| 批次／需求／任務／案例 | 版本與主責 | 角色、拓撲、資料來源及瀏覽器 | 重跑入口、預期與實際 | 結果與缺口 | 負責人及重驗條件 |
| --- | --- | --- | --- | --- | --- |
| 待填 | — | 分列合成與實際環境 | 附正向、拒絕、寫入核對與量測 | 未驗 | — |

結果分列通過、失敗、略過、待環境驗證、待使用者驗證。跨範圍洩漏、未確認寫入、重複副作用或正式包使用模擬資料時停止放行。量測未達標則列出阻礙與改善任務，重驗後更新結論。
