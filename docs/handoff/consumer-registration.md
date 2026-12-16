# 消費端註冊、配給與心跳交接

**CR3 已放行，CR4 心跳與三語生命週期整合中。** [計畫](../requirements/consumer-registration/plan.md) · [任務](../requirements/consumer-registration/tasks.md) · [驗收](../requirements/consumer-registration/acceptance.md)

設計基準 1adc20c，功能分支 feature/consumer-registration。CR00 由 c01ecfa、e38b1a7、2b6ab38 定版，CR01 為 23fbc7d，CR02 為 8a67d67。由最新包含這些提交的整合版本接手。先檢查 git status -sb、git log -1 --oneline 和 git ls-files --others --exclude-standard。保留現有工作樹變更。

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

## 優先釐清現況與目標的差異

| 核對位置 | 接手時應保留的決策 |
| --- | --- |
| [身分契約](../../contracts/agent-consumers.md)、[現有授權結構](../../db/migrations/V10__agent_gateway.sql) | Access Client 跨 Key 保有註冊及配給。每把 Key 的操作取權限交集，任務、成本與流量仍依譜系及主體隔離。 |
| [現有握手](../../internal/gateway/consumer_availability.go)、[配給決策](../adr/0011-consumer-agent-assignment.md) | 現行握手驗證 Project。新握手按需求回覆，空專案可申請，少一個配給不影響其他三個。比對只產生建議，管理者審核、測試並啟用後才能使用。 |
| [版本決策](../adr/0012-resource-and-binding-versions.md)、[治理](../requirements/consumer-registration/governance.md) | 固定資源與配給版本。新版待審時，只有明示仍使用有效舊版的程序可繼續。禁止靜默降版，撤銷優先於快照。 |
| [執行入口](../../internal/gateway/invocation.go)、[A2A](../../contracts/a2a.md) | 原生送件明帶配給 ID 和版本。標準協定無對應欄位時只接受管理者指定的唯一有效對應。所有入口逐次驗權。 |
| [心跳](../requirements/consumer-registration/heartbeat.md)、[SDK](../requirements/consumer-registration/sdk.md) | Q46 更新 Q36 的正常間隔為 10 秒。在線證據最長 30 秒，可用性快取最長 90 秒。分開判定啟用、在線、可送件與可立即執行。失聯不等於 Agent 離線。 |
