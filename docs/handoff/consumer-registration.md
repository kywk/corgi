# 消費端註冊、配給與心跳交接

**CR0–CR6 已整合，AC01–AC18 隔離環境驗收通過。** [計畫](../requirements/consumer-registration/plan.md) · [任務](../requirements/consumer-registration/tasks.md) · [驗收](../requirements/consumer-registration/acceptance.md)

設計基準 1adc20c，功能分支 feature/consumer-registration。CR00 由 c01ecfa、e38b1a7、2b6ab38 定版，CR01 為 23fbc7d，CR02 為 8a67d67。由最新包含這些提交的整合版本接手。先檢查 git status -sb、git log -1 --oneline 和 git ls-files --others --exclude-standard。保留現有工作樹變更。

## CR4 心跳與三語生命週期

整合 3d294c7、4674070、51f6e98、d9a7a02、c24fa99、57d34e3、c8657fc、0ab5ec4。Go、Java、Node.js 共用 Manifest 與心跳語意。預設每 10 秒更新，分別處理 30 秒在線證據、90 秒快照期限與底層提早過期。僅有模型設定不等於在線。配給版本、政策、佇列容量和期限由 Gateway 在送件及派工時核對。

- 通過 Go SDK 全套 race、Java Maven clean test 68 項、Node.js 型別檢查與 72 項測試、integration/sdk_registration/run.sh、TestPA41 與 integration/sdk_availability/run.sh。TLS 實連涵蓋核准後免重啟、雙版並行、恢復不重送、唯讀匯出送件與 Context 隔離。依此進入工作台與 CLI 聯驗。
- 獨立 OpenAPI 與主 OpenAPI 已同步，管理端顯示四態、最近送件與個體數。線上操作見[設定與使用指南](../guides/consumer-registration.md)。

## CR5 專案工作台

整合 d083427、0ab5ec4、0b8c0de。使用正式管理台、Gateway、隔離 PostgreSQL 與具名測試管理工作階段。以 ui 下的 npm run build:ui、npm run build -w @agent-gateway/admin 和 npm test -w @agent-gateway/admin 驗證，125 項測試通過。TestRegistrationBrowser 在 Chromium 驗證 1440、1024、390px、200% 等效視窗、鍵盤與焦點、遮蔽、衝突、部分啟用、匯出、共用資源撤銷、停用及退役。過期證據另由 TestCR31ExpiredEvidence 驗證。可進入 CR6 整合。實體手機與瀏覽器原生縮放未測。

## CR6 CLI、範例與回歸

整合 244a396、72c232c、0ab5ec4、0b8c0de、3a6c406、ecd19e9。入口為 [CLI](../../cmd/corgi/README.md)、[三語範例](../../examples/consumer-registration/README.md)、[驗收對照](../requirements/consumer-registration/acceptance.md)及[重跑指令](../../integration/README.md#消費端註冊與生命週期)。

- 隔離 PostgreSQL 從空庫經 scripts/flyway.sh migrate validate 建立範本，只複製測試資料庫。全專案使用 go test -count=1 -v -timeout 25m ./...，另開啟瀏覽器、真實 SDK、跨語用戶端、節點及 Worker 驗證。外層 Go 模組不含各語 SDK 獨立套件。
- AC02 初次送件回 404。匯出時補上不含資源正文的不可變索引，三語載入送件及跨 Client 拒絕重跑通過。Worker 六個實連測試初次缺少核准配給，補齊測試任務與配給後 go test -count=1 ./cmd/worker-mcp 全套通過。未放寬正式授權。
- 通過 Python 契約 16 項、範例測試、文件相對路徑及 JSON 檢查。依 integration/Dockerfile 的來源範圍，Linux arm64 建置 corgi、node、worker-mcp、consumer-key-idle-report 與 integration 測試執行檔。未建置完整 Docker 映像，未部署至實際環境。
- 全量首跑有兩個套件失敗。除上述 Worker 外，Gateway 撤銷案例需同時容納兩件任務，Key 清單測試需限定授權表格，另有 WebKit 路徑未設定。eb503c1 調整測試，修正環境後失敗案例逐項重跑通過，Rudy 五項原略過的瀏覽器測試亦補跑通過。Chromium 與 WebKit 的 AT-34 模擬和實連均通過。未重跑其餘已通過案例。
- 未解失敗無。測試輔助程序 TestManagerHost 與 TestHostProcess 略過獨立執行。需外部 Claude Code 的 TestRealHostThreeTasks 和 TestRealHostManagerCrossGroup 未執行。這些環境項目不計入 AC 通過數。沒有後續開發批次，實際部署前依環境入口確認主機與正式憑證。

## CR3 放行紀錄

整合基準 d079715。候選與版本閉包 38261af，具名審核、試跑、啟用及匯出 603f603，執行驗權 eaef81d。配給與工具權限依任務固定，送件、領件、工具、工作流及重試均重新檢查授權。管理員核准的派工政策及暫停後備援見 b024488。工作台先合併精靈、審核及歷程，待 CR5 驗收完整操作。

- 通過空庫 Flyway migrate、validate、TestCR20/30/31/32 系列、TestBindingRequiredAcrossProtocols、TestRegistrationPartialActivation、三語 TLS 實連與匯出檔重驗、protocol 全套、contracts、testdb、embedded 範例及 16 項 Python 契約。三語送件與串流通過 Go race、Java Maven、Node.js 57 項。管理台元件及型別檢查通過。
- 首輪 Gateway 有 63 項失敗，修正缺少配給的測試資料與授權後，第二輪剩 9 項及客服整合 1 項。逐項修正後重跑全數通過，包括 D7、EA3、EA6、PW10、AT17、Manager、直連計費、Key 並行、工作流目標隔離與客服基線。A2 和 A4 以真節點程式驗證。權限不足與不可見目標分別回 403、404。整批全量重跑留在 CR6。
- AC04–06、11–14 僅認列 Gateway 部分。未開啟瀏覽器環境的測試略過，CR5 補真實瀏覽器。CR4 以固定配給整合狀態取樣、送件限制、個體觀測與跨語重載，待驗 AC03、06–10、15、18。

## CR2 放行紀錄

整合基準 06b3743，Gateway f2fa58e、464a519，SDK e7cc026，共用 HTTP fc84230。三語使用[消費端設定指南](../guides/consumer-registration.md)的比對與申請方法。未開放以待審 Agent 執行。

- 通過隔離空庫 `go test -count=1 ./integration ./internal/gateway -run 'Test(Registration|CR2|PA21|CR11|AccessClient|ProjectStatus)'` 的註冊與權限案例。20 組同時握手補送只建一單九項。測試涵蓋四項配三項、正文與摘要、跨 Client 隔離、限流和額度。另以 CORGI_TEST_LIVE_SDK=1 驗 TestRegistrationLiveSDK，三語各自透過 TLS 對獨立 Gateway 取得九項結果。
- 通過 Go SDK race、Java Maven、Node.js 46 項、integration/sdk_registration/run.sh、42 步重播、go test ./contracts ./examples/embedded、contracts 下 15 項 Python 測試。預先套用未合併路由未帶齊依賴，已在合併樹重驗。Java 等待兩個參照解析、測試憑證信任與例外宣告均已修正，無未解失敗。
- 略過未變更的 UI、節點及 CLI。AC01、03、07 僅認列本批部分。待驗管理決策後不重開、固定配給執行與撤銷。CR30 先完成候選及版本閉包，再進 CR31 審核、CR32 執行。

## CR1 放行紀錄

整合基準 2581219。CR10 為 be22456、cbdf9be，CR11 為 c149414、193f710，管理路由 aa370c0，正文保留 555ec3d。Go、Java、Node 已交付離線 Manifest 與管理端，連線仍待 CR2 改版。

- 通過 Flyway V1–V18 空庫 migrate、validate、範本複製，8 項儲存測試及 26 項 Gateway 驗證。使用隔離 GATEWAY_TEST_DATABASE_URL 執行 `go test -count=1 ./internal/gateway ./internal/testdb ./integration ./examples/embedded -run 'Test(CR11|AccessClient|Registration|PA12|PA21|PostgresPW06bModelRoutes|AgentTasksSchema|OpenChecksFlywayVersion|WorkspaceKeySamples)'` 通過。CR10 單獨核發的 500 已由 CR11 寫入修正，模型路由及專案游標均通過。
- 通過 `go test ./contracts`、在 sdks/go 執行 `go test -count=1 -race ./...`、`mvn -f sdks/java/pom.xml test`、在 sdks/node 執行 `npm ci` 和 `npm test`（51 項）。握手身分欄位一律是 projects[].accessClient。舊樣本缺欄位的失敗已修正。AC10、AC11、AC15 只驗本批部分，未放行完整案例。
- 未解失敗無。略過未改動的 UI、CLI、節點派工全量測試。待環境驗證為三語實際註冊、固定配給版本、撤銷與跨程序更新。CR20 先實作 Gateway 重算及去重，再接 CR21 路由，按 AC01、03、07 驗證。

## CR0 放行紀錄

- 通過 [Manifest](../requirements/consumer-registration/manifest.md) 5 組、[HTTP 與權限矩陣](../requirements/consumer-registration/interfaces.md) 7 組，19 個操作。目標 OpenAPI 獨立於現行 v1。整合執行 `env -u GOROOT go test ./contracts` 和 `uv run --no-project --with openapi-spec-validator --with pyyaml python -B contracts/test_registration_bundle.py` 通過，後者 3 組涵蓋共用資料、最大清單與 CLI 樣本。
- [共用向量與指令](../../integration/testdata/consumer-registration/README.md) 通過 Go 2、Java 5、Node.js 5、Python 3 組。[心跳時間線](../requirements/consumer-registration/heartbeat.md) 驗證 30 秒在線與 90 秒狀態期限，background 連線期限預設 39 秒。
- [審核中心原型與指令](../design/agent-platform/registration.md) Chromium 7 組通過，含角色、鍵盤、手機等效視窗及三種下載。原型內碼已改成符合 Schema 的合成匯出 ID。
- 未解失敗無。略過本批未修改的正式 SDK 執行流程、Gateway、CLI、部署與資料庫。待環境驗證為真實資料庫、三語連線、正式工作台、真機與原生縮放。AC01–AC18 皆未放行。
- CR1 先 CR10 依[實體對照](../requirements/consumer-registration/data-model.md)調整初始 SQL、測空庫與範本，再 CR11 完成 Client 與 Key 交集、OAuth、Namespace、輪替及跨範圍拒絕。維持任務與譜系隔離，開放申請的空 Project 不可因無執行目標拒絕註冊。

## 維護時核對的授權與版本決策

| 核對位置 | 接手時應保留的決策 |
| --- | --- |
| [身分契約](../../contracts/agent-consumers.md)、[現有授權結構](../../db/migrations/V10__agent_gateway.sql) | Access Client 跨 Key 保有註冊及配給。每把 Key 的操作取權限交集，任務、成本與流量仍依譜系及主體隔離。 |
| [現有握手](../../internal/gateway/consumer_availability.go)、[配給決策](../adr/0011-consumer-agent-assignment.md) | 握手驗證 Project 並按需求回覆，空專案可申請，少一個配給不影響其他三個。比對只產生建議，管理者審核、測試並啟用後才能使用。 |
| [版本決策](../adr/0012-resource-and-binding-versions.md)、[治理](../requirements/consumer-registration/governance.md) | 固定資源與配給版本。新版待審時，只有明示仍使用有效舊版的程序可繼續。禁止靜默降版，撤銷優先於快照。 |
| [執行入口](../../internal/gateway/invocation.go)、[A2A](../../contracts/a2a.md) | 原生送件明帶配給 ID 和版本。標準協定無對應欄位時只接受管理者指定的唯一有效對應。所有入口逐次驗權。 |
| [心跳](../requirements/consumer-registration/heartbeat.md)、[SDK](../requirements/consumer-registration/sdk.md) | Q46 更新 Q36 的正常間隔為 10 秒。在線證據最長 30 秒，可用性快取最長 90 秒。分開判定啟用、在線、可送件與可立即執行。失聯不等於 Agent 離線。 |
