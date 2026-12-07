# 執行節點實作計畫

新版採用 Workspace → Project → Group／Agent。PW01–PW10 已完成工程整合與隔離環境驗收。正式租戶試行的責任人、站點資料與回切窗口見[消費端交接](../handoff/project-workbench-consumers.md)。[工作台整合驗收](#工作台整合驗收)

[需求與驗收條件](../requirements/agent-nodes/spec.md) · [分工與交接](delegation.md)

此表集中追蹤進度。完工時記錄提交版本、可重跑指令、測試環境與結果。模擬 provider 的 CI 證據與站點實機證據分別登記。

| 工作 | 前置 | 實作順序與完成條件 | 驗收 | 狀態 |
| --- | --- | --- | --- | --- |
| N0 契約 | 無 | 固定角色與路由能力、節點配置、受管呼叫預留與結算、MCP 工具輸入輸出及錯誤範例；核對舊節點升級行為。 | A2、A3、A5 的[節點契約案例](../../contracts/agent-nodes-v1.md#舊節點升級與契約案例)及 A4 的 [Worker MCP 案例](../../contracts/worker-mcp-v1.md#錯誤與驗收範例) | 契約完成 |
| N1 測試獨立化 | 無 | 追查測試目標與所有執行相依，移除 Whippet 測試或耦合，建立 Corgi 自有 Playwright 安裝與執行入口，保留現有 smoke 涵蓋率。 | A1 | 已通過 |
| N2 節點模型出口 | N0 | 核心完成排程限制及受管用量交易；runtime 串接節點直連，驗證斷線對帳與既有 Gateway 路徑。 | A2、A3 | 已通過 |
| N3 外部 Worker | N0 | 實作轉接器、共用 Skill、三種 Agent 接線範例；以模擬任務先驗租約與拒絕，再接真實 Gateway。 | A4 | 已交付，兩個客戶端待登入驗收 |
| N4 獨立部署 | N2 | 交付兩個角色的啟動腳本、設定樣板、指南與部署操作程序；逐一走讀首次建立及重啟。 | A5 | 已通過 |
| N5 架構與擴充文件 | N0、N2、N3 | 更新架構、README 與契約，完成 Manager 評估、框架維護標示及自訂 Worker 範例。 | A6 | 已交付 |
| N6 整合驗收 | N1–N5 | 先在乾淨環境重跑兩種網路拓撲，再於測試環境以本機節點執行；逐項回填 A1–A6 證據及未驗項。 | A1–A6 | 整合通過，客戶端限制如下 |

升級時先部署相容舊節點的 Gateway，再逐一以新身分註冊並驗證新節點。若節點直連失敗，停派新件並完成執行中 attempt 的對帳；在 Gateway 無外網的環境保留待處理任務，待可連線節點恢復後再領件。

## N0 驗證紀錄

- 以 `8431f17` 為基線核對目前節點報到、Gateway 模型請求、租約回收及舊設定的行為。
- macOS arm64、Go 1.23.12 執行 `go test -count=1 -v ./...` 通過，包含 HTTP v1 路由覆蓋、runtime 租約對帳及既有 MCP 測試。環境未設定 `GATEWAY_TEST_DATABASE_URL`，PostgreSQL 測試依既有條件跳過。
- 16 組 JSON 範例通過解析及交叉檢查，包含 provider 請求摘要、放行與結算收據、MCP 回應封包與 Project／Workspace 範圍。A2–A5 的程式與部署驗收證據於後續工作登記。

N1 已於 685d12e 整合。使用獨立 PostgreSQL 16、本機 Gateway 與 Chrome 執行 Playwright，結果為 Gateway UI smoke passed。整合 N0 校訂後，使用同一測試資料庫執行 go test -race -count=1 ./... 通過。

## 最終整合與客戶端驗收

- A1、A3、A5、A6：使用 PostgreSQL 16 執行 `go test -race -count=1 ./...`，包含模型額度、租約、兩角色啟停及自訂 adapter 成功與取消。使用 Chrome 連到整合版 Gateway 的管理台 Playwright smoke 通過。
- A2、A4：執行 [隔離整合測試](../../integration/README.md)。Gateway 對 provider 的主動連線探測失敗，節點直連成功；另驗模型中斷、跨 Project 就緒狀態、MCP 重送、工具授權、取消和過期後回收。
- Codex 實際載入 Skill，以專屬測試節點呼叫 MCP，成功從報到、領件、確認狀態走到提交，Gateway 任務為 succeeded 並保存 result_ref。以非互動 CLI 測試時，需在該 session 授權 Corgi MCP 工具呼叫。
- Pi 的 MCP 探索成功，列出五個 Worker 工具。模型 OAuth 回傳 invalid_grant，實際任務保持 queued。Claude Code 可辨識專案的 MCP 配置，狀態為 Pending approval；模型 OAuth 已過期，實際任務保持 queued。兩者的真人登入與完整模型接單待驗。

## 公司 Agent 管理

依[公司 Agent 規格](../requirements/company-agents/spec.md)執行。第一波並行交付 C1 目錄／分配／快照資料模型、C2 消費與派工／結算、C3 管理台。整合者統一契約及處理相依介面。第二波更新既有呼叫端、測試、OpenAPI、升級文件與驗收；使用獨立 PostgreSQL、Go race、Playwright 與現有離線 Gateway／Worker 整合流程。

### 公司 Agent 交付與驗收紀錄

| 工作 | 合入成果 | 實際驗收 |
| --- | --- | --- |
| C1 | 目錄 CRUD、分配、委派設定、遷移 007 與 OpenAPI | PostgreSQL 驗證跨 Project／Workspace 拒絕、停用與撤銷、委派開關與 Skill 子集。 |
| C2 | 依 Agent ID 送件、HTTP／A2A 授權、任務設定快照、依原費率結算與遷移 008 | 使用獨立 PostgreSQL 16 執行 go test -race -count=1 ./...，全套通過。 |
| C3 | 平台公司 Agent 管理及 Project／Workspace 分配與自訂 | npm --prefix ui run build 通過；使用本機 Chrome 跑既有 Gateway UI smoke 與新增 company_agents.py，兩者通過。 |
| C4 | 使用說明、宿主交接、OpenAPI、升級指南及隔離測試 | integration/run.sh 的 A2、A4 通過，包括禁止送件覆寫模型、替換節點、離線 Gateway、MCP 斷線重送與改價後按原費率記帳。 |

此輪使用隔離資料與測試 provider。正式宿主切換依[部署順序](../company-agent-cutover.md)協調。

## 企業 Agent Gateway

本節追蹤[企業版規格](../requirements/enterprise-agent-gateway/spec.md)，以階段驗收控制上線順序。E0–E4 及首波管理台是企業試行的最小交付。

| 工作 | 前置 | 實作順序與交付 | 放行依據 |
| --- | --- | --- | --- |
| E0 契約與基線 | 現行 v1 | 身分矩陣、版本與錯誤範例、事件字典及保存表已交付。單／雙實例壓測、值班調查時間與復原實測由 E4 基線工作回填。 | 平台、資安、SRE 和宿主確認契約與量測環境，可重跑基線。門檻待簽認。 |
| E1 身分 | E0 | OIDC 與具名 actor → 限域讀取 → 到期與輪替；先以測試 Project 並行驗證既有登入及內嵌模式 | EA1 |
| E2 發布 | E1 | 擴充 revision 與分配資料 → 初始化既有設定為首版 → 草稿、差異、核准、樂觀鎖、發布與回復；先測試 Project 啟用，再啟用正式寫入限制 | EA2，舊宿主以原 Agent ID 送件 |
| E3 診斷與保存 | E0，正式開放查詢需 E1 | 建事件關聯與伺服端篩選、分頁 → 限域查詢與匯出 → 遮蔽、清理與中斷續傳 | EA1、EA3 |
| E4 營運與升級 | E0；整合需 E1–E3 | 建指標及告警 → 尖峰與斷線測試 → 舊節點共存 → 隔離還原與雙實例升級演練 | EA4，值班人員可依紀錄重跑 |
| U1 後台試行 | E0，可先用契約 fixture，串接依 E1–E3 | 範圍選擇、角色導覽、任務調查、Agent 上架、稽核查詢分批串接；用既有 hash 深連結與 /corgi/ 子路徑回歸 | EA1–EA3、EA8 |
| E5 預算與成本 | 首波試行、E3 | 價目與用量來源 → 預算預留及對帳 → 提醒與成本明細；先影子計算，比對歷史收據後才開硬上限 | EA5，逐項差異可解釋 |
| E6 模型備援 | E5 | 核准端點與適用範圍 → 故障分類、路由與熔斷 → 模擬中斷及成本對帳 | EA6 |
| E7 工作流試點 | E2、E3、E5 與宿主選定案例 | 固定兩步流程、run 與核准事件 → 取消傳播、重放與待對帳清單 → 操作台追蹤 | EA7；試點審查後再決定推廣 |

每波更新 OpenAPI、HTTP 與涉及的 MCP／A2A 契約並驗證舊客戶端。QA 使用隔離 PostgreSQL 執行 `go test -race -count=1 ./...`，建置 UI、執行相關 Playwright 和隔離整合測試。證據記錄 SHA、環境、重現指令、實測值及未驗項。部署失敗先關閉新增功能／恢復相容版本，涉及資料還原時依部署指南另行決策；各階段驗收前保留舊欄位與讀取路徑。

### E0 契約交付

- 以 `ecbd571` 為現行基線，盤點 34 條 HTTP v1 管理路由。E1、E2、E3 與 U1 使用同一批合成 fixture，涵蓋同名 Workspace 隔離、權限撤銷、輪替、版本衝突、拒絕、回復及事件續傳。[契約與 fixtures](../../contracts/enterprise-e0.md)
- 主庫、備份、匯出與隔離還原採資料保存表的起算條件及清理邊界。[資料保存表](../requirements/enterprise-agent-gateway/retention.md)
- macOS arm64、Go 1.23.12 執行 `go test -count=1 -v ./contracts` 通過，核對 OpenAPI、管理路由的最低角色、快照與事件關聯及遙測欄位。另核對合成資料的輪替、回復與外送續傳案例。

| 企業試行簽認項目 | 確認窗口 | 狀態 |
| --- | --- | --- |
| IdP、issuer 與群組對應、角色授權範圍、緊急登入流程、機器憑證效期與重疊期 | 平台、資安、宿主 | 待簽認 |
| 敏感資料分類、任務／稽核等保存期間、匯出權限、備份與可補送窗口 | 平台、資安、宿主 | 待簽認 |
| 部署拓撲、預期 Project／Workspace 數、尖峰流量、容量與延遲門檻、值班調查目標 | 平台、SRE、宿主 | 待簽認 |
| 復原目標 RPO／RTO、備份及金鑰備援流程 | 平台、資安、SRE | 待簽認 |
| 價目、預算及供應商可保證的計費上界、核准備援的能力與資料區域 | 平台、SRE、宿主 | 待簽認 |
| 正式工作流案例、主管授權、資料分類及副作用對帳證據 | 平台、資安、宿主 | 待簽認 |

### 各波合併與驗收

原始 `develop` 為 `ecbd5717ba697b076797ecc3f6e9249b530f3e77`，規劃基線為 `4472eac242b376f3e8f1c99ea80552d1b5e37ebd`。各波合入 `feature/enterprise-agent-gateway` 後驗收。以下結果來自本機隔離環境與合成資料。

| 工作 | 來源提交 | Feature 合併提交 | 驗收結果 |
| --- | --- | --- | --- |
| E0 契約 | `a93e77c6b4b1927321f2c1f5ff8b94b4edfdd687`（t15w） | `247b5d5feeb0d71c59936320aa6ceee34efb8ef7` | 管理路由矩陣、版本與事件 fixture、PostgreSQL race 回歸通過。 |
| E0 容量基線 | `4aac0f6299c1bd40327c080e3abc121cbb6051da`（t15x） | `38ae7d1c23d13e046fcd3ce4b33bec4961333803` | 單／雙實例量測、PostgreSQL race 及離線 A2／A4 整合通過。試行門檻待實機簽認。 |
| E1 身分 | `f89ef2241e1c524963bc5a21e37a633c948284f0`（t160） | `84ae6c09be02d7c3f65a409f64f35f43163579e0` | 隔離 EA1 身分、作用域與憑證測試通過。PostgreSQL race、管理台及公司 Agent 瀏覽器回歸、離線 A2／A4 通過。 |
| E2 發布 | `6fbb2c567302543529bfdfeba2f22cfc18b3c356`（t163） | `fd8d35a6492d99e3ef6d6788436fb522065e671a`，相容修正 `a05189095043d7d137dc2e6f9833a4b5505a33c9` | 隔離 EA2、PostgreSQL race、管理台及公司 Agent 瀏覽器回歸、離線 A2／A4 通過。 |
| E3 診斷與保存 | `890c24090f4400a17bb7d9beff49ef85f8940426`（t161） | `07063939334662611930fbeb912f1704fcbe4cfa` | 隔離 EA3 與 E2 發布、回復事件投影通過。PostgreSQL race、雙 Chrome smoke、離線 A2／A4 通過。 |
| U1 後台 | `c1c42ceda9ab37b7a6836bdeb65d22e1a86f2b9b`、`8175e4eda485ef40ed069ad0df383bc69abb7f43`（t162） | `1b5074c4bb299d2581244b2df29adc33e05d1541`，相容修正合併 `ad269d6d1fd995442c39270b333c2bcf2c430699` | 真 Gateway EA8 與既有權杖流程通過。PostgreSQL race、雙 Chrome smoke、離線 A2／A4 通過。 |
| E4 維運與升級 | `e6cf04c88b470d754284e37dda577de3b73b268b`（t15x） | `7122f6d3f09d387ade1e94f57082aca8705bbf4e` | 隔離 EA4 雙實例升級、資料還原、解密與告警通過。首波合併版通過 PostgreSQL race、雙 Chrome smoke、真 EA8 及離線 A2／A4。 |
| E5 預算與成本 | `d54cf64c9f5cb2487f73a8d5f4f53fc7741618ba`（t164） | `ecd66a916abddfe0db0e0e1b5e3265c6c14bef78`，測試映像修正 `3e733d3f3d4020f2248e34fe4ba68a925629a7f7` | 隔離 EA5 及合成成本頁檢查通過。整合 PostgreSQL race、雙 Chrome smoke、真 EA8、離線 A2／A4 通過。 |
| E6 模型備援 | `aedc7bbea60f0e6ba42d10d98708e6c6836e4c38`（t165） | `1eba5bc78d9f3e141221f91b42fc573d7ce6b5fa` | 隔離 EA6、E5 用量對帳與既有節點相容通過。整合 PostgreSQL race、雙 Chrome smoke、真 EA8、離線 A2／A4 通過。 |
| E7 工作流試點 | `c3b178dc0a2f7abf69b3cf9909682120d9cd30b0`（t166） | `f6df07873f0b0273c3d78fdc2406cc06dbd9e8f2` | 合成 EA7、流程追蹤 Chromium、整合 PostgreSQL race、雙 Chrome smoke、真 EA8、離線 A2／A4 通過。 |

規劃基線以 Go 1.23.12 與隔離 PostgreSQL 16 跑 `go test -race -count=1 ./...`，以本機 Chrome 執行 `ui/scripts/smoke.py` 與 `ui/scripts/company_agents.py`，並執行 `./integration/run.sh`，全數通過。

#### E0 容量量測

t15x 在乾淨的 `4aac0f6` 上依序執行單、雙實例。環境為 Docker Linux arm64、Go 1.23.12、PostgreSQL 16.16，runner 可用 15 CPU。兩次皆使用以下負載。 [容量量測指南](../guides/enterprise-capacity-baseline.md)

```sh
./integration/baseline/run.sh 1 -duration 4s -large-rate 16 -small-rate 2 \
  -workers 2 -work-time 200ms -drain-timeout 15s
./integration/baseline/run.sh 2 -duration 4s -large-rate 16 -small-rate 2 \
  -workers 2 -work-time 200ms -drain-timeout 15s
```

| 指標 | 單實例 | 雙實例 |
| --- | ---: | ---: |
| 大／小 Project 成功件數 | 64／8 | 64／8 |
| 負載任務入帳筆數 | 72 | 72 |
| 領件 API p95（ms） | 26.17 | 28.20 |
| 大／小 Project 佇列 p95（ms，含排空） | 4,110.04／3,943.70 | 4,268.17／3,889.33 |
| 大 Project 積壓時小 Project 領件數 | 3 | 4 |
| API 錯誤／租約逾期 | 0／0 | 0／0 |
| 續租探測成功數 | 3／3 | 3／3 |

雙實例以另一台重送同一筆探測任務完成請求，該任務維持一筆結算。值班調查耗時、RPO／RTO 與現場容量門檻留待 EA4 演練及正式簽認。

#### E1 身分驗收

在隔離 PostgreSQL 16 上執行 `go test -race -count=1 ./...`，以 Playwright 和本機 Chrome 實際完成 `/` 與 `/corgi/` 的合成 OIDC 回呼、原 hash 深連結、同名 Workspace 隔離及登出。資料庫案例另驗證簽發者與受眾、有效期、未核准群組、內嵌身分、緊急會話、Gateway 撤權和憑證重疊輪替。遷移 `009` 套用後由舊 Gateway 新增的節點可向新版認證，撤銷及到期的憑證回 401，在途呼叫完成對帳。[身分契約](../../contracts/http-v1.md#管理登入與設定)

套用 Gateway 撤權後，下一次存取即拒絕。IdP 群組變動在下次登入載入。正式 IdP、群組對應以及外部 IdP 撤權時效待實機簽認。匯出與管理台的整合證據登記於 E3 與 U1。

#### E2 發布驗收

以隔離 PostgreSQL 執行 `go test ./internal/gateway -run '^TestPostgresEA2' -count=1`。兩個 Gateway 實例並行編輯同一草稿，拒絕過期版本與作者自核。發布及回復後，三筆送件分別保留 Agent 版本 1、2、3，固定任務費率以 TWD 最小單位入帳 125、175、125。涵蓋分配治理、領域資料遮蔽、既有 Agent ID 及 A2A／MCP 客戶端。[發布契約](../../contracts/http-v1.md#配置治理與版本)

管理台回歸發現建立公司 Agent 的 v1 回應新增了 `revision`。建立及修改入口在 `a051890` 恢復原回應格式，版本查詢照常，Go race、Chrome smoke 與離線 A2／A4 重跑通過。治理試行範圍以及歷史保存與回復窗口待實機簽認。

#### E3 診斷與保存驗收

以隔離 PostgreSQL 執行 `go test ./internal/gateway -run '^TestPostgresEA3' -count=1`。從等待原因追查 `model_not_ready`、特定節點與生效版本。確認同名 Workspace 及同時序事件的分頁隔離，合成敏感值掃描零命中。[任務與稽核契約](../../contracts/http-v1.md#企業任務診斷與稽核)

關閉及重開 Gateway 後以持久 checkpoint 重送同一批事件並 ACK，查詢與匯出對應相同 `event_id`。撤銷匯出授權後存取遭拒。獨立清理任務內容、稽核查詢及匯出窗口，保留待對帳及可重送資料。清理失敗會回滾並留稽核，過期游標回 410。E2 的發布及回復事件帶入正確的審查身分、作用域和版本。正式保存期限與接收端服務待實機簽認。[匯出與清理契約](../../contracts/http-v1.md#稽核匯出與清理)

#### U1 管理台驗收

以合併修正 `ad269d6` 建置管理台，使用 `ui/scripts/enterprise_ea8.py --browser-channel chrome --auditor`、實際 Gateway 執行檔、隔離 PostgreSQL 及合成 IdP。鍵盤操作和 `/corgi/` 深連結通過。平台上架與分配、Project 生效與限域、值班診斷與撤權、稽核搜尋的自動化操作耗時分別為 4.90、1.53、6.56、1.46 秒。涵蓋版本衝突後保留輸入、回復、離線、缺用量與密值遮蔽。[管理台驗收指令](../../ui/README.md#企業管理台與-ea8)

合併後發現既有權杖登入也會取得 grants，導致根路徑開啟授權範圍頁。依行為人、角色及範圍辨識既有權杖身分後，根路徑「新增 Project」、舊任務與稽核入口及真 EA8 重跑通過。正式操作者的上架與值班調查目標待實機簽認。

#### E4 維運與升級驗收

t15x 以 E1–E3 整合候選加入 E4，保留既有 Go `Config`、`Open` 與 `OpenWithAdmin`，另提供 `OpenWithMetrics`。隔離雙實例由 `ecbd571` 排空升級到 `e6cf04c`，使用下列負載。[監控與還原演練](../../deploy/enterprise-e4.md)

```sh
corgi_ea4_report_dir=$(mktemp -d "${TMPDIR:-/tmp}/corgi-ea4.XXXXXX")
./integration/baseline/run.sh ea4 "$corgi_ea4_report_dir" -duration 20s -large-rate 12 \
  -small-rate 2 -workers 2 -work-time 150ms -drain-timeout 25s
promtool check rules deploy/enterprise-e4-alerts.example.yml
promtool test rules integration/baseline/alerts.test.yml
```

大／小 Project 完成 240／40 件且逐件入帳，同一完成請求跨實例重送仍只入帳一次。舊節點經新版提交 41 次，小 Project 在混跑期間遇大 Project 積壓仍領件 21 次。大小 Project 送件 p95 分別為 28.50／30.61 ms，E3 checkpoint 的限域積壓為 2 筆。獨立 PostgreSQL 完成還原、舊新歷史讀取與模型解密，RPO 0.648 秒、RTO 5.738 秒。9 條告警規則通過檢查，合成佇列、派工與積壓的觸發及解除通過。正式門檻、告警啟用及站點操作待實機簽認。

#### E5 預算與成本驗收

以隔離 PostgreSQL 執行 `go test -race -count=1 ./internal/gateway -run '^TestPostgresEA5'`。兩個實例競爭同一預算最後一席時只預留一筆。涵蓋重送、取消、送出後失聯、跨週期對回原價目、歷史收據、用量缺漏及 `external` 未知。成本 API 分列各幣別、成功任務費、實測 token、估計成本及未決預留。Chrome 合成成本頁驗證作用域切換、硬上限警示、實測零與未知、鍵盤明細及幣別篩選。[HTTP v1 成本契約](../../contracts/http-v1.md) · [受管模型帳務](../../contracts/agent-nodes-v1.md#受管模型帳務與路由嘗試)

`3e733d3` 把新用量套件納入離線整合及升級演練映像。正式價目、幣別、預算週期、硬上限與供應商模型綁定能保證的計費上界待實機簽認。

#### E6 模型備援驗收

以隔離 PostgreSQL 執行 `go test -race -count=1 ./internal/gateway -run '^TestPostgresEA6'`。Gateway 和 `node_direct` 測試供應商連線建立失敗、送出後逾時、熔斷及探測。連線前確認未送出的嘗試先釋放預留，備援限作用域、能力與資料區域相符的核准端點。送出後逾時保留未決收據，嘗試依同一邏輯請求與實體序號對回 E5。`node_direct` 憑證留在節點。正式端點、資料區域、能力及價目待實機簽認。[受管模型備援](../../contracts/http-v1.md#受管模型備援) · [節點帳務與備援契約](../../contracts/agent-nodes-v1.md#受管模型帳務與路由嘗試)

#### E7 工作流試點驗收

試點以合成文件摘要、主管核准及產出交接草稿為例。隔離 PostgreSQL 上的 `go test -race -count=1 ./internal/gateway -run '^TestPostgresEA7'` 驗證重播只建立一件子任務、等待核准時重啟可續行、限域具名核准、父任務取消、期限、E5 帳務額度及未知副作用對帳。用建置版管理台、Playwright 和本機 Chrome 在 `/corgi/` 操作 run 明細、狀態及限域。正式宿主案例、主管身分對應、資料分類和對帳證據待實機簽認。[宿主試點與驗收指令](../../examples/workflow-pilot/README.md) · [固定兩步工作流契約](../../contracts/http-v1.md#固定兩步工作流試點)

#### 完整程式整合驗證

在 `f6df07873f0b0273c3d78fdc2406cc06dbd9e8f2` 使用 Go 1.23.12、隔離 PostgreSQL 16、合成 IdP 與本機 Chrome 驗證。`go test -race -count=1 ./...` 通過，含根路徑與 `/corgi/` OIDC、EA2、EA3、EA5、EA6、EA7、指標及舊資料相容。設定 Playwright Python 與建置後的管理台目錄，確保 EA7 Chromium 案例執行。`npm --prefix ui run build`、兩條既有 Chrome smoke、真 Gateway EA8 及 `./integration/run.sh` 的離線 A2／A4 通過。OpenAPI 路由、JSON 鍵唯一性、1,883 個本地參照及文件連結一致。[瀏覽器驗收入口](../../ui/README.md) · [離線整合入口](../../integration/README.md)

t15x 以相同 20 秒負載重跑完整程式版 EA4。從 `ecbd571` 排空一台升到 `f6df078` 並套用 `009`–`014`。280 件成功且逐件入帳，跨實例重送只入帳一次。舊節點在新版提交 26 次，小 Project 在積壓期間領件 20 次，限域匯出積壓為 2 筆。大小 Project 混跑送件 p95 為 25.72／39.63 ms、佇列 p95 為 5.723／5.669 秒、續租 p95 為 39.82 ms、鎖等待取樣 p95 為 15.471 ms。隔離還原查回兩筆歷史並驗證模型解密，RPO 0.598 秒、RTO 4.791 秒。正式容量、值班及復原門檻待實機簽認。[EA4 重跑方式](../../deploy/enterprise-e4.md#本機雙實例升級與隔離還原)

## 三個產品租戶接入

PT-A、PT-B 與 PT-D 的合成配置及 Gateway 重播已交付。平台隔離與完整整合已通過，正式接入待各站點簽認。 [產品租戶接入規格](../requirements/product-tenants/spec.md) · [配置與重播指南](../guides/product-tenant-acceptance.md)

| 驗收 | 合成交付 | 待執行與簽認 |
| --- | --- | --- |
| PT-1 租戶接入 | 三組獨立 Project、同名 Workspace、限域 Key、模型及預算。重播檢查各自的探索結果及越界 `404`。 | 平台與站點確認正式映射、管理與資料庫拓撲、資源及憑證保管。 |
| PT-2 共用資源 | 共讀合成樣本矩陣、可解析的 Skill 版本及 Bloodhound 單一分配版本升降。重播驗證另兩組的分配及 Worker 快照。 | DogStack／資料負責人與各 Worker 負責人簽認正式資料及 Skill。 |
| PT-3 背景執行 | 合成宿主保存修訂與冪等鍵，重播送件回應中斷、重啟、補件、失敗及晚到結果。 | 各宿主交付 PT-C 並比對操作修訂、task_id、結果授權與領域副作用。 |
| PT-4 上線閘門 | 按產品演練取消、撤銷 Key、晚到回應拒絕與合成確定性流程，其他產品可繼續送件。 | 隔離整合已通過，各站點驗正式宿主入口及回復流程。Bloodhound CI 身分與派工待簽認。 |

2026-12-01，工作樹基線 `d3bcb7a`，macOS arm64／Go 1.23.12。`TestOpenAPIV1MatchesRoutes` 與 `TestPTFixture` 各執行一次並通過。首次編譯的 Go 匯入錯誤修正後，只補跑尚未執行的 `TestPTFixture`。Bash 語法、Compose 配置與 `git diff --check` 通過。worker 階段未使用 Docker。

PM 以平台版本 `093e160` 在隔離 PostgreSQL 執行 `go test -race ./...` 與 Docker `./integration/run.sh`，均通過。後者包含 A2、A4 與 PT-1～4。另以三個產品的 Python client 經本機 Gateway 實測各自送件、同鍵重送、狀態查詢及跨 Project 拒讀（404）。

正式切換依各產品獨立簽認。遇到異常先停該產品 AI 入口，再逐件追蹤或取消已受理任務並回復分配版本。 [待站點驗收與回復步驟](../guides/product-tenant-acceptance.md#待站點驗收)

## PW02 範圍遷移

已整合 `826cdd3`、`863aa45`。Go 1.23.12 與隔離 PostgreSQL 16 執行 `go test ./internal/gateway -run '^Test(PostgresPW02ScopeBackfill|PW02MappingCandidates)$' -count=1 -v`，兩項通過。涵蓋明示歸屬回填兩次、碰撞及未認領例外、範圍拒絕與在途工作讀取。正式租戶歸屬清冊由部署方確認。[回填入口](../../cmd/workbench-backfill/README.md)

PW03 身分（t1bz）、PW05 供應整合（t1c1）、PW07 資源與發布（t1c0）已在獨立工作樹開工。PW05 與 PW07 的正式授權驗收依 PW03。

## PW04 正式外框與後續接線

`9bedef5` 已合入 feature。正式前台建置通過，Chromium 以合成 session 重播部署前綴、登入回頁、範圍切換、拒絕、撤權與登出，並檢查 390／1280／1440／1920px 版面。六角色與實際 Gateway 接線列入 PW03／09 驗收。

PW06 調度（t1c2）、PW08 營運投影（t1c4）、PW09 前端接線（t1c3）已在獨立工作樹開工。依相依路由逐項驗收；正式部署與企業目錄由部署方確認。

## 工作台整合驗收

| 工作 | 整合紀錄 | 實際驗證 |
| --- | --- | --- |
| PW03、PW05 | `4914ca3`、`850bda0`、`7e3ae6e` | PostgreSQL 16 的六角色／撤權、Provider 同步與授權、舊設定遷移、過期同步結果均通過。 |
| PW06、PW07 | `ae6bafb`、`9b8aedd`、`82a27c1`、`be2b72c` | PostgreSQL 驗證雙 Gateway 配額、確認未送達的備援、未知送達保留收據、覆核／封鎖與隔離試跑。 |
| PW08、PW09 | `5ac0ec8`、`3cea865`、`db011e1` | 已接上範圍、Provider、發布、工作與帳務追查；隔離調度演練、Group 啟停與唯讀清冊、工作清單模型／耗時／Token 分別整合於 `9b8c38c`、`e3fc221`、`b457cc9`。 |
| PW10 相容性 | `b3b539e` | 三個合成租戶在同一 PostgreSQL 由舊版升級再回切。兩次回填一致，重送費用差額為零。詳細結果見[宿主交接](../handoff/project-workbench-consumers.md)。 |

### 最終整合結果

- 在 macOS arm64、Go 1.23.12 與隔離 PostgreSQL 16 執行 `go test -race -count=1 -timeout 25m ./...`，程式版本 `4075512` 全部通過。演練採用 migration 033、獨立紀錄與分流游標；測試核對雙 Gateway 冪等、硬預算及正式工作與帳本無新增。後續 `02166e3` 僅新增快照中繼資料斷言，單獨以 race 驗證通過。
- `./integration/run.sh all` 的 A2、A4 和 PT 均通過。候選版 `124b0c0` 執行 `./integration/pw10.sh upgrade` 通過舊版建立資料、升級回填、切回舊版三階段。保留原工作與收據，重送帳差為零。[逐宿主切換證據](../handoff/project-workbench-consumers.md)
- `npm --prefix ui run build`、PW09 六角色及隔離演練的 Chromium 契約案例均通過。以 PostgreSQL 16、實際 Gateway、Chrome 執行 `ui/scripts/smoke.py`，從舊宿主送件一路查至任務、attempt、稽核及登出，合成工作 ID 為 `task-vaq_Z8n2uAscGId6BnruHN8t3UpULihDLT2vQb7S9Rw`。企業 LDAP／IdP、實際 Provider 與各站點資料仍待部署方驗收。

## PW10 升級回歸準備

- **離線已通過。** 2026-12-03，以 `33fe001` 為工作樹基線，在 macOS arm64／Python 3.9.6／Go 1.27.4 上使用暫存 Go 編譯快取執行 `./integration/pw10.sh offline`。範圍 3 個測試、API 20 筆 v1 樣本與 4 組新版情境、RBAC 32 筆 v1 步驟與 31 個新版判定均通過，另通過既有契約及 PT、A2A、內嵌 Notes MCP、Worker MCP 離線測試。
- **實際 Gateway 基線通過。** 整合提交 `fd5b093` 以 Go 1.23.12、獨立 PostgreSQL 16 及隔離 Compose 執行 `./integration/pw10.sh gateway`，A2／A4／PT 及 10 個 PostgreSQL 測試全部通過，涵蓋 A2A、嵌入式宿主、升級、OIDC、授權範圍、稽核匯出及費用。最終放行待 PW02–09 整合後完成實際回填、舊新雙讀、前台回歸、逐宿主試行及回切。 [重播入口與退出條件](../../integration/README.md#pw10-升級回歸準備)

## Harness 與 Skill 管理

[分批實作與上線驗收](../requirements/agent-resources/implementation.md)

[平台資源政策規格](../requirements/agent-resource-policy/spec.md) · [交付與驗收紀錄](../requirements/agent-resource-policy/acceptance.md) · [部署與操作](../guides/agent-resource-policy.md)

## 對外常駐連線

外部 Agent 以 Manager 模式（工頭，管理 N 個 Worker）或 Worker 模式長時間在線，由客戶端主動建立 WebSocket／長輪詢 session，Gateway 不需對外連線。推論供應服務改為主動連出。[規格](../requirements/outbound-sessions/spec.md) · [介面設計](../requirements/outbound-sessions/interfaces.md) · [分批計畫](../requirements/outbound-sessions/implementation.md) · [分工任務](../requirements/outbound-sessions/delegation.md) · [開工說明](../requirements/outbound-sessions/kickoff.md) · [驗收紀錄](../requirements/outbound-sessions/acceptance.md)

| 批次 | 任務 | 狀態 |
| --- | --- | --- |
| S0 契約凍結 | OS01 | 完成（契約 1.0.3） |
| S1 Session 基礎 | OS02、OS03、OS04 | 完成，SA2–SA5 通過 |
| S2 Worker 模式常駐 | OS05、OS06 | 完成，SA6、SA7 通過 |
| S3 Manager 模式 | OS07、OS08 | 完成，SA8 通過 |
| S4 推論供應連出與推論期限 | OS09、OS10 | 完成，SA9–SA11 通過（300 秒全期限待驗） |
| S5 管理台、整合與試行 | OS11、OS12、OS01 | 本機整合驗證全數通過（`3dcde14`）；測試環境 試行與 72 小時待環境驗證 |
